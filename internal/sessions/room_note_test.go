package sessions

import (
	"strings"
	"testing"
	"unicode/utf8"

	"agent-hub/internal/rooms"
)

func TestRoomNoteIsSaved(t *testing.T) {
	f := setup(t, `{"purpose":"Restore service","decisions":"Rollback","outcome":"Online","open_items":"Add metrics"}`)
	ctx := t.Context()
	if _, err := f.s.db.Exec(rooms.Schema); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(f.s.db, nil)
	r, err := rs.Create(ctx, "manager", "Recovery", "Investigate outage", "/work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<101)
		INSERT INTO room_messages(room,author,body,created_at) SELECT ?, 'manager', 'sample-'||i||'!', 'x' FROM seq`, r.ID); err != nil {
		t.Fatal(err)
	}
	title := "Verify service"
	if _, err := rs.SaveTask(ctx, r.ID, "manager", rooms.TaskInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := rs.Archive(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	c, err := f.s.DraftRoomNote(ctx, rs, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Investigate outage", "sample-1!", "sample-101!", "Verify service"} {
		if !strings.Contains(f.prompt, part) {
			t.Fatalf("missing %q in prompt", part)
		}
	}
	if c.Kind != "note" || c.Status != "accepted" || c.Session != r.ID || c.Folder != "/work" {
		t.Fatalf("capture: %+v", c)
	}
	for _, part := range []string{"## Purpose", "## Decisions", "Rollback", "## Outcome", "## Open items", "[" + r.ID + "](/rooms/" + r.ID + ")"} {
		if !strings.Contains(c.Body, part) {
			t.Fatalf("missing %s in %q", part, c.Body)
		}
	}
	// Saved at once.
	if n, err := f.notes.Get(ctx, c.Result); err != nil || n.Body != c.Body {
		t.Fatalf("saved note: %+v, %v", n, err)
	}
}

func TestLongRoomNoteKeepsLatestOutcome(t *testing.T) {
	f := setup(t, `{"purpose":"Check logs","decisions":"Retry","outcome":"Done","open_items":"None"}`)
	ctx := t.Context()
	if _, err := f.s.db.Exec(rooms.Schema); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(f.s.db, nil)
	r, err := rs.Create(ctx, "manager", "Long room", "Check logs", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Post(ctx, r.ID, "manager", nil, "", "Early message"+strings.Repeat("ü", 50000)+"latest result"); err != nil {
		t.Fatal(err)
	}
	c, err := f.s.DraftRoomNote(ctx, rs, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(f.prompt) || !strings.Contains(f.prompt, "latest result") || strings.Contains(f.prompt, "Early message") || !strings.Contains(c.Why, "most recent") {
		t.Fatalf("unexpected truncation, prompt length %d, explanation %q", len(f.prompt), c.Why)
	}
}

func TestIncompleteRoomNote(t *testing.T) {
	f := setup(t, `{"purpose":"partial"}`)
	ctx := t.Context()
	if _, err := f.s.db.Exec(rooms.Schema); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(f.s.db, nil)
	r, err := rs.Create(ctx, "manager", "Test", "Check partial responses", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DraftRoomNote(ctx, rs, r.ID); err == nil {
		t.Fatal("accepted incomplete summary")
	}
	if list, err := f.s.Captures(ctx, "open"); err != nil || len(list) != 0 {
		t.Fatalf("unexpected drafts: %v, %v", list, err)
	}
}

func TestRoomDraftRetryAfterFailure(t *testing.T) {
	f := setup(t, `{"purpose":"partial"}`)
	ctx := t.Context()
	if _, err := f.s.db.Exec(rooms.Schema); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(f.s.db, nil)
	r, err := rs.Create(ctx, "manager", "Plan", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	if !f.s.QueueRoomNote(rs, r.ID) || !f.s.QueueRoomNote(rs, r.ID) || len(f.s.drafts) != 1 {
		t.Fatal("duplicate draft")
	}
	f.s.runRoomDraft(ctx, <-f.s.drafts)
	if !f.s.QueueRoomNote(rs, r.ID) || len(f.s.drafts) != 1 {
		t.Fatal("failed draft could not be retried")
	}
}
