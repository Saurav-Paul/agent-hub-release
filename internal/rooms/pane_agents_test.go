package rooms

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/storage"
)

func inviteOf(t *testing.T, argv []string) string {
	t.Helper()
	brief := argv[len(argv)-1]
	parts := strings.SplitN(brief, `invite: "`, 2)
	if len(parts) != 2 {
		t.Fatalf("no invite in %q", brief)
	}
	return strings.SplitN(parts[1], `"`, 2)[0]
}

func pairTemplate() RoomTemplate {
	return RoomTemplate{Title: "Review pair", Purpose: "The builder builds, the reviewer tries to break it.", Task: "Fix the flaky test", Agents: []PresetAgent{
		{Kind: "claude", Role: "builder", Pane: true, Access: "write", Model: "opus", CostCap: 9},
		{Kind: "codex", Role: "reviewer", Pane: true},
		{Kind: "claude", Role: "tester", Access: "read"},
	}}
}

// Pane agents keep only their kind and role, and come first.
func TestPairTemplatesSaveTheirPaneAgents(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review", "tester": "Test"}
	in := pairTemplate()
	in.Agents = []PresetAgent{in.Agents[2], in.Agents[0], in.Agents[1]}
	saved, err := s.SaveTemplate(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	a := saved.Agents
	if len(a) != 3 || !a[0].Pane || a[0].Kind != "claude" || a[0].Access != "" || a[0].Model != "" || a[0].CostCap != 0 ||
		!a[1].Pane || a[1].Role != "reviewer" || a[2].Pane || a[2].Access != "read" || !saved.HasPanes() {
		t.Fatalf("agents %+v", a)
	}
	bad := pairTemplate()
	bad.Agents[1].Role = "poet"
	if _, err := s.SaveTemplate(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown pane role: %v", err)
	}
	bad.Agents[1] = PresetAgent{Kind: "gpt", Pane: true}
	if _, err := s.SaveTemplate(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown pane kind: %v", err)
	}

	// Schedules never open panes with no one at the screen.
	_, err = s.SaveSchedule(ctx, Schedule{TemplateID: saved.ID, Folder: t.TempDir(), At: "08:00", Days: []int{1}, Enabled: true})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Herdr panes") {
		t.Fatalf("scheduled a pair template: %v", err)
	}
}

// pair_start with a template: the room's purpose, both roles, the
// partner from the template and its headless helper.
func TestPairStartTakesATemplate(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Waker = &fakeWaker{}
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review", "tester": "Test"}
	panes := &fakePanes{}
	s.Panes = panes
	if _, err := s.SaveTemplate(ctx, pairTemplate()); err != nil {
		t.Fatal(err)
	}
	chat := func(room string) []string { return []string{"agent-hub", "room", room} }
	dir := t.TempDir()

	if _, err := s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Otter", Terminal: "t1", Folder: dir, Task: "x", Template: "nope"}); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), `"Review pair"`) {
		t.Fatalf("unknown template: %v", err)
	}
	p, err := s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Otter", Terminal: "t1", Folder: dir, Template: "review PAIR", Chat: chat})
	if err != nil {
		t.Fatal(err)
	}
	r := p.Room
	if r.Title != "Review pair" || !strings.Contains(r.Task, "Fix the flaky test") || !strings.Contains(r.Task, "tries to break it") {
		t.Fatalf("room %q: %q", r.Title, r.Task)
	}
	roles := map[string]string{}
	for _, m := range r.Members {
		roles[m.Name] = m.Role + "/" + m.RoleBy
	}
	if roles["Otter"] != "builder/manager" || roles["Totoro"] != "tester/manager" || len(r.Members) != 2 {
		t.Fatalf("members %v", roles)
	}
	if len(panes.splits) != 2 || panes.splits[0][1] != "right" || !strings.Contains(panes.splits[0][4], "codex '") ||
		!strings.Contains(panes.splits[0][4], "as the reviewer") || panes.splits[1][2] != "agent-hub" {
		t.Fatalf("splits %v", panes.splits)
	}
	// The partner gets its role as it joins with the invitation.
	if _, err := s.Join(ctx, r.ID, "Lark", "codex", "t9"); err != nil {
		t.Fatal(err)
	}
	s.Used(ctx, r.ID, "Lark", inviteOf(t, panes.splits[0]))
	if m, _ := s.member(ctx, r.ID, "Lark"); m.Role != "reviewer" || m.RoleBy != "manager" {
		t.Fatalf("partner %+v", m)
	}
	var left int
	s.db.QueryRow(`SELECT count(*) FROM room_invites WHERE room = ?`, r.ID).Scan(&left)
	if left != 0 {
		t.Fatalf("invitation not spent: %d", left)
	}
}

// Starting a pair template from the Rooms page opens its pane agents in a
// new tab, side by side, with the chat below the first.
func TestATemplateWithPanesOpensATab(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Waker = &fakeWaker{}
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review", "tester": "Test"}
	tpl := pairTemplate()
	tpl.Agents = tpl.Agents[:2]
	if _, err := s.CreateWithTeam(ctx, tpl, t.TempDir()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no Herdr: %v", err)
	}
	panes := &fakePanes{}
	s.Panes = panes
	s.Chat = func(room string) []string { return []string{"agent-hub", "room", room} }
	r, err := s.CreateWithTeam(ctx, tpl, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sp := panes.splits
	if len(sp) != 3 || sp[0][0] != "tab" || sp[0][1] != tpl.Title || !strings.Contains(sp[0][4], "claude '") ||
		sp[1][1] != "right" || !strings.Contains(sp[1][4], "as the reviewer") || sp[2][1] != "down" || sp[2][0] != "p9" {
		t.Fatalf("splits %v", sp)
	}
	ms, _ := s.Messages(ctx, r.ID, 0, 0)
	if len(ms) == 0 || ms[len(ms)-1].Body != "Fix the flaky test" || ms[len(ms)-1].To != "all" || ms[len(ms)-1].Author != "manager" {
		t.Fatalf("task not posted to the room: %+v", ms)
	}

	// A mixed team: the task still goes once, to everyone.
	mixed := pairTemplate()
	r2, err := s.CreateWithTeam(ctx, mixed, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ms, _ = s.Messages(ctx, r2.ID, 0, 0)
	n := 0
	for _, m := range ms {
		if strings.Contains(m.Body, "Fix the flaky test") {
			n++
			if m.To != "all" {
				t.Fatalf("task only to %q", m.To)
			}
		}
	}
	if n != 1 {
		t.Fatalf("task posted %d times: %+v", n, ms)
	}

	// A tab that fails to open undoes the room.
	panes.fail = true
	if _, err := s.CreateWithTeam(ctx, tpl, t.TempDir()); err == nil {
		t.Fatal("opened without Herdr")
	}
	list, _ := s.List(ctx)
	for _, x := range list {
		if x.ID != r.ID && x.ID != r2.ID && x.Status == "open" {
			t.Fatalf("room left open: %+v", x)
		}
	}
}

func TestOldInvitesGainRoles(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"),
		`CREATE TABLE room_tasks (id INTEGER PRIMARY KEY, waits_on TEXT NOT NULL DEFAULT '[]');
		 CREATE TABLE room_invites (token TEXT PRIMARY KEY, room TEXT NOT NULL, kind TEXT NOT NULL, terminal TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`INSERT INTO room_invites VALUES ('x', 'r', 'codex', 't1')`)
	for range 2 {
		if err := addLaterColumns(db); err != nil {
			t.Fatal(err)
		}
	}
	var role string
	if err := db.QueryRow(`SELECT role FROM room_invites`).Scan(&role); err != nil || role != "" {
		t.Fatalf("%q %v", role, err)
	}
}

// A partner pane that fails to open takes the whole room back: the panes
// that did open close, and no headless helper is left running.
func TestAFailedPairStartLeavesNothingBehind(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Waker = &fakeWaker{}
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review", "tester": "Test"}
	tpl := pairTemplate()
	tpl.Agents = append(tpl.Agents, PresetAgent{Kind: "codex", Role: "tester", Pane: true})
	if _, err := s.SaveTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	panes := &fakePanes{failAt: 2}
	s.Panes = panes
	if _, err := s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Otter", Terminal: "t1", Folder: t.TempDir(), Template: "Review pair"}); err == nil {
		t.Fatal("started with a pane missing")
	}
	if len(panes.splits) != 1 || strings.Join(panes.closed, ",") != "t9" {
		t.Fatalf("splits %v closed %v", panes.splits, panes.closed)
	}
	var rooms, members, invites int
	s.db.QueryRow(`SELECT count(*) FROM rooms`).Scan(&rooms)
	s.db.QueryRow(`SELECT count(*) FROM room_members`).Scan(&members)
	s.db.QueryRow(`SELECT count(*) FROM room_invites`).Scan(&invites)
	if rooms+members+invites != 0 {
		t.Fatalf("left %d rooms, %d members, %d invites", rooms, members, invites)
	}

	// The same from the Rooms page.
	panes.splits, panes.closed, panes.failAt = nil, nil, 2
	if _, err := s.CreateWithTeam(ctx, tpl, t.TempDir()); err == nil {
		t.Fatal("started with a pane missing")
	}
	s.db.QueryRow(`SELECT count(*) FROM rooms`).Scan(&rooms)
	if rooms != 0 || strings.Join(panes.closed, ",") != "t9" {
		t.Fatalf("rooms %d closed %v", rooms, panes.closed)
	}
}

// With two pane agents of the starter's kind, the partner a reused room
// looks for is still the other kind, never the starter itself.
func TestATemplatePairKeepsItsPartner(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Waker = &fakeWaker{}
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review", "tester": "Test"}
	s.Panes = &fakePanes{}
	tpl := RoomTemplate{Title: "Trio", Purpose: "Work.", Agents: []PresetAgent{
		{Kind: "claude", Pane: true}, {Kind: "claude", Role: "tester", Pane: true}, {Kind: "codex", Role: "reviewer", Pane: true}}}
	if _, err := s.SaveTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p, err := s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Otter", Terminal: "t1", Folder: dir, Task: "One", Template: "Trio"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(ctx, p.Room.ID, "Lark", "codex", "t9"); err != nil {
		t.Fatal(err)
	}
	again, err := s.PairWith(ctx, PairRequest{Starter: "claude", Name: "Otter", Terminal: "t1", Folder: dir, Task: "Two", Template: "Trio"})
	if err != nil || !again.Reused || again.Mate != "Lark" {
		t.Fatalf("again %+v %v", again, err)
	}
}

// An id wins over a title, and a title two templates share is refused.
func TestFindTemplatePrefersIdsAndRefusesTwins(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	a, _ := s.SaveTemplate(ctx, RoomTemplate{Title: "Twin", Purpose: "A"})
	b, _ := s.SaveTemplate(ctx, RoomTemplate{Title: "Twin", Purpose: "B"})
	c, _ := s.SaveTemplate(ctx, RoomTemplate{Title: a.ID, Purpose: "C"})
	if got, err := s.FindTemplate(ctx, a.ID); err != nil || got.Purpose != "A" {
		t.Fatalf("by id %+v %v", got, err)
	}
	if _, err := s.FindTemplate(ctx, "twin"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), b.ID) {
		t.Fatalf("twins %v", err)
	}
	if got, err := s.FindTemplate(ctx, c.ID); err != nil || got.Purpose != "C" {
		t.Fatalf("c %+v %v", got, err)
	}
}

// No Herdr at all: the tab fails and so does listing panes, and the room
// is still taken back.
type noHerdr struct{ fakePanes }

func (noHerdr) Opened(string) ([]string, error) { return nil, errors.New("hc: not found") }

func TestAStartWithoutHerdrLeavesNoRoom(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	s.Roles = fakeRoles{"builder": "Build", "reviewer": "Review", "tester": "Test"}
	s.Panes = &noHerdr{fakePanes{fail: true}}
	if _, err := s.CreateWithTeam(ctx, pairTemplate(), t.TempDir()); err == nil {
		t.Fatal("started without Herdr")
	}
	var rooms int
	s.db.QueryRow(`SELECT count(*) FROM rooms`).Scan(&rooms)
	if rooms != 0 {
		t.Fatalf("left %d rooms", rooms)
	}
}

// An invited pane held at its folder-trust question is reported to the
// room once; a pane with no such question is not.
func TestATrustQuestionIsReported(t *testing.T) {
	old := trustPoll
	trustPoll = 10 * time.Millisecond
	t.Cleanup(func() { trustPoll = old })
	s, ctx := newStore(t), t.Context()
	s.Waker = &fakeWaker{}
	s.TrustWatch = 300 * time.Millisecond
	// The partner opens in t9; the clean room's partner in t10.
	s.Panes = &fakePanes{screens: map[string]string{"t9": " Quick safety check: Is this a project you created or one you\n trust?\n ❯ No, exit\n   Yes, I trust this folder"}}
	held, err := s.Pair(ctx, "claude", "Otter", "codex", "t1", "", t.TempDir(), "", "Held", nil)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := s.Pair(ctx, "claude", "Finch", "codex", "t1", "", t.TempDir(), "", "Clean", nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	count := func(room string) int {
		ms, _ := s.Messages(ctx, room, 0, 0)
		n := 0
		for _, m := range ms {
			if strings.Contains(m.Body, "folder-trust question") {
				n++
			}
		}
		return n
	}
	if n := count(held.Room.ID); n != 1 {
		t.Fatalf("held room told %d times", n)
	}
	if n := count(clean.Room.ID); n != 0 {
		t.Fatalf("clean room told %d times", n)
	}
}

func TestAsksTrust(t *testing.T) {
	for screen, want := range map[string]bool{
		" Quick safety check: Is this a project you created or one\n you trust? (Like your own code)": true,
		"   ❯ No, exit\n     Yes, I trust\n this folder":                                              true,
		"  Trust this folder?\n  › Trust and continue\n    Open restricted":                           true,
		"Pick one you trust and give your reasons.":                                                   false,
		"› Ask Codex to do anything":                                                                  false,
	} {
		if asksTrust(screen) != want {
			t.Errorf("asksTrust(%q) = %v", screen, !want)
		}
	}
}

// No note once the room has ended, even with its invitation unused.
func TestNoTrustNoteForAnEndedRoom(t *testing.T) {
	old := trustPoll
	trustPoll = 10 * time.Millisecond
	t.Cleanup(func() { trustPoll = old })
	s, ctx := newStore(t), t.Context()
	s.Waker = &fakeWaker{}
	s.Panes = &fakePanes{screens: map[string]string{"t9": "Yes, I trust this folder"}}
	p, err := s.Pair(ctx, "claude", "Otter", "codex", "t1", "", t.TempDir(), "", "Held", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE rooms SET status = 'archived' WHERE id = ?`, p.Room.ID); err != nil {
		t.Fatal(err)
	}
	go s.watchTrust(p.Room.ID, "codex", "t9", inviteOf(t, s.Panes.(*fakePanes).splits[0]), 200*time.Millisecond, 10*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	ms, _ := s.Messages(ctx, p.Room.ID, 0, 0)
	for _, m := range ms {
		if strings.Contains(m.Body, "folder-trust") {
			t.Fatalf("told an ended room: %+v", m)
		}
	}
}
