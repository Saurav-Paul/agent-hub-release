package sessions

import (
	"bufio"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"
)

// Transcript is the part of a session read from its transcript file: what
// was said, compacted, and what it used.
type Transcript struct {
	Cwd          string
	Turns        []Turn
	Uses         []Use
	UserMessages int
	Lines        int // lines read, counting from the start of the file

	line      int    // the line being read
	lastSkill string // the skill last counted, and where, so one load counts once
	skillLine int
}

// Turn is one compact line of the conversation.
type Turn struct {
	Role string // user, assistant, tool, error
	Text string
}

// Use is a skill, agent, server or memory file a session used.
type Use struct {
	At   time.Time
	Kind string // skill, agent, server, memory-file
	Name string
}

var (
	skillFile = regexp.MustCompile(`skills/([A-Za-z0-9][\w.-]*)/SKILL\.md`)
	// Claude Code puts a skill's text into the conversation when it loads,
	// whether the model chose it or the person typed its slash command.
	skillLoad = regexp.MustCompile(`^Base directory for this skill: \S*/skills/([A-Za-z0-9][\w.:-]*)`)
	// A slash command the person typed.
	slashCommand = regexp.MustCompile(`<command-name>/([A-Za-z0-9][\w.:-]*)</command-name>`)
)

// readLines calls fn with each JSON line after the first from lines.
func readLines(path string, from int, fn func(map[string]any)) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		n++
		if n <= from {
			continue
		}
		var d map[string]any
		if json.Unmarshal(sc.Bytes(), &d) == nil {
			fn(d)
		}
	}
	return n, sc.Err()
}

// ReadClaude reads a Claude Code transcript (~/.claude/projects/*/<id>.jsonl).
func ReadClaude(path string, from int) (*Transcript, error) {
	t := &Transcript{}
	n, err := readLines(path, from, func(d map[string]any) {
		t.line++
		if b, _ := d["isSidechain"].(bool); b { // a subagent's own conversation
			return
		}
		if c, _ := d["cwd"].(string); c != "" {
			t.Cwd = c
		}
		at := when(d["timestamp"])
		msg, _ := d["message"].(map[string]any)
		if d["type"] == "user" {
			text := firstText(msg["content"])
			if m := skillLoad.FindStringSubmatch(text); m != nil {
				t.use(at, "skill", m[1])
				return
			}
			if m := slashCommand.FindStringSubmatch(text); m != nil {
				t.use(at, "skill", m[1]) // counts only if a skill has that name
			}
		}
		if b, _ := d["isMeta"].(bool); b {
			return
		}
		switch d["type"] {
		case "user":
			switch c := msg["content"].(type) {
			case string:
				t.user(c)
			case []any:
				for _, b := range blocks(c) {
					switch b["type"] {
					case "text":
						t.user(str(b["text"]))
					case "tool_result":
						if e, _ := b["is_error"].(bool); e {
							t.add("error", resultText(b["content"]), 300)
						}
					}
				}
			}
		case "assistant":
			c, _ := msg["content"].([]any)
			for _, b := range blocks(c) {
				switch b["type"] {
				case "text":
					t.add("assistant", str(b["text"]), 2000)
				case "tool_use":
					name := str(b["name"])
					in, _ := b["input"].(map[string]any)
					raw, _ := json.Marshal(in)
					t.add("tool", name+" "+string(raw), 240)
					t.claudeUse(at, name, in)
				}
			}
		}
	})
	t.Lines = n
	return t, err
}

func (t *Transcript) claudeUse(at time.Time, name string, in map[string]any) {
	switch {
	case name == "Skill":
		t.use(at, "skill", str(in["skill"]))
	case name == "Agent" || name == "Task":
		t.use(at, "agent", str(in["subagent_type"]))
	case strings.HasPrefix(name, "mcp__"):
		t.use(at, "server", strings.SplitN(strings.TrimPrefix(name, "mcp__"), "__", 2)[0])
	case name == "Read":
		// Claude reads its own memory files when one looks relevant.
		if p := str(in["file_path"]); strings.Contains(p, "/.claude/projects/") && strings.Contains(p, "/memory/") && strings.HasSuffix(p, ".md") {
			t.use(at, "memory-file", p)
		}
	}
}

// ReadCodex reads a Codex session (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl).
func ReadCodex(path string, from int) (*Transcript, error) {
	t := &Transcript{}
	n, err := readLines(path, from, func(d map[string]any) {
		p, _ := d["payload"].(map[string]any)
		at := when(d["timestamp"])
		switch d["type"] {
		case "session_meta", "turn_context":
			if c := str(p["cwd"]); c != "" {
				t.Cwd = c
			}
		case "event_msg":
			if p["type"] != "item_completed" {
				return
			}
			it, _ := p["item"].(map[string]any)
			switch it["type"] {
			case "UserMessage":
				t.user(contentText(it["content"]))
			case "AgentMessage":
				t.add("assistant", contentText(it["content"]), 2000)
			case "McpToolCall":
				server, tool := str(it["server"]), str(it["tool"])
				raw, _ := json.Marshal(it["arguments"])
				t.add("tool", server+"."+tool+" "+string(raw), 240)
				t.use(at, "server", server)
			case "CommandExecution":
				var parts []string
				if c, ok := it["command"].([]any); ok {
					for _, x := range c {
						parts = append(parts, str(x))
					}
				}
				cmd := strings.Join(parts, " ")
				t.add("tool", "shell "+cmd, 240)
				for _, m := range skillFile.FindAllStringSubmatch(cmd, -1) {
					t.use(at, "skill", m[1])
				}
			}
		}
	})
	t.Lines = n
	return t, err
}

// user records a message the person typed. Text in angle brackets is what
// the client adds (command output, reminders), not the person.
func (t *Transcript) user(s string) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "Caveat:") || strings.HasPrefix(s, "[Request interrupted") {
		return
	}
	t.UserMessages++
	t.add("user", s, 4000)
}

func (t *Transcript) add(role, s string, max int) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	t.Turns = append(t.Turns, Turn{Role: role, Text: s})
}

func (t *Transcript) use(at time.Time, kind, name string) {
	if name = strings.TrimSpace(name); name == "" || (kind == "server" && name == "agent-hub") {
		return // agent-hub's own tools are in its activity log already
	}
	if kind == "skill" {
		// Invoking a skill, typing its command and its text loading are one use.
		if name == t.lastSkill && t.line-t.skillLine <= 2 {
			return
		}
		t.lastSkill, t.skillLine = name, t.line
	}
	t.Uses = append(t.Uses, Use{At: at, Kind: kind, Name: name})
}

// Text is the conversation as plain lines for a model to read, at most max
// bytes: the start and, mostly, the end, where conclusions are.
func (t *Transcript) Text(max int) string {
	var b strings.Builder
	for _, x := range t.Turns {
		b.WriteString(strings.ToUpper(x.Role) + ": " + x.Text + "\n")
	}
	s := b.String()
	if len(s) <= max {
		return s
	}
	head := max / 5
	return s[:head] + "\n[… middle of the session left out …]\n" + s[len(s)-(max-head):]
}

// firstText is the text a message content starts with.
func firstText(c any) string {
	if s, ok := c.(string); ok {
		return s
	}
	if list, ok := c.([]any); ok {
		for _, b := range blocks(list) {
			if b["type"] == "text" {
				return str(b["text"])
			}
		}
	}
	return ""
}

func blocks(c []any) []map[string]any {
	var out []map[string]any
	for _, x := range c {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func contentText(c any) string {
	var parts []string
	if list, ok := c.([]any); ok {
		for _, b := range blocks(list) {
			parts = append(parts, str(b["text"]))
		}
	}
	return strings.Join(parts, "\n")
}

func resultText(c any) string {
	if s, ok := c.(string); ok {
		return s
	}
	return contentText(c)
}

func str(v any) string { s, _ := v.(string); return s }

func when(v any) time.Time {
	t, err := time.Parse(time.RFC3339Nano, str(v))
	if err != nil {
		return time.Now()
	}
	return t
}
