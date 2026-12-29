package rooms

import (
	"errors"
	"reflect"
	"testing"
)

func sampleTemplate() RoomTemplate {
	return RoomTemplate{Title: "Pair", Purpose: "Review the changes", Task: "Start with tests", Agents: []PresetAgent{
		{Kind: "claude", Role: "builder", Access: "write", Model: "sonnet", CostCap: 3.5},
		{Kind: "codex", Role: "reviewer", Access: "read", TokenCap: 12000},
	}}
}

func TestTemplateLifecycle(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review"}
	in := sampleTemplate()
	saved, err := s.SaveTemplate(ctx, in)
	if err != nil || saved.ID == "" {
		t.Fatalf("save: %+v %v", saved, err)
	}
	in.ID = saved.ID
	in.Title = "Pair on tests"
	if _, err = s.SaveTemplate(ctx, in); err != nil {
		t.Fatal(err)
	}
	list, err := New(s.db, nil).Templates(ctx)
	if err != nil || !reflect.DeepEqual(list, []RoomTemplate{in}) {
		t.Fatalf("reload: %+v %v", list, err)
	}
	r, err := s.CreateWithTeam(ctx, list[0], t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != in.Title || r.Task != in.Purpose || len(r.Members) != 2 {
		t.Fatalf("room %+v", r)
	}
	for i, m := range r.Members {
		a := in.Agents[i]
		if !m.Headless || !m.In() || m.Model != a.Model || m.Access != a.Access || m.Role != a.Role || m.RoleBy != "manager" || m.Kind != a.Kind || m.CostCap != a.CostCap || m.TokenCap != a.TokenCap {
			t.Fatalf("member %+v", m)
		}
	}
	ms, err := s.Messages(ctx, r.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	last := ms[len(ms)-1]
	if last.Author != "manager" || last.To != "Totoro,Ponyo" || last.Body != in.Task {
		t.Fatalf("task %+v", last)
	}
	if err = s.DeleteTemplate(ctx, in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveTemplate(ctx, in); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resurrected deleted template: %v", err)
	}
	if _, err = s.Get(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
}

func TestTemplateValidationAndRollback(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review"}
	folder := t.TempDir()
	for _, a := range []PresetAgent{{Kind: "other"}, {Kind: "codex", Access: "all"}, {Kind: "codex", Model: "--flag"}, {Kind: "claude", Role: "missing"}, {Kind: "claude", CostCap: -1}, {Kind: "codex", TokenCap: -1}} {
		in := sampleTemplate()
		in.Agents[1] = a
		if _, err := s.SaveTemplate(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("saved invalid %+v: %v", a, err)
		}
		if _, err := s.CreateWithTeam(ctx, in, folder); !errors.Is(err, ErrInvalid) {
			t.Errorf("created invalid %+v: %v", a, err)
		}
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_task BEFORE INSERT ON room_messages WHEN new.author='manager' BEGIN SELECT RAISE(ABORT,'task failed'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWithTeam(ctx, sampleTemplate(), folder); err == nil {
		t.Fatal("expected failure")
	}
	for _, table := range []string{"rooms", "room_members", "room_messages", "room_templates"} {
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s has %d leftovers: %v", table, n, err)
		}
	}
}
