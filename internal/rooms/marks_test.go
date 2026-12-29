package rooms

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func markOf(t *testing.T, s *Store, room string, id int64) []MessageMark {
	t.Helper()
	ms, err := s.Messages(context.Background(), room, id-1, 1)
	if err != nil || len(ms) != 1 {
		t.Fatalf("message %d: %v", id, err)
	}
	return ms[0].Marks
}

func TestReactionsAndPicks(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch
	plan, err := s.Post(ctx, id, "Lark", nil, "plan", "Split: I take the API, Finch the UI.")
	if err != nil {
		t.Fatal(err)
	}
	mark := func(by string, in MarkInput) error {
		in.Message = plan.ID
		_, err := s.SetMark(ctx, id, by, in)
		return err
	}
	if err := mark("Otter", MarkInput{Mark: "approve"}); err != nil {
		t.Fatal(err)
	}
	if err := mark("Lark", MarkInput{Mark: "agree"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("own message: %v", err)
	}
	if err := mark("Otter", MarkInput{Mark: "cheers"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown mark: %v", err)
	}
	// Disagreeing needs a reason, which reaches the author as a message.
	if err := mark("Finch", MarkInput{Mark: "disagree"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disagree without a note: %v", err)
	}
	if err := mark("Finch", MarkInput{Mark: "disagree", Note: "the UI needs the API first"}); err != nil {
		t.Fatal(err)
	}
	if !roomSays(t, s, id, "Finch disagrees with #") {
		t.Fatal("the reason did not reach Lark")
	}

	// One picker at a time; only it closes or releases its pick.
	if err := mark("Otter", MarkInput{Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	if err := mark("Finch", MarkInput{Mark: Pick}); err == nil || !strings.Contains(err.Error(), "Otter has picked") {
		t.Fatalf("second pick: %v", err)
	}
	if err := mark("Finch", MarkInput{Mark: Done}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("done by another: %v", err)
	}
	if err := mark("Finch", MarkInput{Mark: Pick, Remove: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("release by another: %v", err)
	}
	if err := mark("Otter", MarkInput{Mark: Done}); err != nil {
		t.Fatal(err)
	}
	got := markOf(t, s, id, plan.ID)
	var names []string
	for _, m := range got {
		names = append(names, m.By+":"+m.Mark)
	}
	if strings.Join(names, " ") != "Otter:approve Finch:disagree Otter:pick Otter:done" {
		t.Fatalf("marks %v", names)
	}
	if err := mark("Otter", MarkInput{Mark: Pick, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if s.picker(ctx, id, plan.ID) != "" || len(markOf(t, s, id, plan.ID)) != 2 {
		t.Fatalf("release left %v", markOf(t, s, id, plan.ID))
	}

	// The manager's approval and a pick for a member reach them.
	if err := mark("manager", MarkInput{Mark: "approve"}); err != nil {
		t.Fatal(err)
	}
	if !roomSays(t, s, id, "The manager approved #") {
		t.Fatal("approval not told to Lark")
	}
	if err := mark("manager", MarkInput{Mark: Pick, For: "Finch"}); err != nil {
		t.Fatal(err)
	}
	if s.picker(ctx, id, plan.ID) != "Finch" || !roomSays(t, s, id, "The manager asked Finch to take #") {
		t.Fatal("pick for Finch")
	}
	if err := mark("Otter", MarkInput{Mark: Pick, For: "Finch"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a member picking for another: %v", err)
	}

	// Lark hears of the marks once, others' only; read messages carry them.
	in, err := s.Read(ctx, id, "Lark")
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, m := range in.Marks {
		seen = append(seen, m.By+":"+m.Mark)
	}
	if strings.Join(seen, " ") != "Otter:approve Finch:disagree manager:approve Finch:pick" {
		t.Fatalf("new marks %v", seen)
	}
	if again, _ := s.Read(ctx, id, "Lark"); len(again.Marks) != 0 {
		t.Fatalf("marks told twice: %+v", again.Marks)
	}
	in, _ = s.Read(ctx, id, "Finch")
	for _, m := range in.Messages {
		if m.ID == plan.ID && len(m.Marks) == 0 {
			t.Fatal("read message without its marks")
		}
	}
}

func TestTheLeadAnswersTheManagerFirst(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch: Otter is lead
	if r := memberRoom(t, s, id); r.Lead != "Otter" {
		t.Fatalf("lead %q", r.Lead)
	}
	ask, err := s.Post(ctx, id, "manager", nil, "", "What is going on?")
	if err != nil {
		t.Fatal(err)
	}
	due := func(name string) bool {
		latest, _, err := s.forMember(ctx, id, name, 0)
		if err != nil {
			t.Fatal(err)
		}
		return latest >= ask.ID
	}
	if !due("Otter") || due("Lark") || due("Finch") {
		t.Fatal("only the lead is woken at first")
	}
	// A message to Lark by name is not held.
	if _, err := s.Post(ctx, id, "manager", []string{"Lark"}, "", "Lark, check the logs"); err != nil {
		t.Fatal(err)
	}
	if !due("Lark") {
		t.Fatal("a message by name was held")
	}
	// A pick prevents a second wake for the same request.
	if _, err := s.SetMark(ctx, id, "Otter", MarkInput{Message: ask.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	if due("Finch") {
		t.Fatal("a pick woke a bystander")
	}

	// A separate message sent to all is still delivered.
	ask2, _ := s.Post(ctx, id, "manager", nil, "", "And now?")
	if due2 := func() bool { l, _, _ := s.forMember(ctx, id, "Finch", ask.ID+1); return l >= ask2.ID }; due2() {
		t.Fatal("second ask not held")
	}
	s.Post(ctx, id, "Otter", nil, "", "On it.")
	if l, _, _ := s.forMember(ctx, id, "Finch", ask2.ID); l <= ask2.ID {
		t.Fatal("held after the lead answered")
	}
	s.LeadWait = 50 * time.Millisecond
	ask3, _ := s.Post(ctx, id, "manager", nil, "", "Anyone?")
	time.Sleep(80 * time.Millisecond)
	if l, _, _ := s.forMember(ctx, id, "Finch", ask3.ID-1); l != ask3.ID {
		t.Fatal("held past the wait")
	}

	// The manager can choose the lead; one that leaves falls back.
	if err := s.SetLead(ctx, id, "finch"); err != nil {
		t.Fatal(err)
	}
	if r := memberRoom(t, s, id); r.Lead != "Finch" || r.LeadChoice != "Finch" {
		t.Fatalf("lead %q choice %q", r.Lead, r.LeadChoice)
	}
	if err := s.SetLead(ctx, id, "Nobody"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown lead: %v", err)
	}
	if err := s.Leave(ctx, id, "Finch", ""); err != nil {
		t.Fatal(err)
	}
	if r := memberRoom(t, s, id); r.Lead != "Otter" {
		t.Fatalf("lead after Finch left: %q", r.Lead)
	}
}

// Headless members: the lead takes a turn for the manager's message to
// everyone; the others only once it has picked it.
func TestHeadlessMembersWaitForTheLead(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	for _, n := range []string{"Kestrel", "Wren"} {
		if _, err := s.AddHeadless(ctx, id, n, "claude", "", "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	idle := func(n string, turns int) func() bool {
		return func() bool { m := memberOf(t, s, id, n); return turnsOf(m) == turns && !r.Running(id, n) }
	}
	eventually(t, "first turns", func() bool { return idle("Kestrel", 1)() && idle("Wren", 1)() })
	if err := s.SetLead(ctx, id, "Kestrel"); err != nil {
		t.Fatal(err)
	}
	ask, err := s.Post(ctx, id, "manager", nil, "", "Review the email")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the lead's turn", idle("Kestrel", 2))
	time.Sleep(150 * time.Millisecond)
	if turnsOf(memberOf(t, s, id, "Wren")) != 1 {
		t.Fatal("Wren woke before the lead took it up")
	}
	if _, err := s.SetMark(ctx, id, "Kestrel", MarkInput{Message: ask.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if turnsOf(memberOf(t, s, id, "Wren")) != 1 {
		t.Fatal("the pick woke Wren")
	}
	s.Post(ctx, id, "Kestrel", []string{"Wren"}, "", "Please review")
	eventually(t, "Wren's direct assignment", idle("Wren", 2))
}

// Lark's review of phase 1: marks belong to their room and its members,
// their ids are never reused, and a reason is sent once, to whoever wrote
// the message.
func TestMarksStayWithTheirRoom(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch
	ask, _ := s.Post(ctx, id, "manager", nil, "", "Plan the release.")
	if _, err := s.SetMark(ctx, id, "Lark", MarkInput{Message: ask.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}

	// A member that leaves gives up its unfinished picks; done ones stay.
	if err := s.Leave(ctx, id, "Lark", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: ask.ID, Mark: Pick}); err != nil {
		t.Fatalf("pick after the picker left: %v", err)
	}
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: ask.ID, Mark: Done}); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave(ctx, id, "Finch", ""); err != nil {
		t.Fatal(err)
	}
	if got := markOf(t, s, id, ask.ID); len(got) != 2 {
		t.Fatalf("a finished pick went with Finch: %v", got)
	}

	// A member's reason reaches the manager too, and only once.
	q, _ := s.Post(ctx, id, "manager", []string{"Otter"}, "", "Ship on Friday?")
	for range 2 {
		if _, err := s.SetMark(ctx, id, "Otter", MarkInput{Message: q.ID, Mark: "unclear", Note: "which Friday?"}); err != nil {
			t.Fatal(err)
		}
	}
	ms, _ := s.Messages(ctx, id, q.ID, 100)
	n := 0
	for _, m := range ms {
		if m.Author == "Otter" && m.To == "manager" && strings.Contains(m.Body, "which Friday?") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the manager got the reason %d times", n)
	}

	// Deleting the room takes its marks: a new room's message is free.
	if err := s.Archive(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	var left int
	s.db.QueryRow(`SELECT count(*) FROM room_marks WHERE room = ?`, id).Scan(&left)
	if left != 0 {
		t.Fatalf("%d marks outlived their room", left)
	}
}

func TestNewMarksAreNeverMissed(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	s.Read(ctx, id, "Lark")
	a, _ := s.Post(ctx, id, "Otter", nil, "", "first")
	b, _ := s.Post(ctx, id, "Finch", nil, "", "second")

	// Taking back the newest mark and making another gives a new id.
	s.SetMark(ctx, id, "Finch", MarkInput{Message: a.ID, Mark: "agree"})
	s.Read(ctx, id, "Lark")
	s.SetMark(ctx, id, "Finch", MarkInput{Message: a.ID, Mark: "agree", Remove: true})
	s.SetMark(ctx, id, "Finch", MarkInput{Message: a.ID, Mark: "approve"})
	if in, _ := s.Read(ctx, id, "Lark"); len(in.Marks) != 1 || in.Marks[0].Mark != "approve" {
		t.Fatalf("new marks after a removal: %+v", in.Marks)
	}

	// Its own marks do not crowd out others' in a page.
	for i := range marksPage {
		s.db.Exec(`INSERT INTO room_marks (room, message, member, mark, created_at) VALUES (?, ?, 'Lark', ?, ?)`, id, b.ID, fmt.Sprint("x", i), now())
	}
	s.SetMark(ctx, id, "Otter", MarkInput{Message: b.ID, Mark: "agree"})
	if in, _ := s.Read(ctx, id, "Lark"); len(in.Marks) != 1 || in.Marks[0].By != "Otter" {
		t.Fatalf("others' mark behind its own: %+v", in.Marks)
	}
	// More than a page: it is told, and the next read has the rest.
	for i := range marksPage + 5 {
		s.db.Exec(`INSERT INTO room_marks (room, message, member, mark, created_at) VALUES (?, ?, 'Otter', ?, ?)`, id, b.ID, fmt.Sprint("y", i), now())
	}
	in, _ := s.Read(ctx, id, "Lark")
	if len(in.Marks) != marksPage || !in.MoreMarks {
		t.Fatalf("first page %d more %v", len(in.Marks), in.MoreMarks)
	}
	if in, _ = s.Read(ctx, id, "Lark"); len(in.Marks) != 5 || in.MoreMarks {
		t.Fatalf("second page %d more %v", len(in.Marks), in.MoreMarks)
	}
}

// A member that reads the manager's message while it waits for the lead
// (woken for another one) sees it flagged, and is woken for it later.
func TestAHeldMessageReadEarlyStillWakes(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter leads
	s.LeadWait = 50 * time.Millisecond
	s.Read(ctx, id, "Finch")
	ask, _ := s.Post(ctx, id, "manager", nil, "", "Who takes the migration?")
	s.Post(ctx, id, "Lark", []string{"Finch"}, "", "Finch, a quick question")
	in, err := s.Read(ctx, id, "Finch")
	if err != nil {
		t.Fatal(err)
	}
	flagged := false
	for _, m := range in.Messages {
		if m.ID == ask.ID {
			flagged = m.WaitingForLead
		}
	}
	if !flagged {
		t.Fatal("the held message was not flagged")
	}
	s.releaseHolds(ctx)
	if roomSays(t, s, id, "no longer waits for the lead") {
		t.Fatal("released before the wait")
	}
	time.Sleep(80 * time.Millisecond)
	s.releaseHolds(ctx)
	s.releaseHolds(ctx)
	ms, _ := s.Messages(ctx, id, ask.ID, 100)
	n := 0
	for _, m := range ms {
		if m.Author == "agent-hub" && m.To == "Finch" && strings.Contains(m.Body, fmt.Sprintf("#%d to everyone no longer waits", ask.ID)) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("Finch was told %d times", n)
	}
	if l, _, _ := s.forMember(ctx, id, "Finch", in.Messages[len(in.Messages)-1].ID); l == 0 {
		t.Fatal("the notice does not wake Finch")
	}
}

// Read receipts for held messages do not turn a pick into another wake.
func TestPickedHoldsAreDroppedSilently(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter leads
	s.Read(ctx, id, "Finch")
	a, _ := s.Post(ctx, id, "manager", nil, "", "First ask")
	b, _ := s.Post(ctx, id, "manager", nil, "", "Second ask")
	s.Post(ctx, id, "Lark", []string{"Finch"}, "", "Finch, a quick question")
	s.Read(ctx, id, "Finch")
	told := func(n int64) int {
		ms, _ := s.Messages(ctx, id, 0, 1000)
		c := 0
		for _, m := range ms {
			if m.Author == "agent-hub" && m.To == "Finch" && strings.Contains(m.Body, fmt.Sprintf("#%d", n)) && strings.Contains(m.Body, "no longer waits") {
				c++
			}
		}
		return c
	}
	s.SetMark(ctx, id, "Otter", MarkInput{Message: a.ID, Mark: Pick})
	s.releaseHolds(ctx)
	if told(a.ID) != 0 || told(b.ID) != 0 {
		t.Fatalf("after the first pick: a %d b %d", told(a.ID), told(b.ID))
	}
	s.Read(ctx, id, "Finch")
	s.SetMark(ctx, id, "Otter", MarkInput{Message: b.ID, Mark: Pick})
	s.releaseHolds(ctx)
	s.releaseHolds(ctx)
	if told(b.ID) != 0 {
		t.Fatalf("the second held message woke %d times", told(b.ID))
	}
}

// Lark: a mark read and taken back before the table was rebuilt must not
// hide the next one behind marks_read.
func TestRebuiltMarksStartPastWhatWasRead(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	msg, _ := s.Post(ctx, id, "Otter", nil, "", "hello")
	for _, q := range []string{
		`DROP TABLE room_marks`,
		`CREATE TABLE room_marks (id INTEGER PRIMARY KEY, room TEXT NOT NULL, message INTEGER NOT NULL, member TEXT NOT NULL COLLATE NOCASE, mark TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`UPDATE room_members SET marks_read = 1 WHERE name = 'Lark'`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := addLead(s.db); err != nil {
		t.Fatal(err)
	}
	if err := addLead(s.db); err != nil {
		t.Fatal("second run:", err)
	}
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: msg.ID, Mark: "agree"}); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.Read(ctx, id, "Lark"); len(in.Marks) != 1 {
		t.Fatalf("the new mark hid behind marks_read: %+v", in.Marks)
	}
}

func TestPlannerAndAnsweredBroadcast(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	id := headlessRoom(t, s)
	s.Roles = fakeRoles{"planner": "Plan."}
	if _, err := s.SetRole(ctx, id, "Lark", "planner", "manager"); err != nil {
		t.Fatal(err)
	}
	if memberRoom(t, s, id).Lead != "Lark" {
		t.Fatal("planner should lead")
	}
	if err := s.SetLead(ctx, id, "Finch"); err != nil || memberRoom(t, s, id).Lead != "Finch" {
		t.Fatal("manager choice should win")
	}
	ask, _ := s.Post(ctx, id, "manager", nil, "", "How far along?")
	s.LeadWait = time.Nanosecond
	if _, err := s.Reply(ctx, id, "Finch", ask.ID, []string{"Lark"}, "", "check"); err != nil {
		t.Fatal(err)
	}
	if latest, _, _ := s.forMember(ctx, id, "Otter", ask.ID-1); latest != ask.ID {
		t.Fatal("relay counted as an answer")
	}
	if _, err := s.Reply(ctx, id, "Finch", ask.ID, []string{"manager"}, "", "Ready"); err != nil {
		t.Fatal(err)
	}
	if latest, _, _ := s.forMember(ctx, id, "Otter", ask.ID-1); latest != 0 {
		t.Fatal("already answered", latest)
	}
}
