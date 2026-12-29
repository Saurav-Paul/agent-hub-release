package vault

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/storage"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, nil, filepath.Join(dir, "vault.key")), dir
}

func ptr(s string) *string { return &s }

func TestValuesAreEncryptedAndWriteOnly(t *testing.T) {
	ctx := context.Background()
	s, dir := newStore(t)
	const secret = "hunter2-very-secret"
	if _, err := s.Put(ctx, "DB_PASSWORD", ptr("the db"), ptr(secret), nil, false); err != nil {
		t.Fatal(err)
	}
	// Not in the database file in plain text.
	raw, _ := os.ReadFile(filepath.Join(dir, "hub.db"))
	wal, _ := os.ReadFile(filepath.Join(dir, "hub.db-wal"))
	if strings.Contains(string(raw)+string(wal), secret) {
		t.Fatal("value stored in plain text")
	}
	if info, _ := os.Stat(filepath.Join(dir, "vault.key")); info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", info.Mode())
	}
	// Not in any listing.
	list, _ := s.List(ctx)
	b, _ := json.Marshal(list)
	if strings.Contains(string(b), secret) || !list[0].Set {
		t.Fatalf("listing %s", b)
	}
	// Expanded for the gateway.
	got, err := s.Expand(ctx, "postgres://u:{{vault:DB_PASSWORD}}@h/db")
	if err != nil || got != "postgres://u:"+secret+"@h/db" {
		t.Fatalf("expand %q %v", got, err)
	}
}

func TestAgentsFillButDontReplace(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	if _, err := s.Put(ctx, "API_KEY", ptr("for x"), nil, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Expand(ctx, "{{vault:API_KEY}}"); !errors.Is(err, ErrNoValue) {
		t.Fatalf("empty entry expanded: %v", err)
	}
	if _, err := s.Put(ctx, "API_KEY", nil, ptr("one"), nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "API_KEY", nil, ptr("two"), nil, true); !errors.Is(err, ErrInvalid) {
		t.Fatal("agent replaced a set value")
	}
	if _, err := s.Put(ctx, "API_KEY", nil, ptr("two"), nil, false); err != nil { // the user may
		t.Fatal(err)
	}
	if v, _ := s.Value(ctx, "API_KEY"); v != "two" {
		t.Fatalf("value %q", v)
	}
	if _, err := s.Expand(ctx, "{{vault:NOPE}}"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown entry: %v", err)
	}
	if _, err := s.Put(ctx, "bad name", nil, nil, nil, false); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad name accepted")
	}
}

func TestRevealOnlyViewable(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	yes := true
	s.Put(ctx, "HIDDEN", nil, ptr("h"), nil, false)
	s.Put(ctx, "SHOWN", nil, ptr("v"), &yes, false)
	if _, err := s.Reveal(ctx, "HIDDEN"); !errors.Is(err, ErrHidden) {
		t.Fatalf("hidden revealed: %v", err)
	}
	if v, err := s.Reveal(ctx, "SHOWN"); err != nil || v != "v" {
		t.Fatalf("reveal %q %v", v, err)
	}
	// Changing the value keeps the flag.
	s.Put(ctx, "SHOWN", nil, ptr("v2"), nil, false)
	if v, _ := s.Reveal(ctx, "SHOWN"); v != "v2" {
		t.Fatalf("reveal after change %q", v)
	}
}
