package sessions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-hub/internal/rooms"
)

func TestRoomSummaryThresholdAndReview(t *testing.T) {
	f := setup(t, `{"summary":"Plan approved."}`)
	ctx := t.Context()
	if _, err := f.s.db.Exec(rooms.Schema); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(f.s.db, nil)
	r, err := rs.Create(ctx, "manager", "Long room", "Plan a release", "")
	if err != nil {
		t.Fatal(err)
	}
	add := func(author string, n int) {
		t.Helper()
		if _, err := f.s.db.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<?)
 INSERT INTO room_messages(room,author,body,created_at) SELECT ?, ?, 'sample-'||i||'!', 'x' FROM seq`, n, r.ID, author); err != nil {
			t.Fatal(err)
		}
	}
	due := func(want int) {
		t.Helper()
		ids, err := rs.DueSummaries(ctx)
		if err != nil || len(ids) != want || (want == 1 && ids[0] != r.ID) {
			t.Fatalf("due: %v, %v", ids, err)
		}
	}
	add("agent-hub", 2)
	add("manager", 59)
	due(0)
	add("manager", 1)
	due(1)
	for range 2 {
		if !f.s.QueueRoomSummary(rs, r.ID) {
			t.Fatal("queue full")
		}
	}
	f.s.ShowRoomSummary(ctx, rs, r)
	if r.Summary == nil || !r.Summary.Busy || len(f.s.summaries) != 1 {
		t.Fatalf("queue: %+v", r.Summary)
	}
	run := f.s.run
	f.s.run = func(ctx context.Context, prompt, schema string) (json.RawMessage, error) {
		add("manager", 1)
		return run(ctx, prompt, schema)
	}
	f.s.runRoomSummary(ctx, <-f.s.summaries)
	due(0)
	f.s.ShowRoomSummary(ctx, rs, r)
	first := r.Summary
	if first.Busy || first.Body != "Plan approved." || first.Through == 0 || first.At == "" || !strings.Contains(f.prompt, "Plan a release") || !strings.Contains(f.prompt, "sample-59!") {
		t.Fatalf("summary: %+v", first)
	}
	add("manager", 59)
	due(1)
	f.s.run = func(_ context.Context, prompt, _ string) (json.RawMessage, error) {
		if !strings.Contains(prompt, first.Body) {
			t.Error("did not include previous summary")
		}
		return nil, context.DeadlineExceeded
	}
	f.s.QueueRoomSummary(rs, r.ID)
	f.s.runRoomSummary(ctx, <-f.s.summaries)
	f.s.ShowRoomSummary(ctx, rs, r)
	if !r.Summary.Failed || r.Summary.Body != first.Body || r.Summary.Through != first.Through {
		t.Fatalf("lost previous summary: %+v", r.Summary)
	}
	due(0)
	if _, err := f.s.db.Exec("DELETE FROM rooms WHERE id=?", r.ID); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveSummary(ctx, r.ID, first.Through, "late"); err != nil {
		t.Fatal(err)
	}
	if summary, err := rs.LatestSummary(ctx, r.ID); err != nil || summary.Body != "" {
		t.Fatalf("orphaned summary: %+v, %v", summary, err)
	}
}
