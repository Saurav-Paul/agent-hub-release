// Package vault keeps secrets that server settings refer to as
// {{vault:NAME}}. Values are encrypted at rest and write-only: nothing in
// the API, the web app or MCP returns one. Only the gateway reads them, to
// start a server.
package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/events"
)

var (
	ErrNotFound = errors.New("no such vault entry")
	ErrInvalid  = errors.New("invalid")
	ErrNoValue  = errors.New("vault entry has no value yet")
	ErrHidden   = errors.New("hidden")
)

const Schema = `
CREATE TABLE IF NOT EXISTS vault (
	name        TEXT PRIMARY KEY,
	description TEXT NOT NULL DEFAULT '',
	value       BLOB, -- nonce || AES-GCM sealed value; NULL until set
	viewable    INTEGER NOT NULL DEFAULT 0, -- the user may read it back in the web app
	created_by  TEXT NOT NULL DEFAULT '',
	updated_by  TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);
`

var (
	validName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	// Ref is how settings point at an entry.
	Ref = regexp.MustCompile(`\{\{\s*vault:([A-Za-z0-9_]+)\s*\}\}`)
)

// Migrate adds columns newer than an existing vault table.
func Migrate(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('vault') WHERE name = 'viewable'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE vault ADD COLUMN viewable INTEGER NOT NULL DEFAULT 0`)
	return err
}

// Entry is what anyone may see of a secret: everything but the value.
type Entry struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Set         bool      `json:"set"`
	Viewable    bool      `json:"viewable"`
	CreatedBy   string    `json:"created_by"`
	UpdatedBy   string    `json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
	UsedBy      []string  `json:"used_by"` // filled in by the caller, who knows the servers
}

type Store struct {
	db      *sql.DB
	bus     *events.Bus
	keyPath string
	once    sync.Once
	aead    cipher.AEAD
	keyErr  error
}

// New keeps the encryption key in keyPath, created on first use (mode 0600).
func New(db *sql.DB, bus *events.Bus, keyPath string) *Store {
	return &Store{db: db, bus: bus, keyPath: keyPath}
}

func (s *Store) cipher() (cipher.AEAD, error) {
	s.once.Do(func() {
		key, err := os.ReadFile(s.keyPath)
		if errors.Is(err, os.ErrNotExist) {
			key = make([]byte, 32)
			if _, err = rand.Read(key); err == nil {
				if err = os.MkdirAll(filepath.Dir(s.keyPath), 0o700); err == nil {
					err = os.WriteFile(s.keyPath, key, 0o600)
				}
			}
		}
		if err == nil && len(key) != 32 {
			err = fmt.Errorf("vault key %s is not 32 bytes", s.keyPath)
		}
		if err != nil {
			s.keyErr = err
			return
		}
		block, _ := aes.NewCipher(key)
		s.aead, s.keyErr = cipher.NewGCM(block)
	})
	return s.aead, s.keyErr
}

func (s *Store) seal(name, value string) ([]byte, error) {
	a, err := s.cipher()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	// The name is bound in, so a value can't be moved to another entry.
	return a.Seal(nonce, nonce, []byte(value), []byte(name)), nil
}

func (s *Store) open(name string, sealed []byte) (string, error) {
	a, err := s.cipher()
	if err != nil {
		return "", err
	}
	if len(sealed) < a.NonceSize() {
		return "", fmt.Errorf("vault entry %s is damaged", name)
	}
	plain, err := a.Open(nil, sealed[:a.NonceSize()], sealed[a.NonceSize():], []byte(name))
	if err != nil {
		return "", fmt.Errorf("vault entry %s can't be decrypted (was the key replaced?)", name)
	}
	return string(plain), nil
}

func (s *Store) List(ctx context.Context) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, description, value IS NOT NULL, viewable, created_by, updated_by, updated_at FROM vault ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at string
		if err := rows.Scan(&e.Name, &e.Description, &e.Set, &e.Viewable, &e.CreatedBy, &e.UpdatedBy, &at); err != nil {
			return nil, err
		}
		e.UpdatedAt, _ = time.Parse(time.RFC3339, at)
		e.UsedBy = []string{}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Put creates an entry or changes it. A nil description, value or viewable
// leaves that part as it is (a new entry starts hidden). With keepValue, an entry that already has a value
// keeps it: agents may fill in a secret but not swap one out.
func (s *Store) Put(ctx context.Context, name string, description, value *string, viewable *bool, keepValue bool) (*Entry, error) {
	if !validName.MatchString(name) {
		return nil, fmt.Errorf("%w name %q: use capitals, digits and _ (like OY_PROD_DB_PASSWORD)", ErrInvalid, name)
	}
	if value != nil && *value == "" {
		return nil, fmt.Errorf("%w: an empty value; leave it out to keep the entry without one", ErrInvalid)
	}
	src := events.SourceOf(ctx)
	now := time.Now().UTC().Format(time.RFC3339)
	var hasValue bool
	err := s.db.QueryRowContext(ctx, `SELECT value IS NOT NULL FROM vault WHERE name = ?`, name).Scan(&hasValue)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if keepValue && hasValue && value != nil {
		return nil, fmt.Errorf("%w: %s already has a value; only the user can replace it, in agent-hub's Vault", ErrInvalid, name)
	}
	var sealed []byte
	if value != nil {
		if sealed, err = s.seal(name, *value); err != nil {
			return nil, err
		}
	}
	if !exists {
		desc := ""
		if description != nil {
			desc = strings.TrimSpace(*description)
		}
		_, err = s.db.ExecContext(ctx, `INSERT INTO vault (name, description, value, viewable, created_by, updated_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, name, desc, sealed, viewable != nil && *viewable, src, src, now, now)
	} else {
		q := `UPDATE vault SET updated_by = ?, updated_at = ?`
		args := []any{src, now}
		if description != nil {
			q += `, description = ?`
			args = append(args, strings.TrimSpace(*description))
		}
		if viewable != nil {
			q += `, viewable = ?`
			args = append(args, *viewable)
		}
		if value != nil {
			q += `, value = ?`
			args = append(args, sealed)
		}
		_, err = s.db.ExecContext(ctx, q+` WHERE name = ?`, append(args, name)...)
	}
	if err != nil {
		return nil, err
	}
	s.publish("vault.saved", name, src, value != nil)
	return s.get(ctx, name)
}

func (s *Store) get(ctx context.Context, name string) (*Entry, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Name == name {
			return &all[i], nil
		}
	}
	return nil, ErrNotFound
}

func (s *Store) Delete(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM vault WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.publish("vault.removed", name, events.SourceOf(ctx), true)
	return nil
}

// Reveal returns a value the user marked viewable, for the web app.
func (s *Store) Reveal(ctx context.Context, name string) (string, error) {
	var viewable bool
	err := s.db.QueryRowContext(ctx, `SELECT viewable FROM vault WHERE name = ?`, name).Scan(&viewable)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if !viewable {
		return "", fmt.Errorf("%w: %s isn't viewable", ErrHidden, name)
	}
	return s.Value(ctx, name)
}

// Value is for the gateway, to start a server, and for Reveal.
func (s *Store) Value(ctx context.Context, name string) (string, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT value FROM vault WHERE name = ?`, name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s; add it in agent-hub's Vault", ErrNotFound, name)
	}
	if err != nil {
		return "", err
	}
	if sealed == nil {
		return "", fmt.Errorf("%w: %s; set it in agent-hub's Vault", ErrNoValue, name)
	}
	return s.open(name, sealed)
}

// Expand replaces every {{vault:NAME}} in text with its value.
func (s *Store) Expand(ctx context.Context, text string) (string, error) {
	var firstErr error
	out := Ref.ReplaceAllStringFunc(text, func(m string) string {
		v, err := s.Value(ctx, Ref.FindStringSubmatch(m)[1])
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return v
	})
	return out, firstErr
}

// Names lists the entries text refers to.
func Names(text string) []string {
	var out []string
	for _, m := range Ref.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

func (s *Store) publish(typ, name, src string, valueChanged bool) {
	if s.bus == nil {
		return
	}
	title := ""
	if valueChanged {
		title = "value"
	}
	s.bus.Publish(events.Event{Type: typ, Key: name, Title: title, Source: src})
}
