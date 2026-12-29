package main

import (
	"context"
	"path/filepath"
	"testing"

	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
)

// Pip's review: only the exact hook agent-hub wrote before is upgraded. A
// hook of the user's that names the same URL stays as it is.
func TestOnlyTheOldGeneratedHookIsUpgraded(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), settings.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	prefs := settings.New(db, nil, t.TempDir())
	addr := "127.0.0.1:7788"
	url := "http://" + addr + "/api/sessions/end?agent=codex"
	old, err := prefs.PutHook(ctx, settings.Hook{Event: "SessionEnd", Timeout: 5, Codex: true,
		Command:     "curl -sf -m 3 -X POST -H 'Content-Type: application/json' --data-binary @- \"" + url + "\" || true",
		Description: "agent-hub: when a Codex session ends, count what it used and propose what to keep"})
	if err != nil {
		t.Fatal(err)
	}
	mine := settings.Hook{Event: "SessionStart", Matcher: "startup", Timeout: 8, Claude: true,
		Command: "my-script \"http://" + addr + "/api/memories/hook?agent=claude\"", Description: "mine"}
	if mine, err = prefs.PutHook(ctx, mine); err != nil {
		t.Fatal(err)
	}
	ensureSessionHooks(ctx, prefs, addr)
	hooks, _ := prefs.Hooks(ctx)
	for _, h := range hooks {
		switch h.ID {
		case old.ID:
			if h.Timeout != 3 {
				t.Fatalf("old generated hook not upgraded: %+v", h)
			}
		case mine.ID:
			if h != mine {
				t.Fatalf("the user's hook changed: %+v", h)
			}
		}
	}
}
