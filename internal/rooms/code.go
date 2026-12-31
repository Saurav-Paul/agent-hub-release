package rooms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The Code tab: read-only views of the folders a room works in, so the
// manager can review what the agents change. A room's folders are its own
// folder, the git worktrees of its repository, and folders added by the
// manager or a member. Nothing here writes to a folder or a repository,
// and nothing outside the home folder, or that looks like a secret, is
// read.

const codeSchema = `
CREATE TABLE IF NOT EXISTS room_folders (  -- folders a room works in besides its own
	room     TEXT NOT NULL,
	path     TEXT NOT NULL,
	added_by TEXT NOT NULL,                  -- manager or a member's name
	added_at TEXT NOT NULL,
	PRIMARY KEY (room, path)
);
`

const (
	maxCodeFiles   = 20_000  // files listed in a tree
	maxCodeChanges = 500     // files listed in a folder's changes
	maxCodeBytes   = 1 << 20 // a larger file is listed, not shown
	maxCommits     = 50      // commits listed in a folder's changes
	codeTimeout    = 20 * time.Second
	maxRoomFolders = 20 // folders added to one room
)

// codeSecret matches a path segment whose file may hold a secret. Such a
// file is never listed or read.
var codeSecret = regexp.MustCompile(`(?i)^(\.env.*|.*\.env|\.git|\.ssh|\.gnupg|\.aws|\.azure|\.kube|\.docker|\.npmrc|\.yarnrc.*|\.pypirc|\.netrc|\.pgpass|\.htpasswd|\.git-credentials|id_[a-z0-9_]+|.*\.(pem|key|crt|cer|p12|pfx|jks|keystore|kdbx|gpg|asc)|.*(credentials|secrets?)(\.(json|ya?ml|toml|ini|txt|cfg|conf|properties|xml))?|.*\.tfstate.*|.*\.tfvars|service[-_]?account.*\.json)$`)

func secretCodePath(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if codeSecret.MatchString(seg) {
			return true
		}
	}
	return false
}

// Folder is one folder a room works in.
type Folder struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // room, worktree or added
	Branch  string `json:"branch,omitempty"`
	AddedBy string `json:"added_by,omitempty"`
	Missing bool   `json:"missing,omitempty"` // no longer there
}

// RoomFolders is what the Code tab offers for a room: its folders, and the
// folders members' panes are in that are not among them yet.
type RoomFolders struct {
	Folders   []Folder           `json:"folders"`
	Suggested []FolderSuggestion `json:"suggested"`
}

// FolderSuggestion is a folder a member's pane is in, outside the room's
// folders: the manager adds it with one tap, or leaves it.
type FolderSuggestion struct {
	Path   string `json:"path"`
	Member string `json:"member"`
}

// homeDir is the folder code may be read under; a variable for tests.
var homeDir = os.UserHomeDir

// usableCodeFolder resolves a folder to its real path and checks it is a
// folder strictly inside home that is not secret.
func usableCodeFolder(path string) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	if realHome, err := filepath.EvalSymlinks(home); err == nil {
		home = realHome
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: %q is not an absolute path", ErrInvalid, path)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("%w: %s does not exist", ErrInvalid, path)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: %s is not a folder", ErrInvalid, path)
	}
	rel, err := filepath.Rel(home, real)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s is not inside your home folder", ErrInvalid, path)
	}
	if secretCodePath(rel) || slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), func(seg string) bool { return strings.HasPrefix(seg, ".") }) {
		// ~/.ssh, ~/.config and the like hold settings and secrets, not code.
		return "", fmt.Errorf("%w: %s may hold secrets", ErrInvalid, path)
	}
	return real, nil
}

// Folders lists the folders a room works in: its own, its repository's
// other worktrees, then those added.
func (s *Store) Folders(ctx context.Context, room string) (*RoomFolders, error) {
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	out := &RoomFolders{Folders: []Folder{}, Suggested: []FolderSuggestion{}}
	seen := map[string]bool{}
	add := func(f Folder) {
		if f.Path == "" || seen[f.Path] {
			return
		}
		seen[f.Path] = true
		out.Folders = append(out.Folders, f)
	}
	if r.Folder != "" {
		if real, err := usableCodeFolder(r.Folder); err == nil {
			add(Folder{Path: real, Kind: "room", Branch: branchOf(ctx, real)})
			for _, wt := range worktrees(ctx, real) {
				if real, err := usableCodeFolder(wt.Path); err == nil {
					add(Folder{Path: real, Kind: "worktree", Branch: wt.Branch})
				}
			}
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT path, added_by FROM room_folders WHERE room = ? ORDER BY added_at`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.Path, &f.AddedBy); err != nil {
			return nil, err
		}
		f.Kind = "added"
		// It was stored as its real path: one that now leads elsewhere is gone.
		if real, err := usableCodeFolder(f.Path); err != nil || real != f.Path {
			f.Missing = true
		} else {
			f.Branch = branchOf(ctx, f.Path)
		}
		if !seen[f.Path] {
			seen[f.Path] = true
			out.Folders = append(out.Folders, f)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out.Suggested = s.folderSuggestions(ctx, r, out.Folders)
	return out, nil
}

// folderSuggestions are the folders members' panes are in, outside every
// folder the room has.
func (s *Store) folderSuggestions(ctx context.Context, r *Room, have []Folder) []FolderSuggestion {
	out := []FolderSuggestion{}
	if r.Status != "open" || s.PaneCwds == nil {
		return out
	}
	cwds := s.PaneCwds(ctx)
	for _, m := range r.Members {
		if !m.In() || m.Terminal == "" || cwds[m.Terminal] == "" {
			continue
		}
		real, err := usableCodeFolder(cwds[m.Terminal])
		if err != nil || covered(real, have) || slices.ContainsFunc(out, func(f FolderSuggestion) bool { return f.Path == real }) {
			continue
		}
		out = append(out, FolderSuggestion{Path: real, Member: m.Name})
	}
	return out
}

func covered(path string, have []Folder) bool {
	for _, f := range have {
		if path == f.Path || strings.HasPrefix(path, f.Path+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// HerdrCwds maps each live Herdr agent pane to its working folder.
func HerdrCwds(ctx context.Context) map[string]string {
	out := map[string]string{}
	b, err := run("hc", "ls", "--json")
	if err != nil {
		return out
	}
	var ls struct {
		Terminals []struct{ Address, Agent, Cwd, State string } `json:"terminals"`
	}
	if json.Unmarshal(b, &ls) != nil {
		return out
	}
	for _, t := range ls.Terminals {
		if _, ok := paneAgentKinds[t.Agent]; ok && t.State == "live" && terminalID.MatchString(t.Address) {
			out[t.Address] = t.Cwd
		}
	}
	return out
}

// AddFolder adds a folder to a room's Code tab, as the manager or a member.
func (s *Store) AddFolder(ctx context.Context, room, path, by string) (*Folder, error) {
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	if r.Status != "open" {
		return nil, fmt.Errorf("%w: the room is archived", ErrArchived)
	}
	real, err := usableCodeFolder(path)
	if err != nil {
		return nil, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_folders WHERE room = ?`, room).Scan(&n); err != nil {
		return nil, err
	}
	if n >= maxRoomFolders {
		return nil, fmt.Errorf("%w: a room keeps at most %d added folders; remove one first", ErrInvalid, maxRoomFolders)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO room_folders(room, path, added_by, added_at) VALUES(?,?,?,?)`, room, real, by, now()); err != nil {
		return nil, err
	}
	return &Folder{Path: real, Kind: "added", AddedBy: by, Branch: branchOf(ctx, real)}, nil
}

// RemoveFolder takes an added folder off a room's Code tab. The room's
// own folder and its worktrees stay.
func (s *Store) RemoveFolder(ctx context.Context, room, path string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM room_folders WHERE room = ? AND path = ?`, room, path)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s was not added to the room", ErrNotFound, path)
	}
	return nil
}

// codeFolder checks folder is one of the room's folders, exactly as
// listed, and returns it. A path built from it is checked again.
func (s *Store) codeFolder(ctx context.Context, room, folder string) (string, error) {
	fs, err := s.Folders(ctx, room)
	if err != nil {
		return "", err
	}
	for _, f := range fs.Folders {
		if f.Path == folder && !f.Missing {
			real, err := usableCodeFolder(f.Path)
			if err == nil && real != f.Path {
				err = fmt.Errorf("%w: %s now leads elsewhere", ErrInvalid, folder)
			}
			return real, err
		}
	}
	return "", fmt.Errorf("%w: %s is not one of the room's folders", ErrInvalid, folder)
}

// CodeTree lists a folder's files: in a repository the tracked and
// untracked files git does not ignore, elsewhere every file not in a
// hidden folder. Secret-looking files are left out.
type CodeTree struct {
	Folder    string   `json:"folder"`
	Files     []string `json:"files"`
	Truncated bool     `json:"truncated,omitempty"`
	Git       bool     `json:"git"`
}

func (s *Store) CodeTree(ctx context.Context, room, folder string) (*CodeTree, error) {
	dir, err := s.codeFolder(ctx, room, folder)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, codeTimeout)
	defer cancel()
	t := &CodeTree{Folder: dir, Files: []string{}}
	if out, err := git(ctx, dir, nil, "ls-files", "-co", "--exclude-standard", "-z", "--", "."); err == nil {
		t.Git = true
		seen := map[string]bool{}
		for _, p := range strings.Split(string(out), "\x00") {
			if p == "" || seen[p] || secretCodePath(p) {
				continue
			}
			if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
				continue // deleted, not yet committed
			}
			seen[p] = true
			if len(t.Files) == maxCodeFiles {
				t.Truncated = true
				break
			}
			t.Files = append(t.Files, p)
		}
		slices.Sort(t.Files)
		return t, nil
	}
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") || name == "node_modules" || secretCodePath(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || secretCodePath(name) {
			return nil
		}
		if len(t.Files) == maxCodeFiles {
			t.Truncated = true
			return filepath.SkipAll
		}
		t.Files = append(t.Files, filepath.ToSlash(rel))
		return nil
	})
	return t, err
}

// CodeFile is one file's content, or why it is not shown.
type CodeFile struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Content string `json:"content,omitempty"`
	Large   bool   `json:"large,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
}

// CodeFile reads one file of a room's folder. The path is relative to the
// folder; one that leaves it, through .. or a link, is refused, as is a
// file git ignores or one that looks like a secret.
func (s *Store) CodeFile(ctx context.Context, room, folder, path string) (*CodeFile, error) {
	dir, err := s.codeFolder(ctx, room, folder)
	if err != nil {
		return nil, err
	}
	file, rel, err := codePath(ctx, dir, path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: no file %s", ErrNotFound, rel)
	}
	out := &CodeFile{Path: rel, Size: st.Size()}
	if st.Size() > maxCodeBytes {
		out.Large = true
		return out, nil
	}
	b, err := readCapped(file)
	if err != nil {
		return nil, err
	}
	if b == nil {
		out.Large = true
		return out, nil
	}
	if isBinary(b) {
		out.Binary = true
		return out, nil
	}
	out.Content = string(b)
	return out, nil
}

// codePath resolves path within dir, refusing anything that leaves it,
// looks like a secret, or that git ignores.
func codePath(ctx context.Context, dir, path string) (file, rel string, err error) {
	rel = filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(path))))
	if path == "" || filepath.IsAbs(path) || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(path, "\x00") {
		return "", "", fmt.Errorf("%w: %q is not a path inside the folder", ErrInvalid, path)
	}
	if secretCodePath(rel) {
		return "", "", fmt.Errorf("%w: %s may hold secrets, so it is not shown", ErrInvalid, rel)
	}
	file = filepath.Join(dir, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return "", "", fmt.Errorf("%w: no file %s", ErrNotFound, rel)
	}
	inner, err := filepath.Rel(dir, real)
	if err != nil || inner == ".." || strings.HasPrefix(inner, ".."+string(filepath.Separator)) || secretCodePath(inner) {
		return "", "", fmt.Errorf("%w: %s leads outside the folder", ErrInvalid, rel)
	}
	// A link git shows may lead to a file git ignores: judge both.
	if ignored(ctx, dir, rel) || ignored(ctx, dir, filepath.ToSlash(inner)) {
		return "", "", fmt.Errorf("%w: git ignores %s, so it is not shown", ErrInvalid, rel)
	}
	return real, rel, nil
}

// ignored says whether git ignores rel in dir's repository. Outside a
// repository nothing is ignored.
func ignored(ctx context.Context, dir, rel string) bool {
	if _, err := git(ctx, dir, nil, "rev-parse", "--show-toplevel"); err != nil {
		return false
	}
	out, err := git(ctx, dir, nil, "--literal-pathspecs", "ls-files", "-co", "--exclude-standard", "-z", "--", rel)
	if err != nil {
		return true
	}
	return !slices.Contains(strings.Split(string(out), "\x00"), rel)
}

// readCapped reads a file, or returns nil when it is past maxCodeBytes.
func readCapped(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCodeBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxCodeBytes {
		return nil, nil
	}
	return b, nil
}

func isBinary(b []byte) bool {
	head := b[:min(len(b), 8000)]
	return bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(head) && !utf8.Valid(b)
}

// CodeChanges is what a folder's branch changed since it left its base
// branch: its commits and its uncommitted work, file by file.
type CodeChanges struct {
	Folder    string       `json:"folder"`
	Git       bool         `json:"git"`
	Branch    string       `json:"branch,omitempty"`
	Base      string       `json:"base,omitempty"`       // the branch compared with
	MergeBase string       `json:"merge_base,omitempty"` // the commit the branch left it at
	Commits   []CodeCommit `json:"commits"`
	Files     []CodeChange `json:"files"`
	More      int          `json:"more,omitempty"` // changed files past maxCodeChanges
}

type CodeCommit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	At      string `json:"at"`
}

type CodeChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added, modified, deleted
	// Uncommitted is a file with changes not yet in a commit.
	Uncommitted bool `json:"uncommitted,omitempty"`
}

// CodeChanges lists what a folder's branch changed against its base.
func (s *Store) CodeChanges(ctx context.Context, room, folder string) (*CodeChanges, error) {
	dir, err := s.codeFolder(ctx, room, folder)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, codeTimeout)
	defer cancel()
	out := &CodeChanges{Folder: dir, Commits: []CodeCommit{}, Files: []CodeChange{}}
	if _, err := git(ctx, dir, nil, "rev-parse", "--show-toplevel"); err != nil {
		return out, nil
	}
	out.Git = true
	out.Branch = branchOf(ctx, dir)
	base, mb := mergeBase(ctx, dir)
	out.Base, out.MergeBase = base, mb
	from := mb
	if from == "" {
		from = "HEAD" // no base branch: only the uncommitted work
	}
	if mb != "" {
		if log, err := git(ctx, dir, nil, "log", "--no-show-signature", "-z", "--format=%h%x1f%s%x1f%an%x1f%aI", "-n", fmt.Sprint(maxCommits), mb+"..HEAD"); err == nil {
			for _, rec := range strings.Split(string(log), "\x00") {
				if f := strings.Split(strings.TrimSpace(rec), "\x1f"); len(f) == 4 {
					out.Commits = append(out.Commits, CodeCommit{Hash: f[0], Subject: f[1], Author: f[2], At: f[3]})
				}
			}
		}
	}
	files := map[string]*CodeChange{}
	order := []string{}
	note := func(p, status string, uncommitted bool) {
		if p == "" || secretCodePath(p) {
			return
		}
		c, ok := files[p]
		if !ok {
			if len(order) >= maxCodeFiles || strings.ContainsAny(p, "\n\r") {
				return
			}
			c = &CodeChange{Path: p, Status: status}
			files[p] = c
			order = append(order, p)
		}
		c.Uncommitted = c.Uncommitted || uncommitted
	}
	// Commits: one tree against another, nothing from the working tree.
	if mb != "" {
		if b, err := git(ctx, dir, nil, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", "--relative", mb, "HEAD", "--", "."); err == nil {
			for _, p := range strings.Split(string(b), "\x00") {
				note(p, "", false)
			}
		}
	}
	// Uncommitted: staged, then changed on disk, then new files.
	if b, err := git(ctx, dir, nil, "diff-index", "--cached", "--no-renames", "--name-only", "-z", "--relative", "HEAD", "--", "."); err == nil {
		for _, p := range strings.Split(string(b), "\x00") {
			note(p, "", true)
		}
	}
	if b, err := git(ctx, dir, nil, "diff-files", "--name-only", "-z", "--relative", "--", "."); err == nil {
		for _, p := range strings.Split(string(b), "\x00") {
			note(p, "", true)
		}
	}
	if b, err := git(ctx, dir, nil, "ls-files", "-o", "--exclude-standard", "-z", "--", "."); err == nil {
		for _, p := range strings.Split(string(b), "\x00") {
			note(p, "", true)
		}
	}
	inBase := blobsAt(ctx, dir, from, order)
	for _, p := range order {
		c := files[p]
		before := inBase[p]
		_, statErr := os.Lstat(filepath.Join(dir, filepath.FromSlash(p)))
		switch {
		case !before && statErr != nil:
			continue // came and went
		case !before:
			c.Status = "added"
		case statErr != nil:
			c.Status = "deleted"
		default:
			c.Status = "modified"
		}
		out.Files = append(out.Files, *c)
	}
	slices.SortFunc(out.Files, func(a, b CodeChange) int { return strings.Compare(a.Path, b.Path) })
	if len(out.Files) > maxCodeChanges {
		out.More = len(out.Files) - maxCodeChanges
		out.Files = out.Files[:maxCodeChanges]
	}
	return out, nil
}

// CodeDiff is one changed file's two sides: at the merge base and on disk
// now. The client compares them.
type CodeDiff struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
	Large  bool   `json:"large,omitempty"`
	Binary bool   `json:"binary,omitempty"`
}

// CodeDiff returns a changed file's content at its base and now.
func (s *Store) CodeDiff(ctx context.Context, room, folder, path string) (*CodeDiff, error) {
	dir, err := s.codeFolder(ctx, room, folder)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, codeTimeout)
	defer cancel()
	rel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(path))))
	if path == "" || filepath.IsAbs(path) || rel == ".." || strings.HasPrefix(rel, "../") || secretCodePath(rel) {
		return nil, fmt.Errorf("%w: %q is not a path inside the folder", ErrInvalid, path)
	}
	out := &CodeDiff{Path: rel}
	_, mb := mergeBase(ctx, dir)
	from := mb
	if from == "" {
		from = "HEAD"
	}
	existed := blobExists(ctx, dir, from, rel)
	if existed {
		b, err := git(ctx, dir, nil, "cat-file", "-s", from+":./"+rel)
		if err == nil && strings.TrimSpace(string(b)) != "" {
			var size int64
			fmt.Sscan(strings.TrimSpace(string(b)), &size)
			if size > maxCodeBytes {
				out.Large = true
				return out, nil
			}
		}
		// Plain blob bytes: no filters, no textconv.
		blob, err := git(ctx, dir, nil, "cat-file", "blob", from+":./"+rel)
		if err != nil {
			return nil, err
		}
		if isBinary(blob) {
			out.Binary = true
			return out, nil
		}
		out.Before = string(blob)
	}
	if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
		file, _, err := codePath(ctx, dir, rel)
		if err != nil {
			return nil, err
		}
		if st, err := os.Stat(file); err == nil && st.Mode().IsRegular() {
			b, err := readCapped(file)
			if err != nil {
				return nil, err
			}
			if b == nil {
				out.Large = true
				out.Before = ""
				return out, nil
			}
			if isBinary(b) {
				out.Binary = true
				out.Before = ""
				return out, nil
			}
			out.After = string(b)
		}
	} else if !existed {
		return nil, fmt.Errorf("%w: no change to %s", ErrNotFound, rel)
	}
	return out, nil
}

// blobsAt says which of paths, relative to dir, are files in commit, in
// one git call.
func blobsAt(ctx context.Context, dir, commit string, paths []string) map[string]bool {
	out := map[string]bool{}
	if len(paths) == 0 {
		return out
	}
	prefix, err := git(ctx, dir, nil, "rev-parse", "--show-prefix")
	if err != nil {
		return out
	}
	var in bytes.Buffer
	for _, p := range paths {
		fmt.Fprintf(&in, "%s:%s%s\n", commit, strings.TrimSpace(string(prefix)), p)
	}
	b, err := git(ctx, dir, &in, "cat-file", "--batch-check=%(objecttype)")
	if err != nil {
		return out
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != len(paths) {
		return out
	}
	for i, p := range paths {
		out[p] = lines[i] == "blob"
	}
	return out
}

// blobExists says whether rel, relative to dir, is a file in commit.
func blobExists(ctx context.Context, dir, commit, rel string) bool {
	out, err := git(ctx, dir, nil, "cat-file", "-t", commit+":./"+rel)
	return err == nil && strings.TrimSpace(string(out)) == "blob"
}

// mergeBase finds the branch a folder's branch came from and the commit
// it left it at: origin's default branch, else the first of the usual
// names that exists. Both are empty on that branch itself or without one.
func mergeBase(ctx context.Context, dir string) (base, commit string) {
	var candidates []string
	if out, err := git(ctx, dir, nil, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		candidates = append(candidates, strings.TrimSpace(string(out)))
	}
	candidates = append(candidates, "origin/develop", "origin/main", "origin/master", "develop", "main", "master")
	if _, err := git(ctx, dir, nil, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return "", ""
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := git(ctx, dir, nil, "rev-parse", "--verify", "--quiet", c+"^{commit}"); err != nil {
			continue
		}
		mb, err := git(ctx, dir, nil, "merge-base", "HEAD", c)
		if err != nil {
			continue
		}
		return c, strings.TrimSpace(string(mb))
	}
	return "", ""
}

// branchOf is the branch checked out in dir, or empty.
func branchOf(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := git(ctx, dir, nil, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	if b := strings.TrimSpace(string(out)); b != "HEAD" {
		return b
	}
	return ""
}

type worktree struct{ Path, Branch string }

// worktrees lists the other worktrees of dir's repository.
func worktrees(ctx context.Context, dir string) []worktree {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := git(ctx, dir, nil, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil
	}
	var all []worktree
	var cur *worktree
	for _, line := range strings.Split(string(out), "\x00") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			all = append(all, worktree{Path: strings.TrimPrefix(line, "worktree ")})
			cur = &all[len(all)-1]
		case cur != nil && strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case cur != nil && (line == "bare" || strings.HasPrefix(line, "prunable")):
			cur.Path = ""
		}
	}
	top, _ := git(ctx, dir, nil, "rev-parse", "--show-toplevel")
	self := strings.TrimSpace(string(top))
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	return slices.DeleteFunc(all, func(w worktree) bool {
		if w.Path == "" {
			return true
		}
		real, err := filepath.EvalSymlinks(w.Path)
		return err == nil && real == self
	})
}
