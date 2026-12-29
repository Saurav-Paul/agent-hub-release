package rooms

import (
	"errors"
	"strings"
	"testing"
)

func TestAddTeamAddsThePresetUnderFreeNames(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	s.Roles = fakeRoles{"planner": "Plan.", "builder": "Build.", "reviewer": "Review."}
	id := headlessRoom(t, s) // Otter, Lark and Finch are taken
	if _, err := s.AddTeam(ctx, id, "plan-build-review", "Add a dark mode.", 3, 0); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Totoro": "planner", "Ponyo": "builder", "Kiki": "reviewer"}
	eventually(t, "three first turns", func() bool {
		for n := range want {
			if turnsOf(memberOf(t, s, id, n)) != 1 || r.Running(id, n) {
				return false
			}
		}
		return true
	})
	for n, role := range want {
		m := memberOf(t, s, id, n)
		if !m.Headless || m.Role != role || m.RoleBy != "manager" {
			t.Fatalf("%s: %+v", n, m)
		}
	}
	room, _ := s.Get(ctx, id)
	for _, m := range room.Members {
		if want[m.Name] != "" && m.CostCap != 3 {
			t.Fatalf("%s cap %v", m.Name, m.CostCap)
		}
	}
	// One message gives the task to all three, and each first turn quotes it.
	ms, _ := s.Messages(ctx, id, 0, 0)
	var tasks int
	for _, m := range ms {
		if m.Author == "manager" && m.Body == "Add a dark mode." {
			tasks++
		}
	}
	if tasks != 1 {
		t.Fatalf("%d task messages", tasks)
	}
	for _, turn := range f.seen() {
		if !strings.Contains(turn.Prompt, "Add a dark mode.") {
			t.Fatalf("%s's first prompt has no task", turn.Name)
		}
	}
	if got := f.seen(); len(got) != 3 {
		t.Fatalf("%d turns", len(got))
	}
}

func TestAddTeamAddsNobodyWhenOneCannotJoin(t *testing.T) {
	s, _, _, ctx := headlessStore(t)
	s.Roles = fakeRoles{"builder": "Build."} // no tester
	id := headlessRoom(t, s)
	before, _ := s.Get(ctx, id)
	if _, err := s.AddTeam(ctx, id, "build-test", "", 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.AddTeam(ctx, id, "no-such-team", "", 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.AddTeam(ctx, id, "build-pair", "", -1, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative cap: %v", err)
	}
	after, _ := s.Get(ctx, id)
	if len(after.Members) != len(before.Members) {
		t.Fatalf("members %d, were %d", len(after.Members), len(before.Members))
	}
}

// A member that joined and then failed to get its role must not stay in the
// room, and neither must the team members added before it.
func TestAddTeamUndoesAMemberThatFailedAfterJoining(t *testing.T) {
	s, _, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	s.Roles = fakeRoles{"builder": "Build.", "reviewer": "Review."}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_second BEFORE UPDATE OF role ON room_members
		WHEN new.name = 'Ponyo' BEGIN SELECT RAISE(ABORT, 'role failed'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTeam(ctx, id, "build-pair", "test", 0, 0); err == nil {
		t.Fatal("expected the add to fail")
	}
	room, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range room.Members {
		if (m.Name == "Ponyo" || m.Name == "Totoro") && m.In() {
			t.Errorf("failed team left %s in the room", m.Name)
		}
	}
}

func TestTeamNamesNeverRunOut(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range teamNames {
		if seen[n[:1]] {
			t.Fatalf("%s shares a first letter", n)
		}
		seen[n[:1]] = true
	}
	if teamName(0) != "Totoro" || teamName(len(teamNames)) != "Totoro2" || teamName(2*len(teamNames)+1) != "Ponyo3" {
		t.Fatalf("names %s %s %s", teamName(0), teamName(len(teamNames)), teamName(2*len(teamNames)+1))
	}
}
