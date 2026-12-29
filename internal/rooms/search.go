package rooms

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"
)

// MigrateSearch creates the external-content index and backfills old rooms
// in the same transaction. Later starts can rely on the triggers alone.
func MigrateSearch(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='room_messages_fts')`).Scan(&exists); err != nil || exists {
		return err
	}
	if _, err := tx.Exec(`
		CREATE VIRTUAL TABLE room_messages_fts USING fts5(
			body, content='room_messages', content_rowid='id', tokenize='porter unicode61'
		);
		CREATE TRIGGER room_messages_ai AFTER INSERT ON room_messages BEGIN
			INSERT INTO room_messages_fts(rowid, body) VALUES (new.id, new.body);
		END;
		CREATE TRIGGER room_messages_ad AFTER DELETE ON room_messages BEGIN
			INSERT INTO room_messages_fts(room_messages_fts,rowid, body) VALUES ('delete', old.id, old.body);
		END;
		CREATE TRIGGER room_messages_au AFTER UPDATE OF body, id ON room_messages BEGIN
			INSERT INTO room_messages_fts(room_messages_fts,rowid, body) VALUES ('delete', old.id, old.body);
			INSERT INTO room_messages_fts(rowid, body) VALUES (new.id, new.body);
		END;
		INSERT INTO room_messages_fts(room_messages_fts) VALUES ('rebuild');`); err != nil {
		return err
	}
	return tx.Commit()
}

type SearchHit struct {
	ID        int64  `json:"id"`
	Room      string `json:"room"`
	Title     string `json:"title"`
	Author    string `json:"author"`
	Snippet   string `json:"snippet"`
	CreatedAt string `json:"created_at"`
}

// Search matches all words as literal prefixes. An empty room searches
// across open and archived rooms for the manager. It never advances receipts.
func (s *Store) Search(ctx context.Context, room, query string, limit int) ([]SearchHit, error) {
	terms := strings.FieldsFunc(query, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) })
	hits := []SearchHit{}
	if len(terms) == 0 {
		return hits, nil
	}
	if len(terms) > 64 {
		return nil, fmt.Errorf("%w: search for at most 64 words", ErrInvalid)
	}
	for i, w := range terms {
		terms[i] = `"` + w + `"*`
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.room, r.title, m.author, snippet(room_messages_fts, 0, char(2), char(3), '…', 20), m.created_at
		FROM room_messages_fts JOIN room_messages m ON m.id = room_messages_fts.rowid
		JOIN rooms r ON r.id = m.room
		WHERE r.kind!='assistant' AND room_messages_fts MATCH ? AND (? = '' OR m.room = ?)
		ORDER BY rank, m.id DESC LIMIT ?`, strings.Join(terms, " "), room, room, min(limit, 100))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.ID, &h.Room, &h.Title, &h.Author, &h.Snippet, &h.CreatedAt); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}
