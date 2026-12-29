package sessions

import (
	"strings"
	"testing"

	"agent-hub/internal/projects"
)

func TestDraftTaskNote(t *testing.T) {
	ctx := t.Context()
	f := setup(t, `{"worth":true,"title":"Taskdock get_issue answers Markdown","body":"Parse the heading and the field lines above the first section.","area":"Projects","tags":["taskdock"]}`)
	long := strings.Repeat("The lookup failed because the answer was Markdown, not JSON. ", 5)
	task := projects.Task{ID: 7, Project: "agent-hub", Title: "Read taskdock tickets", Details: long, Ticket: "PRO-1"}
	c, err := f.s.DraftTaskNote(ctx, nil, task)
	if err != nil || c == nil || c.Kind != "note" || c.Session != "task-agent-hub-7" || !strings.Contains(c.Body, "Source: [agent-hub #7]") {
		t.Fatalf("draft %+v %v", c, err)
	}
	if !strings.Contains(f.prompt, "Ticket: PRO-1") || !strings.Contains(f.prompt, "marked done") {
		t.Fatalf("prompt:\n%s", f.prompt)
	}
	// Worth a note: saved at once, listed as accepted.
	kept, _ := f.s.Captures(ctx, "accepted")
	if len(kept) != 1 || c.Status != "accepted" {
		t.Fatalf("captures %+v", kept)
	}
	if n, err := f.notes.Get(ctx, c.Result); err != nil || n.Title != "Taskdock get_issue answers Markdown" {
		t.Fatalf("note %+v %v", n, err)
	}

	// Nothing lasting: no draft.
	f.answer(`{"worth":false,"title":"","body":""}`)
	if c, err := f.s.DraftTaskNote(ctx, nil, task); err != nil || c != nil {
		t.Fatalf("an empty lesson drafted: %+v %v", c, err)
	}
	// A bare title is not worth a model call.
	f.prompt = ""
	if c, err := f.s.DraftTaskNote(ctx, nil, projects.Task{ID: 8, Project: "agent-hub", Title: "Tidy"}); err != nil || c != nil || f.prompt != "" {
		t.Fatalf("a bare task asked the model: %+v %v %q", c, err, f.prompt)
	}
}
