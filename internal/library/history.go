package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Every version of an item is kept, so any change (an accepted suggestion
// above all) can be looked at again and undone.

const historySchema = `
CREATE TABLE IF NOT EXISTS library_versions (
	kind        TEXT NOT NULL,
	name        TEXT NOT NULL,
	version     INTEGER NOT NULL,
	description TEXT NOT NULL,
	extra       TEXT NOT NULL,
	body        TEXT NOT NULL,
	files       TEXT NOT NULL, -- JSON [{path, content (base64), exec}]
	source      TEXT NOT NULL DEFAULT '',
	note        TEXT NOT NULL DEFAULT '', -- why: the reason of an accepted suggestion
	at          TEXT NOT NULL,
	PRIMARY KEY (kind, name, version),
	FOREIGN KEY (kind, name) REFERENCES library(kind, name) ON DELETE CASCADE
);
`

type Snapshot struct {
	Version     int         `json:"version"`
	Description string      `json:"description"`
	Extra       string      `json:"extra"`
	Body        string      `json:"body"`
	Files       []snapFile  `json:"files,omitempty"`
	Source      string      `json:"source"`
	Note        string      `json:"note,omitempty"`
	At          time.Time   `json:"at"`
	Meta        *VersionRef `json:"-"`
}

type snapFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Exec    bool   `json:"exec"`
}

// VersionRef is one entry of an item's history, without its content.
type VersionRef struct {
	Version int       `json:"version"`
	Source  string    `json:"source"`
	Note    string    `json:"note,omitempty"`
	At      time.Time `json:"at"`
}

// snapshot records the item as it is now. Errors are logged by callers'
// absence: history is a convenience and never fails a save.
func (s *Store) snapshot(ctx context.Context, it *Item, files []File, note string) {
	fs := make([]snapFile, 0, len(files))
	for _, f := range files {
		fs = append(fs, snapFile{f.Path, f.Content, f.Exec})
	}
	b, _ := json.Marshal(fs)
	s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO library_versions (kind, name, version, description, extra, body, files, source, note, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		it.Kind, it.Name, it.Version, it.Description, it.Extra, it.Body, string(b), it.UpdatedBy, note, now())
}

func (s *Store) History(ctx context.Context, kind Kind, name string) ([]VersionRef, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT version, source, note, at FROM library_versions
		WHERE kind = ? AND name = ? ORDER BY version DESC`, kind, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VersionRef{}
	for rows.Next() {
		var v VersionRef
		var at string
		if err := rows.Scan(&v.Version, &v.Source, &v.Note, &at); err != nil {
			return nil, err
		}
		v.At = parseTime(at)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) Version(ctx context.Context, kind Kind, name string, version int) (*Snapshot, error) {
	var sn Snapshot
	var files, at string
	err := s.db.QueryRowContext(ctx, `
		SELECT version, description, extra, body, files, source, note, at FROM library_versions
		WHERE kind = ? AND name = ? AND version = ?`, kind, name, version).
		Scan(&sn.Version, &sn.Description, &sn.Extra, &sn.Body, &files, &sn.Source, &sn.Note, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("version %d of %s %s: %w", version, kind, name, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	sn.At = parseTime(at)
	json.Unmarshal([]byte(files), &sn.Files)
	return &sn, nil
}

// Restore makes an old version current again, as a new version on top of
// baseVersion.
func (s *Store) Restore(ctx context.Context, kind Kind, name string, version, baseVersion int) (*Item, error) {
	sn, err := s.Version(ctx, kind, name, version)
	if err != nil {
		return nil, err
	}
	files := make([]File, 0, len(sn.Files))
	for _, f := range sn.Files {
		files = append(files, File{FileInfo: FileInfo{Path: f.Path, Exec: f.Exec}, Content: f.Content})
	}
	return s.replace(ctx, kind, name, Fields{sn.Description, sn.Extra, sn.Body}, files, baseVersion,
		fmt.Sprintf("restored version %d", version))
}

// replace writes all of an item's fields and files at once.
func (s *Store) replace(ctx context.Context, kind Kind, name string, f Fields, files []File, baseVersion int, note string) (*Item, error) {
	if err := checkExtra(f.Extra); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(ctx, kind, name, baseVersion, func(tx *sql.Tx, _, _ string) error {
		if _, err := tx.ExecContext(ctx, `UPDATE library SET description = ?, extra = ?, body = ? WHERE kind = ? AND name = ?`,
			f.Description, f.Extra, f.Body, kind, name); err != nil {
			return err
		}
		return replaceFiles(ctx, tx, kind, name, files)
	}); err != nil {
		return nil, err
	}
	return s.afterWriteNote(ctx, kind, name, note)
}
