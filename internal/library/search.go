package library

import (
	"context"
	"database/sql"
	"strings"
)

// Skills and agents are searched by their whole text, like notes.

const searchSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS library_fts USING fts5(
	name, description, body, content='library', content_rowid='rowid', tokenize='porter unicode61'
);
CREATE TRIGGER IF NOT EXISTS library_ai AFTER INSERT ON library BEGIN
	INSERT INTO library_fts(rowid, name, description, body) VALUES (new.rowid, new.name, new.description, new.body);
END;
CREATE TRIGGER IF NOT EXISTS library_ad AFTER DELETE ON library BEGIN
	INSERT INTO library_fts(library_fts, rowid, name, description, body) VALUES ('delete', old.rowid, old.name, old.description, old.body);
END;
CREATE TRIGGER IF NOT EXISTS library_au AFTER UPDATE ON library BEGIN
	INSERT INTO library_fts(library_fts, rowid, name, description, body) VALUES ('delete', old.rowid, old.name, old.description, old.body);
	INSERT INTO library_fts(rowid, name, description, body) VALUES (new.rowid, new.name, new.description, new.body);
END;
`

// Migrate brings databases made by older versions up to date: it indexes
// items saved before search existed.
func Migrate(db *sql.DB) error {
	_, err := db.Exec(`INSERT INTO library_fts(library_fts) VALUES ('rebuild')`)
	return err
}

// Hit is a search result; Snippet marks matches with \x02 and \x03.
type Hit struct {
	Kind        Kind   `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Snippet     string `json:"snippet"`
}

// Search finds skills and agents whose name, description or instructions
// match every word, or failing that any word.
func (s *Store) Search(ctx context.Context, query string, kind Kind, limit int) ([]Hit, error) {
	terms := strings.Fields(strings.Map(func(r rune) rune {
		if r == '"' || r == '*' || r == '(' || r == ')' || r == ':' || r == '^' {
			return ' '
		}
		return r
	}, query))
	if len(terms) == 0 {
		return []Hit{}, nil
	}
	for i, t := range terms {
		terms[i] = `"` + t + `"*`
	}
	hits, err := s.search(ctx, strings.Join(terms, " "), kind, limit)
	if err == nil && len(hits) == 0 && len(terms) > 1 {
		hits, err = s.search(ctx, strings.Join(terms, " OR "), kind, limit)
	}
	return hits, err
}

func (s *Store) search(ctx context.Context, match string, kind Kind, limit int) ([]Hit, error) {
	q := `SELECT l.kind, l.name, l.description, snippet(library_fts, 2, char(2), char(3), '…', 20)
		FROM library_fts JOIN library l ON l.rowid = library_fts.rowid
		WHERE library_fts MATCH ?`
	args := []any{match}
	if kind != "" {
		q += ` AND l.kind = ?`
		args = append(args, kind)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY bm25(library_fts, 10, 5, 1) LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.Kind, &h.Name, &h.Description, &h.Snippet); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
