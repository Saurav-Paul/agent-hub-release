package kb

import (
	"context"
	"database/sql"
	"regexp"
	"sort"
	"strings"
)

// Notes link to each other with [[target]] or [[target|label]], where target
// is a slug or a title. Links are kept in note_links, keyed by the target
// as LinkKey normalises it, so a link can point at a note that does not
// exist yet and starts working when someone writes it.
const linkSchema = `
CREATE TABLE IF NOT EXISTS note_links (
	src_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
	target TEXT NOT NULL,
	PRIMARY KEY (src_id, target)
);
CREATE INDEX IF NOT EXISTS note_links_target ON note_links(target);
`

var (
	wikiLink   = regexp.MustCompile(`\[\[([^\]|\n]+)(?:\|[^\]\n]+)?\]\]`)
	codeSpan   = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`")
	nonSlugRun = regexp.MustCompile(`[^a-z0-9]+`)
)

// LinkKey normalises a link target or a title the way the web app does,
// so [[Launchd services]] and [[launchd-services]] are the same link.
func LinkKey(s string) string {
	return strings.Trim(nonSlugRun.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-")
}

// Links returns the distinct link keys in a body, outside code.
func Links(body string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range wikiLink.FindAllStringSubmatch(codeSpan.ReplaceAllString(body, ""), -1) {
		if k := LinkKey(m[1]); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func (s *Store) setLinks(ctx context.Context, slug, body string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM notes WHERE slug = ?`, slug).Scan(&id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM note_links WHERE src_id = ?`, id); err != nil {
		return err
	}
	for _, k := range Links(body) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO note_links (src_id, target) VALUES (?, ?)`, id, k); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MigrateLinks indexes the links of every note. It runs at startup, so
// notes saved before links were tracked, or edited by an older build, count.
func MigrateLinks(db *sql.DB) error {
	s := &Store{db: db}
	rows, err := db.Query(`SELECT slug, body FROM notes`)
	if err != nil {
		return err
	}
	type nb struct{ slug, body string }
	var all []nb
	for rows.Next() {
		var x nb
		if err := rows.Scan(&x.slug, &x.body); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	rows.Close()
	for _, x := range all {
		if err := s.setLinks(context.Background(), x.slug, x.body); err != nil {
			return err
		}
	}
	return nil
}

// Ref names a note, or a missing one by its link key alone.
type Ref struct {
	Slug    string `json:"slug"`
	Title   string `json:"title,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

// Backlink is a note that links here, with the line that does it.
type Backlink struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Context string `json:"context"`
}

// NoteLinks is everything around one note.
type NoteLinks struct {
	Outgoing  []Ref      `json:"outgoing"`
	Backlinks []Backlink `json:"backlinks"`
	// Related notes share words with this one but are not linked either way.
	Related []Hit `json:"related"`
}

type noteKey struct {
	slug, title, key string // key: LinkKey(title)
}

func (s *Store) keys(ctx context.Context) (map[string]noteKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slug, title FROM notes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]noteKey{} // by slug and by title key
	for rows.Next() {
		var n noteKey
		if err := rows.Scan(&n.slug, &n.title); err != nil {
			return nil, err
		}
		n.key = LinkKey(n.title)
		out[n.slug] = n
		if _, taken := out[n.key]; !taken {
			out[n.key] = n
		}
	}
	return out, rows.Err()
}

func (s *Store) Links(ctx context.Context, slug string, related int) (*NoteLinks, error) {
	n, err := s.Get(ctx, slug)
	if err != nil {
		return nil, err
	}
	keys, err := s.keys(ctx)
	if err != nil {
		return nil, err
	}
	out := &NoteLinks{Outgoing: []Ref{}, Backlinks: []Backlink{}, Related: []Hit{}}
	linked := map[string]bool{slug: true}
	for _, k := range Links(n.Body) {
		if t, ok := keys[k]; ok {
			if !linked[t.slug] {
				out.Outgoing = append(out.Outgoing, Ref{Slug: t.slug, Title: t.title})
			}
			linked[t.slug] = true
		} else {
			out.Outgoing = append(out.Outgoing, Ref{Slug: k, Missing: true})
		}
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT n.slug, n.title, n.body FROM note_links l JOIN notes n ON n.id = l.src_id
		WHERE l.target IN (?, ?) AND n.slug != ? ORDER BY n.updated_at DESC`, slug, LinkKey(n.Title), slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b Backlink
		var body string
		if err := rows.Scan(&b.Slug, &b.Title, &body); err != nil {
			return nil, err
		}
		b.Context = linkContext(body, slug, LinkKey(n.Title))
		out.Backlinks = append(out.Backlinks, b)
		linked[b.Slug] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if related > 0 {
		out.Related, err = s.related(ctx, n, linked, related)
	}
	return out, err
}

// linkContext is the line of body holding the link, as plain text.
func linkContext(body string, keys ...string) string {
	for _, line := range strings.Split(body, "\n") {
		for _, m := range wikiLink.FindAllStringSubmatch(line, -1) {
			k := LinkKey(m[1])
			for _, want := range keys {
				if k == want {
					return excerpt(line)
				}
			}
		}
	}
	return ""
}

// related finds notes that share n's subject: tags in common, and words in
// common between titles, which count double. It needs an overlap of at least
// 2, so one shared broad tag ("macos") is not enough. Scores rather than
// full-text ranking, because bm25 rates a word in most notes near zero,
// which in a small knowledge base is every useful word.
func (s *Store) related(ctx context.Context, n *Note, exclude map[string]bool, limit int) ([]Hit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slug, title, tags, substr(body, 1, 400) FROM notes ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	myTags := map[string]bool{}
	for _, t := range n.Tags {
		myTags[t] = true
	}
	myWords := titleWords(n.Title)
	type scored struct {
		Hit
		score int
	}
	var all []scored
	for rows.Next() {
		var h Hit
		var tags, body string
		if err := rows.Scan(&h.Slug, &h.Title, &tags, &body); err != nil {
			return nil, err
		}
		if exclude[h.Slug] {
			continue
		}
		h.Tags = splitTags(tags)
		score := 0
		for _, t := range h.Tags {
			if myTags[t] {
				score++
			}
		}
		for w := range titleWords(h.Title) {
			if myWords[w] {
				score += 2
			}
		}
		if score >= 2 {
			h.Snippet = excerpt(body)
			all = append(all, scored{h, score})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	out := []Hit{}
	for _, x := range all {
		if len(out) == limit {
			break
		}
		out = append(out, x.Hit)
	}
	return out, nil
}

func titleWords(title string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
	}) {
		if len(w) > 2 && !stopWords[w] {
			out[strings.TrimSuffix(w, "s")] = true
		}
	}
	return out
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true, "that": true, "this": true,
	"are": true, "was": true, "not": true, "how": true, "get": true, "gets": true, "has": true,
	"can": true, "you": true, "its": true, "into": true, "when": true, "why": true, "what": true,
}

// Graph is every note and the links between them.
type Graph struct {
	Nodes   []GraphNode `json:"nodes"`
	Edges   []GraphEdge `json:"edges"`
	Missing []GraphEdge `json:"missing"` // links to notes not written yet; Target is the link key
}

type GraphNode struct {
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Tags      []string `json:"tags"`
	Area      string   `json:"area"`
	Excerpt   string   `json:"excerpt"`
	UpdatedBy string   `json:"updated_by"`
	UpdatedAt string   `json:"updated_at"`
}

type GraphEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

func (s *Store) Graph(ctx context.Context) (*Graph, error) {
	keys, err := s.keys(ctx)
	if err != nil {
		return nil, err
	}
	g := &Graph{Nodes: []GraphNode{}, Edges: []GraphEdge{}, Missing: []GraphEdge{}}
	rows, err := s.db.QueryContext(ctx, `SELECT slug, title, tags, area, substr(body, 1, 400), updated_by, updated_at FROM notes ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n GraphNode
		var tags, body string
		if err := rows.Scan(&n.Slug, &n.Title, &tags, &n.Area, &body, &n.UpdatedBy, &n.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		n.Tags, n.Excerpt = splitTags(tags), excerpt(body)
		g.Nodes = append(g.Nodes, n)
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT n.slug, l.target FROM note_links l JOIN notes n ON n.id = l.src_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[GraphEdge]bool{}
	for rows.Next() {
		var e GraphEdge
		if err := rows.Scan(&e.Source, &e.Target); err != nil {
			return nil, err
		}
		if t, ok := keys[e.Target]; ok {
			e.Target = t.slug
			if e.Target != e.Source && !seen[e] {
				seen[e] = true
				g.Edges = append(g.Edges, e)
			}
		} else {
			g.Missing = append(g.Missing, e)
		}
	}
	sort.Slice(g.Edges, func(i, j int) bool {
		return g.Edges[i].Source+g.Edges[i].Target < g.Edges[j].Source+g.Edges[j].Target
	})
	return g, rows.Err()
}
