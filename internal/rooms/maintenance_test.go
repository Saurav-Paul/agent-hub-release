package rooms

import (
	"testing"
	"time"
)

func TestOverdueClearsOnAnswerOrDecision(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	r, err := s.Create(ctx, "manager", "Example", "Work", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-11 * time.Minute).UTC().Format(time.RFC3339)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO room_messages(room,author,to_whom,kind,body,created_at,state)
 VALUES(?1,'Jay','manager','question','question',?2,''),(?1,'Jay','manager','message','private',?2,'needs approval'),
 (?1,'Jay','manager','question','too new',?3,'')`, r.ID, old, now.UTC().Format(time.RFC3339))
	exec(`INSERT INTO tool_approvals(room,member,server,tool,args,message,created_at)
 SELECT room,author,'test','test','{}',id,created_at FROM room_messages WHERE body='private'`)
	check := func(want int) {
		t.Helper()
		got, err := s.Overdue(ctx, now.Add(-10*time.Minute))
		if err != nil || len(got) != want {
			t.Fatalf("want %d: %+v %v", want, got, err)
		}
	}
	check(2)
	exec("INSERT INTO room_messages(room,author,to_whom,kind,body,created_at) VALUES(?,'manager','Jaybird','answer','unrelated',?)", r.ID, old)
	check(2)
	exec("UPDATE room_messages SET state='approved' WHERE body='private'")
	check(1)
	exec("INSERT INTO room_messages(room,author,to_whom,kind,body,created_at) VALUES(?,'manager','Jay','answer','ok',?)", r.ID, old)
	check(0)
}
