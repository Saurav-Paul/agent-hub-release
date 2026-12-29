package rooms

import (
	"agent-hub/internal/events"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-hub/internal/storage"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, nil)
	s.NudgeDelay = 0
	return s
}

// fakeWaker records what it types; terminals listed in busy are mid-turn
// and in gone have closed.
type fakeWaker struct {
	mu   sync.Mutex
	sent []string
	busy map[string]bool
	gone map[string]bool
}

func (w *fakeWaker) Send(terminal, text string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy[terminal] {
		return ErrBusy
	}
	w.sent = append(w.sent, terminal+": "+text)
	return nil
}

func (w *fakeWaker) State(terminal string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy[terminal] {
		return "working"
	}
	return "idle"
}

func (w *fakeWaker) Gone(terminal string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gone[terminal]
}

func (w *fakeWaker) woke() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, x := range w.sent {
		out = append(out, strings.SplitN(x, ":", 2)[0])
	}
	return out
}

func (w *fakeWaker) reset() {
	w.mu.Lock()
	w.sent = nil
	w.mu.Unlock()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(what)
}

func settle() { time.Sleep(30 * time.Millisecond) }

// room makes a room with Otter (Claude, t1), Lark (Codex, t2) and
// Finch (Codex, t3) in it.
func room(t *testing.T, s *Store) string {
	t.Helper()
	ctx := context.Background()
	r, err := s.Create(ctx, "Otter", "", "Build the thing\nwith details", "/work")
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Build the thing" || !strings.HasPrefix(r.ID, "room-") {
		t.Fatalf("room %+v", r)
	}
	for _, m := range []struct{ name, kind, term string }{{"Otter", "claude", "t1"}, {"Lark", "codex", "t2"}, {"Finch", "codex", "t3"}} {
		if _, err := s.Join(ctx, r.ID, m.name, m.kind, m.term); err != nil {
			t.Fatal(err)
		}
	}
	return r.ID
}

func TestNames(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	for _, bad := range []string{"", "lark", "LARK", "manager", "all", "two words", strings.Repeat("x", 21), "-dash"} {
		if _, err := s.Join(ctx, id, bad, "codex", "t9"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("joined as %q: %v", bad, err)
		}
	}
	if _, err := s.Join(ctx, id, "Wren", "codex", "t2"); !errors.Is(err, ErrInvalid) {
		t.Fatal("one pane joined twice")
	}
	r, err := s.Join(ctx, id, "Wren-2", "claude", "t4")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Members) != 4 || r.Budget != Leash {
		t.Fatalf("members %d, leash %d", len(r.Members), r.Budget)
	}
	// Claiming another member's name to post is refused, and so is the
	// wrong kind of agent under one's own.
	if _, err := s.Member(ctx, id, "Lark", "claude"); !errors.Is(err, ErrInvalid) {
		t.Fatal("Claude posted as Lark")
	}
	if _, err := s.Member(ctx, id, "Nobody", "codex"); !errors.Is(err, ErrInvalid) {
		t.Fatal("a stranger posted")
	}
	if m, err := s.Member(ctx, id, "lark", "codex"); err != nil || m.Name != "Lark" {
		t.Fatalf("names are not case-blind: %v", err)
	}
}

func TestAddressingAndReceipts(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	w := &fakeWaker{}
	s.Waker = w
	id := room(t, s)

	// To the whole room: everyone else is woken.
	if _, err := s.Post(ctx, id, "Otter", nil, "plan", "I suggest A"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Lark and Finch woken", func() bool { return len(w.woke()) == 2 })
	if got := strings.Join(w.woke(), ","); got != "t2,t3" && got != "t3,t2" {
		t.Fatalf("woke %s", got)
	}
	// Not again until each has read.
	s.Post(ctx, id, "Otter", nil, "", "and B")
	settle()
	if len(w.woke()) != 2 {
		t.Fatalf("woken twice: %v", w.woke())
	}
	// Still unread long after the wake: a newer message wakes it again, so
	// a member that caught up without room_read is not left deaf.
	// Old messages do not count; only how long ago the wake reached the pane.
	// Lark writes now, so Finch is the one woken and not yet reading.
	finchWakes := func() []string {
		w.mu.Lock()
		defer w.mu.Unlock()
		var out []string
		for _, x := range w.sent {
			if strings.HasPrefix(x, "t3: ") {
				out = append(out, x)
			}
		}
		return out
	}
	s.db.Exec(`UPDATE room_messages SET created_at = ? WHERE room = ?`, time.Now().Add(-5*time.Minute).UTC().Format(time.RFC3339Nano), id)
	s.Post(ctx, id, "Lark", nil, "", "and C")
	settle()
	if len(finchWakes()) != 1 {
		t.Fatalf("woken again within the grace: %v", finchWakes())
	}
	s.db.Exec(`UPDATE room_members SET nudged_at = ? WHERE room = ?`, time.Now().Add(-5*time.Minute).UTC().Format(time.RFC3339Nano), id)
	s.Post(ctx, id, "Lark", nil, "", "and C2")
	eventually(t, "Finch woken again", func() bool { return len(finchWakes()) == 2 })
	// It names who wrote since its first wake: Otter's "and B" and Lark.
	if again := finchWakes()[1]; !strings.Contains(again, "from Otter and Lark.") {
		t.Fatalf("second wake %q", again)
	}
	s.Post(ctx, id, "Lark", nil, "", "and D")
	settle()
	if len(finchWakes()) != 2 {
		t.Fatalf("woken again within the grace: %v", finchWakes())
	}
	s.Read(ctx, id, "Lark")
	s.Read(ctx, id, "Finch")

	// To one by name: only Lark is woken, but Finch sees it too.
	w.reset()
	m, err := s.Post(ctx, id, "Otter", []string{"@lark"}, "", "Lark, your view?")
	if err != nil || m.To != "Lark" {
		t.Fatalf("%+v %v", m, err)
	}
	eventually(t, "Lark woken", func() bool { return len(w.woke()) == 1 })
	settle()
	if w.woke()[0] != "t2" || len(w.woke()) != 1 {
		t.Fatalf("woke %v", w.woke())
	}
	if !strings.Contains(w.sent[0], `as: "Lark"`) {
		t.Fatalf("the wake-up does not name its reader: %q", w.sent[0])
	}
	finch, _ := s.Read(ctx, id, "Finch")
	if len(finch.Messages) != 1 || finch.Messages[0].To != "Lark" {
		t.Fatalf("Finch sees %+v", finch.Messages)
	}

	// Otter sees who has read what.
	otter, _ := s.Read(ctx, id, "Otter")
	others := map[string]Other{}
	for _, o := range otter.Others {
		others[o.Name] = o
	}
	if len(others) != 2 || len(others["Lark"].Unread) != 1 || len(others["Finch"].Unread) != 0 || others["Lark"].State != "idle" {
		t.Fatalf("others %+v", otter.Others)
	}
	s.Read(ctx, id, "Lark")
	if otter, _ = s.Read(ctx, id, "Otter"); len(otter.Others[0].Unread)+len(otter.Others[1].Unread) != 0 {
		t.Fatalf("after reading %+v", otter.Others)
	}

	// Several names, unknown names and oneself.
	if m, _ := s.Post(ctx, id, "Otter", []string{"Lark", "Finch"}, "", "both of you"); m.To != "Lark,Finch" {
		t.Fatalf("to %q", m.To)
	}
	for _, to := range [][]string{{"Nobody"}, {"Otter"}} {
		if _, err := s.Post(ctx, id, "Otter", to, "", "x"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("posted to %v", to)
		}
	}
}

func TestQuestionsWaitForTheManager(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	q, _ := s.Post(ctx, id, "Lark", nil, "question", "A or B?")
	if q.To != "manager" {
		t.Fatalf("question to %q", q.To)
	}
	if r, _ := s.Get(ctx, id); r.Waiting != 1 {
		t.Fatalf("waiting %d", r.Waiting)
	}
	s.Post(ctx, id, "Otter", nil, "answer", "The manager says A")
	if r, _ := s.Get(ctx, id); r.Waiting != 0 {
		t.Fatal("a relayed answer did not count")
	}
	s.Post(ctx, id, "Finch", nil, "question", "And C?")
	s.Post(ctx, id, "manager", []string{"Finch"}, "", "Yes")
	if r, _ := s.Get(ctx, id); r.Waiting != 0 {
		t.Fatal("the manager's answer did not count")
	}
}

func TestLeavingArchivesAndJoiningRevives(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	str := func(v string) *string { return &v }
	task, _ := s.SaveTask(ctx, id, "Lark", TaskInput{Title: str("UI"), Owner: str("Lark"), Status: str("doing"), Files: &[]string{"web"}})
	s.Post(ctx, id, "Otter", nil, "", "hello")

	if err := s.Leave(ctx, id, "Lark", "done with my part"); err != nil {
		t.Fatal(err)
	}
	tasks, _ := s.Tasks(ctx, id)
	if tasks[0].Owner != "" || !strings.Contains(tasks[0].Note, "Lark left") {
		t.Fatalf("task %+v", tasks[0])
	}
	if _, err := s.Post(ctx, id, "Otter", []string{"Lark"}, "", "x"); !errors.Is(err, ErrInvalid) {
		t.Fatal("wrote to a member who left")
	}
	// Someone else may take the name only while Lark is out of the room;
	// Lark coming back keeps its place in the conversation.
	r, err := s.Join(ctx, id, "lark", "codex", "t7")
	if err != nil {
		t.Fatal(err)
	}
	var lark Member
	for _, m := range r.Members {
		if m.Name == "Lark" {
			lark = m
		}
	}
	if lark.Terminal != "t7" || !lark.In() {
		t.Fatalf("Lark back %+v", lark)
	}
	in, _ := s.Read(ctx, id, "Lark")
	if len(in.Messages) == 0 || !strings.Contains(in.Messages[len(in.Messages)-1].Body, "Lark (Codex) is back") {
		t.Fatalf("Lark reads %+v", in.Messages)
	}
	if _, err := s.Join(ctx, id, "Otter", "codex", "t8"); !errors.Is(err, ErrInvalid) {
		t.Fatal("took a name in use")
	}

	for _, n := range []string{"Otter", "Lark", "Finch"} {
		s.Leave(ctx, id, n, "")
	}
	if r, _ := s.Get(ctx, id); r.Status != "archived" {
		t.Fatalf("status %s", r.Status)
	}
	if _, err := s.Post(ctx, id, "manager", nil, "", "anyone?"); !errors.Is(err, ErrInvalid) {
		t.Fatal("posted to an archived room")
	}
	if _, err := s.Join(ctx, id, "Otter", "codex", "t9"); !errors.Is(err, ErrInvalid) {
		t.Fatal("a Codex took a Claude member's old name")
	}
	if r, err = s.Join(ctx, id, "Heron", "claude", "t9"); err != nil || r.Status != "open" {
		t.Fatalf("revive %+v %v", r, err)
	}
	_ = task
}

func TestWatcherWakesWhenIdleAndDropsClosedPanes(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	w := &fakeWaker{busy: map[string]bool{"t1": true}, gone: map[string]bool{}}
	s.Waker = w
	id := room(t, s)
	s.Read(ctx, id, "Otter")
	s.Post(ctx, id, "Lark", []string{"Otter"}, "review", "Line 12 is wrong")
	s.Post(ctx, id, "Lark", nil, "question", "Keep the old API?")
	settle()
	if len(w.woke()) != 0 {
		t.Fatal("typed into a busy agent")
	}
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	go s.Watch(wctx, 2*time.Millisecond)
	settle()
	if len(w.woke()) != 0 {
		t.Fatal("woke a busy agent")
	}
	w.mu.Lock()
	w.busy["t1"] = false
	w.mu.Unlock()
	eventually(t, "Otter woken once idle", func() bool { return len(w.woke()) == 1 })
	settle()
	if len(w.woke()) != 1 || w.woke()[0] != "t1" {
		t.Fatalf("woke %v", w.woke())
	}

	// A pane that closes takes its member out of the room.
	w.mu.Lock()
	w.gone["t3"] = true
	w.mu.Unlock()
	eventually(t, "Finch out", func() bool {
		r, _ := s.Get(ctx, id)
		for _, m := range r.Members {
			if m.Name == "Finch" {
				return !m.In()
			}
		}
		return false
	})
	msgs, _ := s.Messages(ctx, id, 0, 0)
	if last := msgs[len(msgs)-1]; last.Kind != "left" || !strings.Contains(last.Body, "Finch left: its pane closed") {
		t.Fatalf("last %+v", last)
	}
}

func TestFileClaims(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	str := func(v string) *string { return &v }
	files := func(v ...string) *[]string { return &v }

	api, err := s.SaveTask(ctx, id, "Otter", TaskInput{Title: str("API"), Owner: str("otter"), Status: str("doing"), Files: files("./internal/api", "cmd/main.go")})
	if err != nil || api.Owner != "Otter" {
		t.Fatalf("%+v %v", api, err)
	}
	for _, f := range []string{"internal/api/rooms.go", "internal", "cmd/*.go"} {
		if _, err := s.SaveTask(ctx, id, "Lark", TaskInput{Title: str("x"), Owner: str("Lark"), Files: files(f)}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Lark claimed %s: %v", f, err)
		}
	}
	if _, err := s.SaveTask(ctx, id, "Lark", TaskInput{Title: str("x"), Owner: str("Nobody")}); !errors.Is(err, ErrInvalid) {
		t.Fatal("owner outside the room")
	}
	ui, err := s.SaveTask(ctx, id, "Lark", TaskInput{Title: str("UI"), Owner: str("Lark"), Files: files("web/src")})
	if err != nil {
		t.Fatal(err)
	}
	s.SaveTask(ctx, id, "Otter", TaskInput{ID: api.ID, Status: str("done")})
	if _, err := s.SaveTask(ctx, id, "Lark", TaskInput{ID: ui.ID, Files: files("web/src", "internal/api/rooms.go")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveTask(ctx, id, "Lark", TaskInput{ID: ui.ID, Status: str("shipped")}); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad status accepted")
	}
}

func TestLeash(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	s.Leash = 2
	s.Post(ctx, id, "Otter", nil, "", "one")
	s.Post(ctx, id, "Lark", nil, "", "two")
	if _, err := s.Post(ctx, id, "Finch", nil, "", "three"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("past the leash: %v", err)
	}
	if _, err := s.Post(ctx, id, "Finch", []string{"manager"}, "question", "May we go on?"); err != nil {
		t.Fatalf("asking the manager is always allowed: %v", err)
	}
	// The manager writing starts the count again.
	s.Post(ctx, id, "manager", []string{"Finch"}, "", "Go on.")
	if r, _ := s.Get(ctx, id); r.Used != 0 {
		t.Fatalf("used %d after the manager wrote", r.Used)
	}
	if _, err := s.Post(ctx, id, "Finch", nil, "", "three"); err != nil {
		t.Fatal(err)
	}
}

type fakePanes struct {
	splits  [][]string
	fail    bool
	failAt  int                 // with no fail set, the split that fails, counted from 1
	running map[string][]string // app → terminals
	screens map[string]string
	opened  map[string][]string // room → terminals launched for it
	closed  []string
	runErr  error // what Running fails with, as when Herdr is closed
}

func (p *fakePanes) PaneOf(terminal string) (string, error) { return "p" + terminal[1:], nil }

func (p *fakePanes) Split(pane, direction string, argv []string) (string, string, error) {
	if p.fail || p.failAt == len(p.splits)+1 {
		return "", "", errors.New("no window")
	}
	p.splits = append(p.splits, append([]string{pane, direction}, argv...))
	n := len(p.splits)
	return "p" + string(rune('8'+n)), "t" + string(rune('8'+n)), nil
}

// Tab records a new tab as a split of pane "tab", direction its name.
func (p *fakePanes) Tab(name, folder string, argv []string) (string, string, error) {
	if p.fail {
		return "", "", errors.New("no window")
	}
	return p.Split("tab", name, argv)
}

func (p *fakePanes) Running(app string) ([]string, error) {
	if p.runErr != nil {
		return nil, p.runErr
	}
	if p.running == nil {
		return []string{"t1"}, nil
	}
	return p.running[app], nil
}

func (p *fakePanes) Screen(terminal string) (string, error) { return p.screens[terminal], nil }

// Opened is what the test set, or else the splits launched for the room.
func (p *fakePanes) Opened(room string) ([]string, error) {
	if p.runErr != nil {
		return nil, p.runErr
	}
	if p.opened != nil {
		return p.opened[room], nil
	}
	var out []string
	for i, sp := range p.splits {
		if launchedFor(sp[2:], room) {
			out = append(out, "t"+string(rune('9'+i)))
		}
	}
	return out, nil
}
func (p *fakePanes) Close(terminal string) error {
	p.closed = append(p.closed, terminal)
	return nil
}

func TestPairInvitesThePartnerIntoItsPane(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	w := &fakeWaker{}
	s.Waker = w
	panes := &fakePanes{}
	s.Panes = panes
	chat := func(room string) []string { return []string{"agent-hub", "room", room} }

	if _, err := s.StartPair(ctx, "claude", "Otter", "claude", "t1", "", "/w", "", "x", chat); !errors.Is(err, ErrInvalid) {
		t.Fatal("paired with its own kind")
	}
	r, err := s.StartPair(ctx, "claude", "Otter", "codex", "t1", "", "/w/it's", "Rooms", "Add rooms", chat)
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Rooms" || len(r.Members) != 1 || r.Members[0].Name != "Otter" || r.Members[0].Terminal != "t1" {
		t.Fatalf("room %+v", r)
	}
	if len(panes.splits) != 2 {
		t.Fatalf("splits %v", panes.splits)
	}
	partner, chatPane := panes.splits[0], panes.splits[1]
	if partner[0] != "p1" || partner[1] != "right" || !strings.Contains(partner[4], `cd '/w/it'\''s' && codex '`+InviteMark) {
		t.Fatalf("partner pane %q", partner)
	}
	if chatPane[0] != "p9" || chatPane[1] != "down" || chatPane[4] != r.ID {
		t.Fatalf("chat pane %q", chatPane)
	}
	if !launchedFor(partner[2:], r.ID) || !launchedFor([]string{"/bin/agent-hub", "room", r.ID}, r.ID) {
		t.Fatal("the pair's panes are not recognised as its own")
	}

	// The invitation seats the partner in the pane opened for it, whatever
	// its shell says, and only once.
	token := strings.SplitN(strings.SplitN(partner[4], `invite: "`, 2)[1], `"`, 2)[0]
	if _, err := s.Seat(ctx, r.ID, "claude", "", "", token); !errors.Is(err, ErrInvalid) {
		t.Fatal("a Claude used a Codex invitation")
	}
	term, err := s.Seat(ctx, r.ID, "codex", "t2w", "", token)
	if err != nil || term != "t9" {
		t.Fatalf("seated in %q: %v", term, err)
	}
	if _, err := s.Join(ctx, r.ID, "Lark", "codex", term); err != nil {
		t.Fatal(err)
	}
	s.Used(ctx, r.ID, "Lark", token)
	if _, err := s.Seat(ctx, r.ID, "codex", "", "", token); !errors.Is(err, ErrInvalid) {
		t.Fatal("an invitation was used twice")
	}
	in, _ := s.Read(ctx, r.ID, "Lark")
	if len(in.Messages) < 2 || !strings.Contains(in.Messages[1].Body, "Add rooms") {
		t.Fatalf("Lark reads %+v", in.Messages)
	}

	// Ending the room archives it and closes the panes opened for it.
	panes.opened = map[string][]string{r.ID: {"t9", "t10"}}
	if err := s.Archive(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	r, _ = s.Get(ctx, r.ID)
	if r.Status != "archived" || r.Members[0].In() || strings.Join(panes.closed, ",") != "t9,t10" {
		t.Fatalf("after archive %+v closed %v", r, panes.closed)
	}

	// No window for the partner: the room is taken back, so it is not
	// left half started.
	panes.fail = true
	if _, err := s.StartPair(ctx, "codex", "Wren", "claude", "", "", "/w", "", "y", chat); err == nil {
		t.Fatal("started without a pane")
	}
	rs, _ := s.List(ctx)
	if len(rs) != 1 || rs[0].ID != r.ID {
		t.Fatalf("rooms %+v", rs)
	}
}

// A starter outside Herdr gets its room all the same, and a prompt per
// partner for the manager to paste, instead of panes.
func TestPairOutsideHerdrGivesPrompts(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	s.Waker = &fakeWaker{}
	panes := &fakePanes{runErr: errors.New("hc is not installed")}
	s.Panes = panes
	chat := func(room string) []string { return []string{"agent-hub", "room", room} }

	p, err := s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Otter", Partner: "codex", Terminal: "t1", Folder: "/w", Title: "Rooms", Task: "Add rooms", Chat: chat})
	if err != nil {
		t.Fatal(err)
	}
	r := p.Room
	if len(panes.splits) != 0 || len(r.Members) != 1 || r.Members[0].Name != "Otter" || r.Members[0].Terminal != "" {
		t.Fatalf("splits %v, room %+v", panes.splits, r)
	}
	if len(p.Paste) != 1 || p.Paste[0].Kind != "codex" {
		t.Fatalf("paste %+v", p.Paste)
	}
	prompt := p.Paste[0].Prompt
	if !strings.Contains(prompt, r.ID) || !strings.Contains(prompt, "Nothing wakes you") || strings.Contains(prompt, "pane beside") {
		t.Fatalf("prompt %q", prompt)
	}
	// A terminal the manager pastes into is theirs: agent-hub must never
	// take it for a pane it opened, and close it.
	if launchedFor([]string{"codex", prompt}, r.ID) {
		t.Fatal("a pasted prompt marks its terminal as agent-hub's")
	}

	// The pasted invitation seats its agent without a pane, once.
	token := strings.SplitN(strings.SplitN(prompt, `invite: "`, 2)[1], `"`, 2)[0]
	if term, err := s.Seat(ctx, r.ID, "codex", "", "", token); err != nil || term != "" {
		t.Fatalf("seated in %q: %v", term, err)
	}
	if _, err := s.Join(ctx, r.ID, "Lark", "codex", ""); err != nil {
		t.Fatal(err)
	}
	s.Used(ctx, r.ID, "Lark", token)
	if in, _ := s.Read(ctx, r.ID, "Lark"); len(in.Messages) < 2 || !strings.Contains(in.Messages[1].Body, "Add rooms") {
		t.Fatalf("Lark reads %+v", in)
	}

	// Herdr runs, but this Claude passed no terminal: it is elsewhere, and
	// is not seated in the Claude window Herdr has.
	panes.runErr = nil
	p, err = s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Wren", Partner: "codex", Folder: "/v", Task: "y"})
	if err != nil || len(p.Paste) != 1 || len(panes.splits) != 0 || p.Room.Members[0].Terminal != "" {
		t.Fatalf("no terminal: %+v, splits %v: %v", p, panes.splits, err)
	}
	if term, err := s.Seat(ctx, p.Room.ID, "claude", "", "", ""); err != nil || term != "" {
		t.Fatalf("room_join without a terminal sat in %q: %v", term, err)
	}

	// Archiving a room that never had a pane asks Herdr nothing, so it
	// works with Herdr closed.
	panes.runErr = errors.New("hc is not installed")
	if err := s.Archive(ctx, p.Room.ID); err != nil {
		t.Fatalf("archive without panes: %v", err)
	}
	panes.runErr = nil

	// No Codex window open in Herdr: a Codex starter is elsewhere too.
	panes.running = map[string][]string{"claude-code": {"t1"}}
	if p, err = s.PairWith(ctx, PairRequest{Starter: "codex", Name: "Moss", Partner: "claude", Folder: "/u", Task: "z"}); err != nil || len(p.Paste) != 1 || p.Paste[0].Kind != "claude" {
		t.Fatalf("codex outside Herdr: %+v: %v", p, err)
	}
	if len(panes.splits) != 0 {
		t.Fatalf("splits %v", panes.splits)
	}

	// One Codex in Herdr is never assumed to be the caller: it may be
	// outside. It proves its window, or says it is not in Herdr.
	panes.running = map[string][]string{"codex": {"t1"}, "claude-code": {"t1"}}
	var check *CheckNeeded
	if _, err = s.PairWith(ctx, PairRequest{Starter: "codex", Name: "Moss", Partner: "claude", Folder: "/u", Task: "z"}); !errors.As(err, &check) || !strings.Contains(err.Error(), "headless: true") {
		t.Fatalf("lone Codex window assumed: %v", err)
	}
	if _, err = s.PairWith(ctx, PairRequest{Starter: "codex", Name: "Moss", Partner: "claude", Folder: "/u", Task: "z", Check: check.Code}); err == nil || !strings.Contains(err.Error(), "headless: true") {
		t.Fatalf("check shown nowhere: %v", err)
	}
	if p, err = s.PairWith(ctx, PairRequest{Starter: "codex", Name: "Moss", Partner: "claude", Folder: "/u", Task: "z", Headless: true}); err != nil || len(p.Paste) != 1 {
		t.Fatalf("headless starter: %+v: %v", p, err)
	}
	// Nor a Claude whose terminal Herdr does not know.
	if _, err = s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Ash", Partner: "codex", Terminal: "t-elsewhere", Folder: "/s", Task: "q"}); !errors.As(err, &check) {
		t.Fatalf("unknown Claude terminal: %v", err)
	}
	if len(panes.splits) != 0 {
		t.Fatalf("splits %v", panes.splits)
	}
}

// Codex runs its commands from one shared process, so the terminal its
// shell reports may be another Codex window's.
func TestCodexIsFoundOnScreen(t *testing.T) {
	panes := &fakePanes{
		running: map[string][]string{"codex": {"t2w", "t36"}, "claude-code": {"t1", "t5"}},
		screens: map[string]string{},
	}
	_, err := Locate(panes, "codex", "t2w", "")
	var check *CheckNeeded
	if !errors.As(err, &check) || !strings.Contains(err.Error(), "echo pair-check-"+check.Code) {
		t.Fatalf("expected a check, got %v", err)
	}
	if _, err := Locate(panes, "codex", "t2w", check.Code); !errors.Is(err, ErrInvalid) {
		t.Fatalf("found without the code on screen: %v", err)
	}
	panes.screens["t36"] = "• Ran echo pair-check-" + check.Code
	if term, err := Locate(panes, "codex", "t2w", check.Code); err != nil || term != "t36" {
		t.Fatalf("found %q %v", term, err)
	}
	// The one Codex window may not be the caller's: it proves it too.
	panes.running["codex"] = []string{"t36"}
	if _, err := Locate(panes, "codex", "", ""); !errors.As(err, &check) {
		t.Fatalf("the one Codex was assumed: %v", err)
	}
	if term, _ := Locate(panes, "claude", "t5", ""); term != "t5" {
		t.Fatal("Claude's own terminal was not trusted")
	}
}

func TestLaunchedFor(t *testing.T) {
	invite := []string{"zsh", "-ic", "cd '/w' && codex '" + InviteMark + " You are invited to pair-program ... room room-first ...'"}
	firstModel := []string{"zsh", "-ic", "codex 'You are pair-programming with Claude ... agent-hub room room-first: ...'"}
	chat := []string{"/x/bin/agent-hub", "room", "--addr", "127.0.0.1:7788", "room-first"}
	mine := []string{"claude", "continue the work from room-first"}
	other := []string{"/x/bin/agent-hub", "room", "room-other"}
	for _, argv := range [][]string{invite, firstModel, chat} {
		if !launchedFor(argv, "room-first") {
			t.Fatalf("missed %q", argv)
		}
	}
	if launchedFor(mine, "room-first") || launchedFor(other, "room-first") || launchedFor(invite, "room-other") {
		t.Fatal("would close a pane the room did not open")
	}
}

// Rooms from the first model, one Claude and one Codex, keep their
// conversation under the names Claude and Codex.
func TestMigrateFromPairs(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE rooms (id TEXT PRIMARY KEY, title TEXT NOT NULL, task TEXT NOT NULL, folder TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'open', budget INTEGER NOT NULL, created_by TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE room_members (room TEXT NOT NULL, agent TEXT NOT NULL, terminal TEXT NOT NULL DEFAULT '', last_read INTEGER NOT NULL DEFAULT 0, nudged INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (room, agent))`,
		`CREATE TABLE room_messages (id INTEGER PRIMARY KEY, room TEXT NOT NULL, author TEXT NOT NULL, to_whom TEXT NOT NULL DEFAULT 'all', kind TEXT NOT NULL DEFAULT 'message', body TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE room_tasks (id INTEGER PRIMARY KEY, room TEXT NOT NULL, title TEXT NOT NULL, owner TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'todo', files TEXT NOT NULL DEFAULT '[]', note TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL)`,
		`INSERT INTO rooms VALUES ('pair-1', 'Old', 'Do it', '/w', 'open', 200, 'claude', '2026-12-15T00:00:00Z', '2026-12-15T01:00:00Z'),
		                         ('pair-2', 'Older', 'Done', '/w', 'closed', 200, 'codex', '2026-12-14T00:00:00Z', '2026-12-14T01:00:00Z')`,
		`INSERT INTO room_members VALUES ('pair-1', 'claude', 't2s', 3, 3), ('pair-1', 'codex', 't36', 2, 2), ('pair-1', 'manager', '', 0, 0), ('pair-2', 'codex', 't9', 1, 1)`,
		`INSERT INTO room_messages (room, author, to_whom, kind, body, created_at) VALUES ('pair-1', 'agent-hub', 'all', 'message', 'Task', 'x'),
		  ('pair-1', 'claude', 'codex', 'plan', 'A', 'x'), ('pair-1', 'codex', 'manager', 'question', 'B?', 'x')`,
		`INSERT INTO room_tasks (room, title, owner, updated_at) VALUES ('pair-1', 'API', 'codex', 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrating twice: %v", err)
	}
	s, ctx := New(db, nil), context.Background()
	r, err := s.Get(ctx, "pair-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Members) != 2 || r.Members[0].Name != "Claude" || r.Members[1].Name != "Codex" || r.Members[1].Terminal != "t36" || r.CreatedBy != "Claude" || r.Waiting != 1 {
		t.Fatalf("pair-1 %+v", r)
	}
	msgs, _ := s.Messages(ctx, "pair-1", 0, 0)
	if msgs[1].Author != "Claude" || msgs[1].To != "Codex" || msgs[2].To != "manager" {
		t.Fatalf("messages %+v", msgs)
	}
	if tasks, _ := s.Tasks(ctx, "pair-1"); tasks[0].Owner != "Codex" {
		t.Fatalf("tasks %+v", tasks)
	}
	if old, _ := s.Get(ctx, "pair-2"); old.Status != "archived" || old.Members[0].In() {
		t.Fatalf("pair-2 %+v", old)
	}
	if _, err := s.Post(ctx, "pair-1", "Codex", []string{"Claude"}, "", "still works"); err != nil {
		t.Fatal(err)
	}
}

type fakeRoles map[string]string

func (f fakeRoles) Role(_ context.Context, name string) (string, string, error) {
	for n, body := range f {
		if strings.EqualFold(n, name) {
			return n, body, nil
		}
	}
	return "", "", ErrNotFound
}

func (f fakeRoles) RoleNames(context.Context) []string {
	var out []string
	for n := range f {
		out = append(out, n)
	}
	return out
}

func TestRoles(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	w := &fakeWaker{}
	s.Waker = w
	s.Roles = fakeRoles{"planner": "Plan, do not build.", "builder": "Build what was planned."}
	id := room(t, s)
	for _, n := range []string{"Otter", "Lark", "Finch"} {
		s.Read(ctx, id, n)
	}

	// Taking a role yourself: the library's spelling, its instructions,
	// and nobody is woken for it.
	b, err := s.SetRole(ctx, id, "Otter", "PLANNER", "self")
	if err != nil || b.Name != "planner" || b.By != "self" || !strings.Contains(b.Instructions, "Plan, do not build.") {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := s.SetRole(ctx, id, "Otter", "architect", "self"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `"architect"`) || !strings.Contains(err.Error(), "builder") {
		t.Fatalf("unknown role: %v", err)
	}
	settle()
	if len(w.woke()) != 0 {
		t.Fatalf("a self-taken role woke %v", w.woke())
	}
	in, _ := s.Read(ctx, id, "Lark")
	if in.Others[0].Name != "Otter" || in.Others[0].Role != "planner" || in.Role != nil {
		t.Fatalf("Lark sees %+v, own role %+v", in.Others, in.Role)
	}
	r, _ := s.Get(ctx, id)
	if r.Members[0].Label() != "Otter (planner)" || r.Members[1].Label() != "Lark" {
		t.Fatalf("labels %q %q", r.Members[0].Label(), r.Members[1].Label())
	}

	// The manager gives Lark a role: Lark is woken, reads its instructions,
	// and cannot change or drop it.
	if _, err := s.SetRole(ctx, id, "Lark", "builder", "manager"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Lark woken for its role", func() bool { return len(w.woke()) == 1 })
	if w.woke()[0] != "t2" {
		t.Fatalf("woke %v", w.woke())
	}
	in, _ = s.Read(ctx, id, "Lark")
	if in.Role == nil || in.Role.Name != "builder" || in.Role.By != "manager" || !strings.Contains(in.Role.Instructions, "keep to it until they change it") {
		t.Fatalf("Lark's role %+v", in.Role)
	}
	if in, _ = s.Read(ctx, id, "Lark"); in.Role == nil || in.Role.Instructions != "" {
		t.Fatal("the instructions came again on a later read")
	}
	for _, role := range []string{"planner", "none", ""} {
		if _, err := s.SetRole(ctx, id, "Lark", role, "self"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Lark changed its assigned role to %q", role)
		}
	}
	if b, err := s.SetRole(ctx, id, "Lark", "builder", "self"); err != nil || b.By != "manager" {
		t.Fatalf("restating the same role: %+v %v", b, err)
	}

	// Leaving and coming back keeps the role and hands its instructions again.
	s.Leave(ctx, id, "Lark", "")
	s.Join(ctx, id, "Lark", "codex", "t2")
	if in, _ = s.Read(ctx, id, "Lark"); in.Role == nil || in.Role.Name != "builder" || in.Role.Instructions == "" {
		t.Fatalf("back with %+v", in.Role)
	}

	// The manager can change and take away a role; a member drops its own.
	if b, _ := s.SetRole(ctx, id, "Lark", "none", "manager"); b != nil {
		t.Fatal("role not taken away")
	}
	if _, err := s.SetRole(ctx, id, "Lark", "planner", "self"); err != nil {
		t.Fatalf("free to take a role again: %v", err)
	}
	if b, _ := s.SetRole(ctx, id, "Otter", "none", "self"); b != nil {
		t.Fatal("Otter kept its role")
	}
	msgs, _ := s.Messages(ctx, id, 0, 0)
	var notes []string
	for _, m := range msgs {
		if m.Kind == "role" {
			notes = append(notes, m.Body)
		}
	}
	want := []string{"Otter is now the planner.", "The manager made Lark the builder.", "The manager took Lark off the builder role: it works without a role now.",
		"Lark is now the planner.", "Otter dropped the planner role."}
	if strings.Join(notes, "|") != strings.Join(want, "|") {
		t.Fatalf("notices %q", notes)
	}
	if _, err := s.Post(ctx, id, "Otter", nil, "role", "I am the boss"); !errors.Is(err, ErrInvalid) {
		t.Fatal("a member posted a role notice")
	}
}

func TestTheManagerCanLockARoleTakenFreely(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	s.Roles = fakeRoles{"reviewer": "Review."}
	id := room(t, s)
	s.SetRole(ctx, id, "Finch", "reviewer", "self")
	if b, err := s.SetRole(ctx, id, "Finch", "reviewer", "manager"); err != nil || b.By != "manager" {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := s.SetRole(ctx, id, "Finch", "none", "self"); !errors.Is(err, ErrInvalid) {
		t.Fatal("Finch dropped a role the manager made stick")
	}
}

func TestTargetedAnswerLeavesOtherQuestionsWaiting(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	for _, name := range []string{"Lark", "Finch"} {
		if _, err := s.Post(ctx, id, name, nil, "question", "Go ahead?"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Post(ctx, id, "manager", []string{"Lark"}, "answer", "Yes"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Waiting != 1 {
		t.Fatalf("after answering Lark, waiting = %d, want 1 for Finch", r.Waiting)
	}
}

func TestArchiveReleasesUnfinishedClaims(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	claim := func(owner string) {
		t.Helper()
		title := "UI"
		if _, err := s.SaveTask(ctx, id, owner, TaskInput{Title: &title, Owner: &owner, Files: &[]string{"web"}}); err != nil {
			t.Fatal(err)
		}
	}
	claim("Lark")
	if err := s.Archive(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(ctx, id, "Otter", "claude", "t7"); err != nil {
		t.Fatal(err)
	}
	claim("Otter")
}

func TestMigrateResumesAfterAddingRole(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	// Simulate an interruption between adding role and adding role_by.
	if _, err := s.db.Exec("ALTER TABLE room_members DROP COLUMN role_by"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(s.db); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); err != nil {
		t.Fatalf("reading room after migration: %v", err)
	}
}

type rejoiningWaker struct {
	fakeWaker
	check func(string) bool
}

func (w *rejoiningWaker) Gone(terminal string) bool { return w.check(terminal) }

func TestWatcherIgnoresClosedPaneAfterRejoin(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	watch, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	rejoined := false
	s.Waker = &rejoiningWaker{check: func(terminal string) bool {
		if rejoined {
			// Watch has handled the result for the old pane.
			stop()
			return false
		}
		if terminal != "t2" {
			return false
		}
		if err := s.Leave(ctx, id, "Lark", "switching panes"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Join(ctx, id, "Lark", "codex", "t7"); err != nil {
			t.Fatal(err)
		}
		rejoined = true
		return true
	}}
	s.Watch(watch, time.Millisecond)
	if watch.Err() == context.DeadlineExceeded {
		t.Fatal("watcher did not complete the check for t2")
	}
	m, err := s.Member(ctx, id, "Lark", "codex")
	if err != nil || m.Terminal != "t7" {
		t.Fatalf("Lark should still be in t7: %+v, %v", m, err)
	}
}

type readingWaker struct {
	fakeWaker
	read func()
}

func (w *readingWaker) State(terminal string) string {
	if read := w.read; read != nil {
		w.read = nil
		read()
	}
	return w.fakeWaker.State(terminal)
}

func TestOlderReadCannotRollBackReceipt(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	// While the first read collects presence, a second read sees a newer message.
	w := &readingWaker{read: func() {
		msg, err := s.Post(ctx, id, "manager", []string{"Lark"}, "", "new")
		if err != nil {
			t.Fatal(err)
		}
		in, err := s.Read(ctx, id, "Lark")
		if err != nil {
			t.Fatal(err)
		}
		if n := len(in.Messages); n == 0 || in.Messages[n-1].ID != msg.ID {
			t.Fatal("second read missed the new message")
		}
	}}
	s.Waker = w
	if _, err := s.Read(ctx, id, "Lark"); err != nil {
		t.Fatal(err)
	}
	if w.read != nil {
		t.Fatal("second read never ran")
	}
	in, err := s.Read(ctx, id, "Lark")
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Messages) != 0 {
		t.Fatalf("third read repeated messages: %+v", in.Messages)
	}
}

func TestUnreadCountsAgentPostsAfterTheManagersMark(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s) // joins post "joined" messages, which never count
	unread := func() int {
		t.Helper()
		r, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return r.Unread
	}
	if n := unread(); n != 0 {
		t.Fatalf("joins counted as %d unread", n)
	}
	if _, err := s.Post(ctx, id, "Otter", nil, "plan", "I suggest A"); err != nil {
		t.Fatal(err)
	}
	last, err := s.Post(ctx, id, "Lark", nil, "message", "Agreed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post(ctx, id, "manager", nil, "message", "Go ahead"); err != nil {
		t.Fatal(err)
	}
	if n := unread(); n != 2 {
		t.Fatalf("unread %d, want the two agent posts", n)
	}
	s.bus = events.NewBus()
	ch, stop := s.bus.Subscribe()
	defer stop()
	if err := s.Seen(ctx, id, last.ID); err != nil {
		t.Fatal(err)
	}
	if e := <-ch; e.Type != "room.read" || e.Key != id || e.Source != "manager" {
		t.Fatalf("seen published %+v", e)
	}
	if err := s.Seen(ctx, id, 1); err != nil { // an older device's mark never moves it back
		t.Fatal(err)
	}
	select {
	case e := <-ch:
		t.Fatalf("a mark that did not move published %+v", e)
	default:
	}
	if r, _ := s.Get(ctx, id); r.Unread != 0 || r.ManagerRead != last.ID {
		t.Fatalf("after seen: unread %d, mark %d", r.Unread, r.ManagerRead)
	}
	if err := s.Seen(ctx, "room-none", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("seen on a missing room: %v", err)
	}
}

func TestManagerReadStartsAtTheLatestMessage(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	if _, err := s.Post(ctx, id, "Otter", nil, "plan", "Before the upgrade"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("ALTER TABLE rooms DROP COLUMN manager_read"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(s.db); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Get(ctx, id); err != nil || r.Unread != 0 || r.ManagerRead == 0 {
		t.Fatalf("an upgraded room shows old messages as new: %+v, %v", r, err)
	}
}
