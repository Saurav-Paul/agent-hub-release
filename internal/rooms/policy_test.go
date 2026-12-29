package rooms

import (
	"strings"
	"testing"
)

func TestPolicyNoticeOnlyInRoomsUsingServer(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	a, _ := s.Create(ctx, "manager", "A", "Work", t.TempDir())
	b, _ := s.Create(ctx, "manager", "B", "Work", t.TempDir())
	if err := s.RecordServerUse(ctx, a.ID, "warehouse"); err != nil {
		t.Fatal(err)
	}
	s.ServerPolicyChanged(ctx, "warehouse", "ask", "allow")
	s.ServerPolicyChanged(ctx, "warehouse", "allow", "allow")
	s.ServerPolicyChanged(ctx, "other", "off", "allow")
	for _, r := range []*Room{a, b} {
		ms, err := s.Messages(ctx, r.ID, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range ms {
			if m.Author == "agent-hub" && strings.Contains(m.Body, "warehouse changed from ask to allow") {
				n++
			}
		}
		if r == a && n != 1 || r == b && n != 0 {
			t.Fatal(r.ID, n)
		}
	}
}
