package memory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"agent-hub/internal/events"
)

// Claude Code keeps a memory folder per project, under a name made from the
// project's path: ~/.claude/projects/-Users-me-src-app/memory/*.md, each
// file one memory with name, description and type in its frontmatter, plus
// a MEMORY.md index it loads at the start of a session.

const claudeIndex = "MEMORY.md"

// ClaudeDirs lists Claude Code's memory folders with the project folder each
// belongs to ("" when it no longer exists).
func (s *Store) ClaudeDirs() map[string]string {
	out := map[string]string{}
	projects := filepath.Join(s.home, ".claude", "projects")
	entries, _ := os.ReadDir(projects)
	for _, e := range entries {
		dir := filepath.Join(projects, e.Name(), "memory")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			out[dir] = DecodeProject(e.Name())
		}
	}
	return out
}

// ClaudeDirFor is the memory folder Claude Code uses for a session in cwd:
// that of the repository root, or of cwd outside a repository.
func (s *Store) ClaudeDirFor(cwd string) []string {
	var out []string
	for _, p := range append(Places(cwd), repoTop(cwd)) {
		if p != "" {
			out = append(out, filepath.Join(s.home, ".claude", "projects", encodeProject(p), "memory"))
		}
	}
	return out
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

func encodeProject(p string) string { return nonAlnum.ReplaceAllString(p, "-") }

// DecodeProject finds the folder a Claude Code project name was made from,
// walking the disk since the encoding loses which dashes were slashes.
func DecodeProject(name string) string {
	var walk func(dir, rest string) string
	walk = func(dir, rest string) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			enc := encodeProject(e.Name())
			p := filepath.Join(dir, e.Name())
			if rest == enc {
				return p
			}
			if strings.HasPrefix(rest, enc+"-") {
				if found := walk(p, rest[len(enc)+1:]); found != "" {
					return found
				}
			}
		}
		return ""
	}
	if !strings.HasPrefix(name, "-") {
		return ""
	}
	return walk("/", name[1:])
}

// SyncClaude brings Claude Code's memory files into the store: new files
// become memories for their project's folder, changed files update theirs,
// and a memory whose file is gone is forgotten.
func (s *Store) SyncClaude(ctx context.Context) (changed int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx = events.WithSource(ctx, "claude-code")
	known := map[string]struct{ name, hash string }{}
	rows, err := s.db.QueryContext(ctx, `SELECT name, source, source_hash FROM memories WHERE source != ''`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var name, src, hash string
		if err := rows.Scan(&name, &src, &hash); err != nil {
			rows.Close()
			return 0, err
		}
		known[src] = struct{ name, hash string }{name, hash}
	}
	rows.Close()

	seen := map[string]bool{}
	for dir, project := range s.ClaudeDirs() {
		if project == "" {
			// The project's folder is gone. Its memories belong to it, so they
			// are not brought in as if they applied everywhere.
			continue
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
		for _, f := range files {
			if filepath.Base(f) == claudeIndex {
				continue
			}
			seen[f] = true
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			hash := hashOf(b)
			k, ok := known[f]
			if ok && k.hash == hash {
				continue
			}
			fm, body := parseClaude(b)
			if fm.Description == "" {
				continue
			}
			at := now()
			if st, err := os.Stat(f); err == nil {
				at = st.ModTime().UTC().Format(time.RFC3339)
			}
			if ok {
				_, err = s.db.ExecContext(ctx, `UPDATE memories SET description = ?, type = ?, body = ?, source_hash = ?, updated_by = 'claude-code', updated_at = ? WHERE name = ?`,
					fm.Description, fm.Type, body, hash, at, k.name)
				if err == nil {
					changed++
					s.bus.Publish(events.Event{Type: "memory.saved", Key: k.name, Title: fm.Description, Source: "claude-code"})
				}
				continue
			}
			name := s.freeName(ctx, firstNonEmpty(fm.Name, strings.TrimSuffix(filepath.Base(f), ".md")))
			if name == "" {
				continue
			}
			if _, err := s.db.ExecContext(ctx, `INSERT INTO memories (name, description, type, body, source, source_hash, updated_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 'claude-code', ?, ?)`,
				name, fm.Description, fm.Type, body, f, hash, at, at); err != nil {
				log.Printf("memory: import %s: %v", f, err)
				continue
			}
			if project != "" {
				if _, err := s.scopes.Set(ctx, Kind, name, []string{project}); err != nil {
					// Home itself cannot be a scope: such a memory applies everywhere.
					log.Printf("memory: %s stays everywhere: %v", name, err)
				}
			}
			changed++
			s.bus.Publish(events.Event{Type: "memory.saved", Key: name, Title: fm.Description, Source: "claude-code"})
		}
	}
	for src, k := range known {
		if !seen[src] {
			if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
				s.db.ExecContext(ctx, `DELETE FROM memories WHERE name = ?`, k.name)
				s.scopes.Forget(ctx, Kind, k.name)
				changed++
				s.bus.Publish(events.Event{Type: "memory.removed", Key: k.name, Source: "claude-code"})
			}
		}
	}
	return changed, nil
}

// WatchClaude syncs now and then every interval until ctx ends.
func (s *Store) WatchClaude(ctx context.Context, every time.Duration) {
	for {
		if n, err := s.SyncClaude(ctx); err != nil {
			log.Printf("memory: sync Claude memories: %v", err)
		} else if n > 0 {
			log.Printf("memory: %d Claude memories synced", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// freeName is name, or name-2, -3 ... when another memory has it.
func (s *Store) freeName(ctx context.Context, name string) string {
	name = Slug(name)
	if name == "" {
		return ""
	}
	for i := 1; i < 50; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s-%d", name, i)
		}
		var n int
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM memories WHERE name = ?`, try).Scan(&n)
		if n == 0 {
			return try
		}
	}
	return ""
}

type claudeFront struct {
	Name        string
	Description string
	Type        string
}

// parseClaude reads a Claude Code memory file. The type sits under
// metadata in current files and at the top in older ones.
func parseClaude(b []byte) (claudeFront, string) {
	src := strings.ReplaceAll(string(b), "\r\n", "\n")
	var fm claudeFront
	if !strings.HasPrefix(src, "---\n") {
		// Older memory files have no frontmatter: the first heading says what it is.
		for _, l := range strings.Split(src, "\n") {
			if t := strings.TrimSpace(strings.TrimLeft(l, "#")); t != "" {
				return claudeFront{Description: t, Type: "project"}, strings.TrimSpace(src) + "\n"
			}
		}
		return fm, src
	}
	end := strings.Index(src[4:], "\n---")
	if end < 0 {
		return fm, src
	}
	var raw struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Type        string `yaml:"type"`
		Metadata    struct {
			Type string `yaml:"type"`
		} `yaml:"metadata"`
	}
	if yaml.Unmarshal([]byte(src[4:4+end]), &raw) != nil {
		return fm, src
	}
	body := strings.TrimPrefix(src[4+end+4:], "\n")
	fm = claudeFront{Name: raw.Name, Description: strings.Join(strings.Fields(raw.Description), " "), Type: firstNonEmpty(raw.Metadata.Type, raw.Type)}
	if !contains(Types, fm.Type) {
		fm.Type = "project"
	}
	return fm, strings.TrimSpace(body) + "\n"
}

// writeBack puts an edited memory into its Claude Code file, keeping the
// file's other frontmatter as it was.
func writeBack(path string, in Input) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	src := strings.ReplaceAll(string(b), "\r\n", "\n")
	var doc yaml.Node
	if strings.HasPrefix(src, "---\n") {
		if end := strings.Index(src[4:], "\n---"); end >= 0 {
			yaml.Unmarshal([]byte(src[4:4+end]), &doc)
		}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	m := doc.Content[0]
	setKey(m, "description", in.Description)
	if meta := getKey(m, "metadata"); meta != nil && meta.Kind == yaml.MappingNode {
		setKey(meta, "type", in.Type)
	} else {
		setKey(m, "type", in.Type)
	}
	var front bytes.Buffer
	enc := yaml.NewEncoder(&front)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", err
	}
	out := []byte("---\n" + front.String() + "---\n\n" + strings.TrimSpace(in.Body) + "\n")
	tmp := path + ".agent-hub-tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return hashOf(out), nil
}

// removeSource deletes a Claude Code memory file and its line in MEMORY.md.
func removeSource(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	idx := filepath.Join(filepath.Dir(path), claudeIndex)
	b, err := os.ReadFile(idx)
	if err != nil {
		return nil
	}
	ref := "(" + filepath.Base(path) + ")"
	var kept []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.Contains(l, ref) {
			kept = append(kept, l)
		}
	}
	return os.WriteFile(idx, []byte(strings.Join(kept, "\n")), 0o644)
}

func getKey(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func setKey(m *yaml.Node, key, val string) {
	if v := getKey(m, key); v != nil {
		v.Kind, v.Tag, v.Value, v.Style = yaml.ScalarNode, "!!str", val, 0
		return
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: val})
}

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			return strings.TrimSpace(x)
		}
	}
	return ""
}

func repoTop(dir string) string {
	if dir == "" {
		return ""
	}
	out, err := execGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return out
}
