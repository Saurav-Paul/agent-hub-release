package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"agent-hub/internal/rooms"
)

// roomCmd is the manager's view of a pair room, for a small terminal pane:
// the pair's messages as they come, what is not seen yet, and a line to
// write to them.
func roomCmd(args []string) error {
	fs := flag.NewFlagSet("room", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7788", "agent-hub address")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agent-hub room <room id>")
	}
	c := &roomClient{base: "http://" + *addr + "/api/rooms/" + fs.Arg(0)}
	return c.run()
}

type roomClient struct {
	base string
	mu   sync.Mutex
	last int64
	room rooms.Room
	// seen are the messages printed so far, to answer one by its number.
	seen map[int64]rooms.Message
}

const (
	reset  = "\x1b[0m"
	dim    = "\x1b[2m"
	bold   = "\x1b[1m"
	yellow = "\x1b[33m"
	cyan   = "\x1b[36m"
	red    = "\x1b[31m"
)

var colors = map[string]string{"claude": "\x1b[38;5;173m", "codex": "\x1b[38;5;75m", "manager": "\x1b[32m", "agent-hub": "\x1b[2m"}

func (c *roomClient) call(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	url := c.base + path
	if strings.HasPrefix(path, "/api/") { // elsewhere in agent-hub, not this room
		url = c.base[:strings.Index(c.base, "/api/rooms/")] + path
	}
	req, _ := http.NewRequest(method, url, rd)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(res.Body).Decode(&e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("%s", e.Error)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

func (c *roomClient) refresh() error {
	var got struct {
		Room rooms.Room `json:"room"`
	}
	if err := c.call("GET", "", nil, &got); err != nil {
		return err
	}
	c.room = got.Room
	return nil
}

func (c *roomClient) run() error {
	if err := c.refresh(); err != nil {
		return err
	}
	fmt.Printf("\x1b]0;%s\x07", c.room.ID) // terminal title
	fmt.Printf("%s%s%s  %s%s · you are the manager%s\n", bold, c.room.Title, reset, dim, c.room.ID, reset)
	fmt.Printf("%sType to write to the room · @Name text to one or more · /q · /a · /who · /role · /board · /more · /close · /help%s\n", dim, reset)
	c.who()
	fmt.Println()
	c.poll()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		for range time.Tick(time.Second) {
			c.poll()
		}
	}()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for {
		select {
		case <-stop:
			return nil
		case line, ok := <-lines:
			if !ok {
				return nil
			}
			c.handle(strings.TrimSpace(line))
		}
	}
}

func (c *roomClient) handle(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	switch {
	case line == "":
		return
	case line == "/help":
		fmt.Printf("%s  text              write to the whole room\n  @Kiki @Rei text    write to members by name\n  /q                questions waiting for your answer\n  /a 85 text        answer message #85 (a question): to its author, as your answer\n  /who              who is in the room\n  /role Kiki planner  give a member a role (it sticks); /role Kiki none takes it away; /role lists them\n  /board            the task board\n  /more             allow 100 more messages\n  /close            end the room (archive it, close the panes opened for it)%s\n", dim, reset)
	case line == "/q":
		c.questions()
	case line == "/a" || strings.HasPrefix(line, "/a "):
		err = c.answer(strings.TrimSpace(strings.TrimPrefix(line, "/a")))
	case line == "/who":
		c.who()
	case line == "/role" || strings.HasPrefix(line, "/role "):
		err = c.role(strings.Fields(line)[1:])
	case line == "/more":
		err = c.call("POST", "/budget", map[string]int{"add": 100}, nil)
	case line == "/close":
		err = c.call("POST", "/close", nil, nil)
	case line == "/board":
		c.board()
	default:
		// Leading @names address members; the rest is the message.
		to := []string{}
		for strings.HasPrefix(line, "@") {
			name, rest, _ := strings.Cut(line, " ")
			to = append(to, strings.TrimPrefix(name, "@"))
			line = strings.TrimSpace(rest)
		}
		err = c.call("POST", "/messages", map[string]any{"body": line, "to": to}, nil)
	}
	if err != nil {
		fmt.Printf("%s! %v%s\n", red, err, reset)
	}
	c.pollLocked()
}

func (c *roomClient) board() {
	var got struct {
		Tasks []rooms.Task `json:"tasks"`
	}
	if err := c.call("GET", "", nil, &got); err != nil {
		return
	}
	if len(got.Tasks) == 0 {
		fmt.Printf("%s  no tasks yet%s\n", dim, reset)
	}
	for _, t := range got.Tasks {
		owner := t.Owner
		if owner == "" {
			owner = "unowned"
		}
		fmt.Printf("  %s#%d %-6s%s %s%s%s %s\n", dim, t.ID, t.Status, reset, c.color(t.Owner), owner, reset, t.Title)
	}
}

// poll prints what is new. It holds the lock, as does handle: the room it
// keeps is read by commands and written by the poller.
func (c *roomClient) poll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pollLocked()
}

func (c *roomClient) pollLocked() {
	var ms []rooms.Message
	if err := c.call("GET", fmt.Sprintf("/messages?after=%d", c.last), nil, &ms); err != nil {
		return
	}
	for _, m := range ms {
		c.print(m)
		c.last = m.ID
		if c.seen == nil {
			c.seen = map[int64]rooms.Message{}
		}
		c.seen[m.ID] = m
	}
	before := c.room
	c.refresh()
	c.receipts(before)
	if len(ms) > 0 || c.room.Waiting != before.Waiting {
		if c.room.Waiting > 0 {
			c.status(fmt.Sprintf("%s%d question(s) waiting for your answer%s", yellow, c.room.Waiting, reset))
		}
	}
	if c.room.Status != before.Status {
		c.status("the room is " + c.room.Status)
	}
}

func (c *roomClient) print(m rooms.Message) {
	t, _ := time.Parse(time.RFC3339Nano, m.CreatedAt)
	if m.Author == "agent-hub" && (m.Kind == "joined" || m.Kind == "left" || m.Kind == "role") {
		c.status(m.Body)
		return
	}
	head := c.color(m.Author) + bold + c.label(m.Author) + reset
	if m.To != "all" {
		head += dim + " → " + strings.ReplaceAll(m.To, ",", ", ") + reset
	}
	if m.Kind != "message" {
		k := m.Kind
		if k == "question" {
			k = yellow + "question" + reset
		}
		head += " " + dim + "[" + reset + k + dim + "]" + reset
	}
	fmt.Printf("%s %s#%d %s%s\n", head, dim, m.ID, t.Local().Format("15:04"), reset)
	width, code := termWidth()-2, false
	for _, l := range strings.Split(c.withoutDiagrams(m.Body), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			code = !code
		}
		if code { // code keeps its lines as written
			fmt.Println("  " + l)
			continue
		}
		for _, w := range wrap(l, width) {
			fmt.Println("  " + w)
		}
	}
	fmt.Println()
}

// withoutDiagrams puts a link to the web page in place of each ```mermaid
// block: a terminal cannot draw them.
func (c *roomClient) withoutDiagrams(body string) string {
	var out []string
	in := false
	for _, l := range strings.Split(body, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case !in && strings.HasPrefix(t, "```mermaid"):
			in = true
			out = append(out, cyan+"[diagram: open "+strings.Replace(c.base, "/api/rooms/", "/rooms/", 1)+"]"+reset)
		case in && strings.HasPrefix(t, "```"):
			in = false
		case !in:
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func (c *roomClient) status(s string) { fmt.Printf("%s── %s%s\n", dim, s, reset) }

// receipts notes when a member reads, so the manager can tell one
// thinking about a message from one that has not looked yet.
func (c *roomClient) receipts(before rooms.Room) {
	was := map[string]int64{}
	for _, m := range before.Members {
		was[m.Name] = m.LastRead
	}
	for _, m := range c.room.Members {
		if m.In() && m.LastRead > was[m.Name] {
			c.status(fmt.Sprintf("%s%s%s read up to #%d", c.color(m.Name), m.Name, dim, m.LastRead))
		}
	}
}

// who lists the members in the room.
func (c *roomClient) who() {
	var in []string
	for _, m := range c.room.Members {
		if m.In() {
			pane := ""
			if m.Terminal != "" {
				pane = " in " + m.Terminal
			}
			role := ""
			if m.Role != "" {
				role = ", " + m.Role
				if m.RoleBy == "manager" {
					role += " by you"
				}
			}
			in = append(in, fmt.Sprintf("%s%s%s %s(%s%s%s)%s", c.color(m.Name), m.Name, reset, dim, kindLabel[m.Kind], role, pane, reset))
		}
	}
	if len(in) == 0 {
		c.status("nobody is in the room")
		return
	}
	c.status("in the room: " + strings.Join(in, dim+", "+reset))
}

// answer replies to a message by its number: to its author, marked as the
// manager's answer, so it counts as answering that member's question.
func (c *roomClient) answer(arg string) error {
	num, text, _ := strings.Cut(arg, " ")
	id, err := strconv.ParseInt(strings.TrimPrefix(num, "#"), 10, 64)
	text = strings.TrimSpace(text)
	if err != nil || text == "" {
		return fmt.Errorf("usage: /a <message number> <your answer>")
	}
	m, ok := c.seen[id] // handle holds the lock
	if !ok || m.Author == "manager" || m.Author == "agent-hub" {
		return fmt.Errorf("#%d is not a member's message in this room", id)
	}
	return c.call("POST", "/messages", map[string]any{"body": text, "to": []string{m.Author}, "kind": "answer"}, nil)
}

// questions lists the questions waiting for the manager, oldest first.
func (c *roomClient) questions() {
	if len(c.room.WaitingIDs) == 0 {
		c.status("no questions are waiting for you")
		return
	}
	for _, id := range c.room.WaitingIDs {
		m, ok := c.seen[id]
		if !ok {
			continue
		}
		body := strings.Join(strings.Fields(m.Body), " ")
		if r := []rune(body); len(r) > 140 {
			body = string(r[:140]) + "…"
		}
		fmt.Printf("  %s#%d%s %s%s%s: %s\n", dim, m.ID, reset, c.color(m.Author), c.label(m.Author), reset, body)
	}
	c.status("answer one with /a <number> <text>; it answers all of that member's open questions")
}

// termWidth is the chat pane's width in columns, 80 when it cannot tell.
func termWidth() int {
	if ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 20 {
		return int(ws.Col)
	}
	return 80
}

// wrap breaks a line into lines of at most width characters, at spaces
// where it can. Indentation is kept on the lines it continues.
func wrap(line string, width int) []string {
	if width < 20 || len([]rune(line)) <= width {
		return []string{line}
	}
	indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
	var out []string
	cur := ""
	for _, word := range strings.Fields(line) {
		switch {
		case cur == "":
			cur = indent + word
		case len([]rune(cur))+1+len([]rune(word)) <= width:
			cur += " " + word
		default:
			out = append(out, cur)
			cur = indent + word
		}
	}
	return append(out, cur)
}

// label is a member's name with its role: Lark (planner).
func (c *roomClient) label(name string) string {
	for _, m := range c.room.Members {
		if strings.EqualFold(m.Name, name) {
			return m.Label()
		}
	}
	return name
}

// role gives a member a role, or with no arguments lists the roles there are.
func (c *roomClient) role(args []string) error {
	if len(args) != 2 {
		var agents []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := c.call("GET", "/api/library/agents", nil, &agents); err != nil {
			return err
		}
		c.status("/role <member> <role>, or <member> none. The roles are the agents in the library:")
		for _, a := range agents {
			d, _, _ := strings.Cut(a.Description, ". ")
			if len(d) > 90 {
				d = d[:90] + "…"
			}
			fmt.Printf("  %s%-24s%s %s%s%s\n", bold, a.Name, reset, dim, d, reset)
		}
		return nil
	}
	return c.call("POST", "/role", map[string]string{"name": args[0], "role": args[1]}, nil)
}

var kindLabel = map[string]string{"claude": "Claude Code", "codex": "Codex"}

// color is a member's colour by its kind of agent.
func (c *roomClient) color(name string) string {
	if col, ok := colors[name]; ok {
		return col
	}
	for _, m := range c.room.Members {
		if strings.EqualFold(m.Name, name) {
			return colors[m.Kind]
		}
	}
	return ""
}
