package library

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Folders is where items may be used; agent-hub's scope store satisfies it.
type Folders interface {
	Folders(ctx context.Context, kind, name string) []string
}

// An install is recorded under a key: the agent ("claude") for the home
// folder, or the agent and a folder ("claude@/path/to/project") for an
// item limited to folders.
const keySep = "@"

func splitKey(key string) (target, root string) {
	t, r, _ := strings.Cut(key, keySep)
	return t, r
}

func placeKey(target, root string) string {
	if root == "" {
		return target
	}
	return target + keySep + root
}

// Place is one copy of an item: where it is written and how it stands.
type Place struct {
	Folder string `json:"folder"` // "" for the home folder
	Path   string `json:"path"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
}

func (s *Store) folders(ctx context.Context, kind Kind, name string) []string {
	if s.Scopes == nil {
		return nil
	}
	return s.Scopes.Folders(ctx, string(kind), name)
}

// roots is where an item's copies go: the home folder when it may be used
// everywhere, else its folders. Agents read project skills and agents from
// where they work up to the repository root and no further, so a folder that
// is not inside a repository also gets a copy in each repository within it.
func (s *Store) roots(ctx context.Context, kind Kind, name string) []string {
	folders := s.folders(ctx, kind, name)
	if len(folders) == 0 {
		return []string{""}
	}
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, f := range folders {
		add(f)
		if repoTop(f) == "" {
			for _, r := range reposWithin(f, 2) {
				add(r)
			}
		}
	}
	return out
}

func (s *Store) keysFor(ctx context.Context, kind Kind, name, target string) []string {
	var out []string
	for _, r := range s.roots(ctx, kind, name) {
		out = append(out, placeKey(target, r))
	}
	return out
}

// keysOf lists the recorded installs of one agent.
func (s *Store) keysOf(ctx context.Context, kind Kind, name, target string) []string {
	var out []string
	for k := range s.installs(ctx, kind, name) {
		if t, _ := splitKey(k); t == target {
			out = append(out, k)
		}
	}
	return out
}

// installTarget writes an item for one agent everywhere its scope says,
// and removes copies from places it no longer covers.
func (s *Store) installTarget(ctx context.Context, it *Item, files []File, target string, force bool) error {
	want := s.keysFor(ctx, it.Kind, it.Name, target)
	for _, k := range want {
		if err := s.install(ctx, it, files, k, force); err != nil {
			return err
		}
	}
	for _, k := range s.keysOf(ctx, it.Kind, it.Name, target) {
		if !contains(want, k) {
			if err := s.uninstall(ctx, it, files, k, force); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) uninstallTarget(ctx context.Context, it *Item, files []File, target string, force bool) error {
	for _, k := range s.keysOf(ctx, it.Kind, it.Name, target) {
		if err := s.uninstall(ctx, it, files, k, force); err != nil {
			return err
		}
	}
	return nil
}

// ApplyScope moves an item's installed copies to where its scope now says.
// Copies edited on disk stop it, and are left as they are.
func (s *Store) ApplyScope(ctx context.Context, kind Kind, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, files, err := s.load(ctx, kind, name)
	if err != nil {
		return err
	}
	for _, t := range s.enabled(ctx, kind, name) {
		if err := s.installTarget(ctx, it, files, t, false); err != nil {
			return err
		}
	}
	s.publish("library.saved", kind, name, it.UpdatedBy)
	return nil
}

func contains(list []string, x string) bool {
	for _, v := range list {
		if v == x {
			return true
		}
	}
	return false
}

// repoTop is the root of the git repository holding dir, or "".
func repoTop(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// reposWithin finds git repositories inside dir, at most depth levels down.
func reposWithin(dir string, depth int) []string {
	var out []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "node_modules" {
			continue
		}
		sub := filepath.Join(dir, name)
		if _, err := os.Stat(filepath.Join(sub, ".git")); err == nil {
			out = append(out, sub)
		} else if depth > 1 {
			out = append(out, reposWithin(sub, depth-1)...)
		}
	}
	return out
}

// gitExclude keeps a copy written into a repository out of its changes, in
// the repository's own .git/info/exclude, never in a tracked .gitignore.
// Each pattern agent-hub adds follows a marker comment, so only those are
// ever removed.
func gitExclude(p string, add bool) {
	dir := realPath(filepath.Dir(p))
	top := repoTop(dir)
	if top == "" {
		return
	}
	rel, err := filepath.Rel(realPath(top), filepath.Join(dir, filepath.Base(p)))
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	out, err := exec.Command("git", "-C", top, "rev-parse", "--git-path", "info/exclude").Output()
	if err != nil {
		return
	}
	file := strings.TrimSpace(string(out))
	if !filepath.IsAbs(file) {
		file = filepath.Join(top, file)
	}
	pattern := "/" + filepath.ToSlash(rel)
	b, _ := os.ReadFile(file)
	var lines []string
	if len(b) > 0 {
		lines = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	}
	var kept []string
	found := false
	for i := 0; i < len(lines); i++ {
		if lines[i] == excludeMarker && i+1 < len(lines) && lines[i+1] == pattern {
			found = true
			if !add {
				i++ // drop the marker and its pattern
				continue
			}
		}
		kept = append(kept, lines[i])
	}
	if add == found {
		return // nothing to change
	}
	if add {
		kept = append(kept, excludeMarker, pattern)
	}
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(strings.Join(kept, "\n")+"\n"), 0o644)
}

const excludeMarker = "# agent-hub: a copy limited to this folder"

// realPath resolves symlinks of the longest part of p that exists.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
