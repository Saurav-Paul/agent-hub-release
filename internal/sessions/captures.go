package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/events"
	"agent-hub/internal/kb"
	"agent-hub/internal/memory"
	"agent-hub/internal/projects"
)

// Capture is something a finished session proposes keeping: a memory or a note.
type Capture struct {
	ID        int64    `json:"id"`
	Kind      string   `json:"kind"`
	Agent     string   `json:"agent"`
	Session   string   `json:"session"`
	Folder    string   `json:"folder"`
	Type      string   `json:"type,omitempty"`
	Title     string   `json:"title"`
	Area      string   `json:"area,omitempty"`
	Tags      []string `json:"tags"`
	Body      string   `json:"body"`
	Scope     string   `json:"scope,omitempty"`
	UpdateOf  string   `json:"update_of,omitempty"`
	Why       string   `json:"why"`
	Status    string   `json:"status"`
	Result    string   `json:"result,omitempty"`
	CreatedAt string   `json:"created_at"`
}

// MaxProposals limits memories and notes together. Board suggestions have their own limit.
const MaxProposals = 3
const maxTaskProposals = 3

// maxTaskUpdates is how many board tasks one session's pass may move.
const maxTaskUpdates = 5

const proposalSchema = `{
  "type": "object",
  "properties": {
    "items": {
      "type": "array",
      "maxItems": %d,
      "items": %s
    }
  },
  "required": ["items"]
}`

const captureItem = `{
  "type": "object",
  "properties": {
    "kind": {"type": "string", "enum": ["memory", "note"]},
    "type": {"type": "string", "enum": ["feedback", "user", "project", "reference"]},
    "title": {"type": "string"},
    "body": {"type": "string"},
    "scope": {"type": "string", "enum": ["project", "everywhere"]},
    "update_of": {"type": "string"},
    "area": {"type": "string"},
    "tags": {"type": "array", "items": {"type": "string"}},
    "why": {"type": "string"},
    "sure": {"type": "boolean"}
  },
  "required": ["kind", "title", "body", "why", "sure"]
}`

const taskItem = `{
  "type": "object",
  "properties": {
    "kind": {"type": "string", "enum": ["task"]},
    "title": {"type": "string"},
    "body": {"type": "string"},
    "due": {"type": "string"},
    "priority": {"type": "string", "enum": ["", "low", "high"]},
    "sure": {"type": "boolean"}
  },
  "required": ["kind", "title", "body", "sure"]
}`

const updateItem = `{
  "type": "object",
  "properties": {
    "kind": {"type": "string", "enum": ["update"]},
    "id": {"type": "integer"},
    "status": {"type": "string", "enum": ["doing", "review"]},
    "note": {"type": "string"}
  },
  "required": ["kind", "id", "status", "note"]
}`

const capturePrompt = `You review a coding-agent session that just ended and decide what, if anything, is worth keeping for the user's future sessions with any of their agents (Claude Code and Codex share this).

Most sessions have nothing worth keeping. Then return {"items": []}. Propose only what you are confident about.

Propose at most %d memories and notes combined.
- memory: a short, lasting fact about the user or how they want agents to work, which every future session in that place should know from the start. Examples: a correction the user gave ("don't do X", "always Y"), a preference or decision they stated, a project fact that is not in the code. Set type: feedback (a correction or a confirmed way of working), user (about the person), project (ongoing work, decisions, constraints; give absolute dates), reference (where something lives). title is one specific line, judgeable without the body. body states the fact; for feedback and project add a "**Why:**" line and a "**How to apply:**" line.
- note: reference knowledge worth looking up later: a non-obvious fix, a gotcha, a technique, a tool discovery, with the details needed to reuse it. title is the note's title; body is Markdown; give an area from the list below when one fits, and tags as the tag rule below says.

Do not propose:
- what the code, its comments or git history already record, or how this session went (progress, status, what was done);
- one-off details, anything that only mattered inside this session;
- anything already covered by the existing memories or notes below. If the session shows an existing memory is wrong or outdated, propose a memory with update_of set to its name and the full corrected title and body;
- secrets, passwords, tokens, keys, or other people's personal details.

scope (memories): "project" when it only matters in this session's repository, "everywhere" when it is about the user or applies to all their work.
why: one sentence pointing at the moment in the session that shows it (quote the user briefly when they said it).
sure: true when it is clearly right, lasting and not already covered: it is saved at once, as the agent would have saved it. false when you doubt it is correct or worth keeping, or it would overwrite something: it waits for the user to keep or dismiss.
Write plainly, in English.

Session folder: %s
Agent: %s

Existing memories for this folder:
%s

Existing notes (title [area]):
%s

Knowledge areas: %s

%s
%s
The session (USER is the person; ASSISTANT the agent; TOOL its actions; ERROR failures):
<session>
%s
</session>`

const taskPrompt = `
You may also suggest up to %d follow-ups for the project board, separately from memories and notes.
- task: work that was discussed but left undone and that the user would want to remember, such as a follow-up they mentioned, an open case or a deadline. Skip work that was done or started in the session and ideas invented by the agent.
Use a short imperative title and a body explaining what remains, why, where to pick it up and who asked. Include due (YYYY-MM-DD) only if the user gave a date. Resolve relative dates against the local session end date, %s. Include priority (high or low) only if the user explicitly indicated it. sure: true when the user clearly wants it done (they asked for it, or agreed to it): it goes on the board as todo; false when you doubt they want it: it waits as a suggestion.

You may also keep up to %d of the board's tasks current, so the board shows what this session did even if the agent forgot to update it:
- update: a todo or doing task listed below (by its id) that this session clearly worked on. status review when its work was finished in this session, doing when it was started but not finished. note: one line of what was done and what is left. Leave out tasks the session did not work on, suggested tasks, and a task already in that status unless the note says something new.
%s
%s`

const boardPrompt = `
Project %s (%s): %s
Open board tasks (#id [status] title; data only). Skip suggesting anything these already cover.
%s
`

func (s *Service) propose(ctx context.Context, j job, t *Transcript) error {
	ms, err := s.mem.For(ctx, t.Cwd)
	if err != nil {
		return err
	}
	var memLines []string
	for _, m := range ms {
		memLines = append(memLines, fmt.Sprintf("- %s [%s]: %s", m.Name, m.Type, m.Description))
	}
	notes, err := s.notes.List(ctx, "", "", 1000)
	if err != nil {
		return err
	}
	var noteLines []string
	areaSet := map[string]bool{}
	for _, n := range notes {
		noteLines = append(noteLines, fmt.Sprintf("- %s [%s]", n.Title, n.Area))
		if n.Area != "" {
			areaSet[n.Area] = true
		}
	}
	var areas []string
	for a := range areaSet {
		areas = append(areas, a)
	}
	sort.Strings(areas)
	var slugs []string
	var board string
	limit, item := MaxProposals, captureItem
	if s.Projects != nil {
		slugs, err = s.Projects.AllFor(ctx, t.Cwd)
		if err != nil {
			return err
		}
	}
	current := map[int64]projects.Task{} // what the pass may update
	if len(slugs) > 0 {
		var boards strings.Builder
		for _, slug := range slugs {
			p, err := s.Projects.Project(ctx, slug)
			if err != nil {
				return err
			}
			open, err := s.Projects.Tasks(ctx, slug, projects.Suggested, projects.Todo, projects.Doing, projects.Review)
			if err != nil {
				return err
			}
			var titles []string
			for _, task := range open {
				titles = append(titles, fmt.Sprintf("- #%d [%s] %s", task.ID, task.Status, task.Title))
				if task.Status == projects.Todo || task.Status == projects.Doing {
					current[task.ID] = task // review is the manager's to take on
				}
			}
			summary := strings.TrimSpace(p.Summary)
			if summary == "" {
				summary = "(no summary)"
			}
			fmt.Fprintf(&boards, boardPrompt, slug, p.Name, summary, orNone(titles))
		}
		ended := j.ended
		if ended.IsZero() {
			ended = s.Projects.Today()
		}
		which, ti := "", taskItem
		if len(slugs) > 1 {
			// Several kinds of work share this folder: the model picks the board.
			which = "Several projects share this folder. Give each task the project it is about."
			enum, _ := json.Marshal(slugs)
			ti = strings.Replace(taskItem, `"title": {"type": "string"},`, `"project": {"type": "string", "enum": `+string(enum)+`},
    "title": {"type": "string"},`, 1)
			ti = strings.Replace(ti, `"required": ["kind", "title", "body"]`, `"required": ["kind", "project", "title", "body"]`, 1)
		}
		board = fmt.Sprintf(taskPrompt, maxTaskProposals, ended.Format(time.DateOnly), maxTaskUpdates, which, boards.String())
		limit += maxTaskProposals + maxTaskUpdates
		item = `{"anyOf":[` + captureItem + "," + ti + "," + updateItem + `]}`
	}
	prompt := fmt.Sprintf(capturePrompt, MaxProposals, t.Cwd, j.agent, orNone(memLines), orNone(noteLines), strings.Join(areas, ", "), s.tagGuide(ctx), board, t.Text(80_000))

	raw, err := s.run(ctx, prompt, fmt.Sprintf(proposalSchema, limit, item))
	if err != nil {
		return err
	}
	var out struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("unreadable proposals: %w", err)
	}
	known := map[string]bool{}
	for _, m := range ms {
		known[m.Name] = true
	}
	added, suggested, updated := 0, 0, 0
	for _, rawItem := range out.Items {
		var proposal struct {
			Capture
			Due      string `json:"due"`
			Priority string `json:"priority"`
			Project  string `json:"project"`
			ID       int64  `json:"id"`
			Status   string `json:"status"`
			Note     string `json:"note"`
			Sure     bool   `json:"sure"`
		}
		if err := json.Unmarshal(rawItem, &proposal); err != nil {
			continue // one malformed item must not discard the rest
		}
		c := proposal.Capture
		if c.Kind == "update" {
			task, ok := current[proposal.ID]
			note := strings.Join(strings.Fields(proposal.Note), " ")
			if !ok || updated == maxTaskUpdates || note == "" || (proposal.Status != projects.Doing && proposal.Status != projects.Review) ||
				(proposal.Status == task.Status && note == task.Note) {
				continue
			}
			in := projects.TaskInput{Status: &proposal.Status, Note: &note}
			// Only from where the pass saw it: a task changed since is left alone.
			in.UpdatedAt = &task.UpdatedAt
			_, err := s.Projects.UpdateTask(ctx, task.ID, in, "session")
			if errors.Is(err, projects.ErrInvalid) || errors.Is(err, projects.ErrConflict) {
				continue
			}
			if err != nil {
				return err
			}
			updated++
			delete(current, task.ID)
			continue
		}
		if c.Kind == "task" {
			c.Body = strings.TrimSpace(c.Body)
			slug := ""
			if len(slugs) == 1 {
				slug = slugs[0]
			} else if slices.Contains(slugs, proposal.Project) {
				slug = proposal.Project
			}
			if slug == "" || suggested == maxTaskProposals || c.Body == "" {
				continue
			}
			in := projects.TaskInput{Title: &c.Title, Details: &c.Body, Due: &proposal.Due, Priority: &proposal.Priority}
			if proposal.Sure {
				todo := projects.Todo
				in.Status = &todo
			}
			_, dup, err := s.Projects.AddTask(ctx, slug, in, "session", j.session)
			if errors.Is(err, projects.ErrInvalid) {
				continue
			}
			if err != nil {
				return err
			}
			if !dup {
				suggested++
			}
			continue
		}
		if added == MaxProposals || !s.clean(&c, known) {
			continue
		}
		c.Agent, c.Session, c.Folder = j.agent, j.session, t.Cwd
		if err := s.insert(ctx, &c); err != nil {
			return err
		}
		added++
		// What the reviewer is sure of is kept at once; it stays listed as
		// accepted, so it can be found and undone. Failing that, it waits.
		if proposal.Sure {
			s.keep(ctx, &c)
		}
		s.bus.Publish(events.Event{Type: "capture.created", Key: fmt.Sprint(c.ID), Title: c.Title, Source: Source(j.agent)})
	}
	return nil
}

var proposeMu sync.Mutex

// keep saves a suggestion agent-hub is sure of, as accepting it would.
// Should saving fail (a name taken, a note changed), it waits instead.
func (s *Service) keep(ctx context.Context, c *Capture) *Capture {
	if (c.Kind == "note" && s.notes == nil) || (c.Kind == "memory" && s.mem == nil) {
		return c
	}
	kept, err := s.Accept(ctx, c.ID, Edit{})
	if err != nil {
		log.Printf("sessions: keeping %s %q: %v; left as a suggestion", c.Kind, c.Title, err)
		return c
	}
	return kept
}

// maxOpenDrafts is how many open suggestions one room's agents may leave.
const maxOpenDrafts = 10

// Propose files a note or memory a headless room agent saved as a
// suggestion: the manager keeps or dismisses it. A note's UpdateOf is
// slug@version, the note and the version it changes; a memory's is the
// memory it overwrites. c.Session is the room.
func (s *Service) Propose(ctx context.Context, c Capture) (*Capture, error) {
	upd := c.UpdateOf
	known := map[string]bool{}
	if c.Kind == "memory" && upd != "" {
		if _, err := s.mem.Get(ctx, upd); err == nil {
			known[upd] = true
		}
	}
	if !s.clean(&c, known) {
		return nil, fmt.Errorf("%w: a suggestion needs a title and a body", memory.ErrInvalid)
	}
	if c.Kind == "note" {
		c.UpdateOf = upd
	}
	proposeMu.Lock() // the count and the insert are one step
	defer proposeMu.Unlock()
	var open int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM captures WHERE session = ? AND status = 'open'`, c.Session).Scan(&open); err != nil {
		return nil, err
	}
	if open >= maxOpenDrafts {
		return nil, fmt.Errorf("%w: this room already has %d suggestions waiting for the manager; mention it in the room instead", memory.ErrInvalid, open)
	}
	if err := s.insert(ctx, &c); err != nil {
		return nil, err
	}
	s.bus.Publish(events.Event{Type: "capture.created", Key: fmt.Sprint(c.ID), Title: c.Title, Source: Source(c.Agent)})
	return &c, nil
}

// clean checks a proposal from the model and fills defaults; false drops it.
func (s *Service) clean(c *Capture, known map[string]bool) bool {
	c.Title = strings.Join(strings.Fields(c.Title), " ")
	c.Body = strings.TrimSpace(c.Body)
	if c.Title == "" || c.Body == "" {
		return false
	}
	switch c.Kind {
	case "memory":
		if !contains(memory.Types, c.Type) {
			c.Type = "project"
		}
		if c.Scope != "everywhere" {
			c.Scope = "project"
		}
		if !known[c.UpdateOf] {
			c.UpdateOf = ""
		}
		c.Area, c.Tags = "", nil
	case "note":
		c.Type, c.Scope, c.UpdateOf = "", "", ""
		c.Tags = kb.AgentTags(c.Tags)
	default:
		return false
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	return true
}

func (s *Service) insert(ctx context.Context, c *Capture) error {
	tags, _ := json.Marshal(c.Tags)
	c.Status, c.CreatedAt = "open", time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO captures (kind, agent, session, folder, type, title, area, tags, body, scope, update_of, why, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Kind, c.Agent, c.Session, c.Folder, c.Type, c.Title, c.Area, string(tags), c.Body, c.Scope, c.UpdateOf, c.Why, c.CreatedAt)
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

const captureCols = `id, kind, agent, session, folder, type, title, area, tags, body, scope, update_of, why, status, result, created_at`

func scanCapture(row interface{ Scan(...any) error }) (Capture, error) {
	var c Capture
	var tags string
	err := row.Scan(&c.ID, &c.Kind, &c.Agent, &c.Session, &c.Folder, &c.Type, &c.Title, &c.Area, &tags, &c.Body, &c.Scope, &c.UpdateOf, &c.Why, &c.Status, &c.Result, &c.CreatedAt)
	json.Unmarshal([]byte(tags), &c.Tags)
	if c.Tags == nil {
		c.Tags = []string{}
	}
	return c, err
}

// Captures lists proposals with the given status, newest first.
func (s *Service) Captures(ctx context.Context, status string) ([]Capture, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+captureCols+` FROM captures WHERE status = ? ORDER BY id DESC LIMIT 200`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Capture{}
	for rows.Next() {
		c, err := scanCapture(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) capture(ctx context.Context, id int64) (*Capture, error) {
	c, err := scanCapture(s.db.QueryRowContext(ctx, `SELECT `+captureCols+` FROM captures WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}

// Edit is what the user changed in a proposal before keeping it.
type Edit struct {
	Title *string   `json:"title"`
	Body  *string   `json:"body"`
	Type  *string   `json:"type"`
	Scope *string   `json:"scope"`
	Area  *string   `json:"area"`
	Tags  *[]string `json:"tags"`
}

// Accept keeps a proposal: saves the memory or note it describes.
func (s *Service) Accept(ctx context.Context, id int64, e Edit) (*Capture, error) {
	decideMu.Lock()
	defer decideMu.Unlock()
	c, err := s.capture(ctx, id)
	if err != nil {
		return nil, err
	}
	if c.Status != "open" {
		return nil, fmt.Errorf("%w: already %s", memory.ErrInvalid, c.Status)
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&c.Title, e.Title)
	set(&c.Body, e.Body)
	set(&c.Type, e.Type)
	set(&c.Scope, e.Scope)
	set(&c.Area, e.Area)
	if e.Tags != nil {
		c.Tags = *e.Tags
	}
	if c.Kind == "memory" {
		if err := checkScope(c, e.Scope != nil); err != nil {
			return nil, err
		}
	}
	// The agent proposed it; the user approved it.
	ctx = events.WithSource(ctx, Source(c.Agent))
	switch c.Kind {
	case "memory":
		in := memory.Input{Name: c.UpdateOf, Description: c.Title, Type: c.Type, Body: c.Body}
		if c.UpdateOf != "" {
			// Updating one that was deleted since would bring it back, for every folder.
			if _, err := s.mem.Get(ctx, c.UpdateOf); errors.Is(err, memory.ErrNotFound) {
				return nil, fmt.Errorf("%w: the memory %s it updates has been deleted since; dismiss this", memory.ErrInvalid, c.UpdateOf)
			} else if err != nil {
				return nil, err
			}
		} else {
			name, err := s.freeMemoryName(ctx, memory.Slug(c.Title))
			if err != nil {
				return nil, err
			}
			in.Name = name
			folders := []string{}
			if c.Scope == "project" {
				if p := memory.ProjectOf(c.Folder); p != "" {
					folders = []string{p}
				}
			}
			in.Folders = &folders
		}
		m, err := s.mem.Save(ctx, in)
		if err != nil {
			return nil, err
		}
		c.Result = m.Name
	case "note":
		var area *string
		if c.Area != "" {
			area = &c.Area
		}
		// A draft of a change to a note applies to the version it was
		// written against; a note changed since refuses it.
		slug, version := "", 0
		if at := strings.LastIndex(c.UpdateOf, "@"); at > 0 {
			slug = c.UpdateOf[:at]
			version, _ = strconv.Atoi(c.UpdateOf[at+1:])
		}
		if slug == "" {
			if slug, err = s.freeNoteSlug(ctx, memory.Slug(c.Title)); err != nil {
				return nil, err
			}
		}
		n, err := s.notes.Save(ctx, slug, c.Title, c.Body, c.Tags, area, version)
		if errors.Is(err, kb.ErrConflict) {
			return nil, fmt.Errorf("%w: the note %s changed since this was drafted; dismiss it, or copy what you want into the note", memory.ErrInvalid, slug)
		}
		if err != nil {
			return nil, err
		}
		c.Result = n.Slug
	}
	if err := s.decide(ctx, c, "accepted"); err != nil {
		return nil, err
	}
	return c, nil
}

// Dismiss drops a proposal.
func (s *Service) Dismiss(ctx context.Context, id int64) error {
	decideMu.Lock()
	defer decideMu.Unlock()
	c, err := s.capture(ctx, id)
	if err != nil {
		return err
	}
	if c.Status != "open" {
		return fmt.Errorf("%w: already %s", memory.ErrInvalid, c.Status)
	}
	return s.decide(ctx, c, "dismissed")
}

// decideMu makes deciding a proposal one step: two callers accepting, or
// accepting and dismissing, the same one cannot both go through.
var decideMu sync.Mutex

// checkScope refuses a memory scope that would not do what it says, before
// anything is written.
// An update keeps the memory's own scope, so its scope is not looked at.
func checkScope(c *Capture, edited bool) error {
	if c.UpdateOf != "" {
		return nil
	}
	switch {
	case (edited || c.Scope != "") && c.Scope != "project" && c.Scope != "everywhere":
		return fmt.Errorf("%w: scope must be project or everywhere, not %q", memory.ErrInvalid, c.Scope)
	case c.Scope == "project" && memory.ProjectOf(c.Folder) == "":
		return fmt.Errorf("%w: scope project needs the session's project folder, and this one has none; use everywhere", memory.ErrInvalid)
	}
	return nil
}

func (s *Service) decide(ctx context.Context, c *Capture, status string) error {
	c.Status = status
	tags, _ := json.Marshal(c.Tags)
	_, err := s.db.ExecContext(ctx, `
		UPDATE captures SET status = ?, result = ?, title = ?, body = ?, type = ?, scope = ?, area = ?, tags = ?, decided_at = ? WHERE id = ?`,
		status, c.Result, c.Title, c.Body, c.Type, c.Scope, c.Area, string(tags), time.Now().UTC().Format(time.RFC3339), c.ID)
	if err == nil {
		s.bus.Publish(events.Event{Type: "capture.decided", Key: fmt.Sprint(c.ID), Title: c.Title, Source: events.SourceOf(ctx)})
	}
	return err
}

func (s *Service) freeMemoryName(ctx context.Context, name string) (string, error) {
	if name == "" {
		name = "memory"
	}
	for i := 1; ; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s-%d", name, i)
		}
		_, err := s.mem.Get(ctx, try)
		if errors.Is(err, memory.ErrNotFound) {
			return try, nil
		}
		if err != nil {
			return "", err
		}
	}
}

func (s *Service) freeNoteSlug(ctx context.Context, slug string) (string, error) {
	if slug == "" {
		slug = "note"
	}
	for i := 1; ; i++ {
		try := slug
		if i > 1 {
			try = fmt.Sprintf("%s-%d", slug, i)
		}
		_, err := s.notes.Get(ctx, try)
		if errors.Is(err, kb.ErrNotFound) {
			return try, nil
		}
		if err != nil {
			return "", err
		}
	}
}

func orNone(xs []string) string {
	if len(xs) == 0 {
		return "(none)"
	}
	return strings.Join(xs, "\n")
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// tagGuide is the tag rule and the tags in use, for a prompt that writes
// notes.
func (s *Service) tagGuide(ctx context.Context) string {
	tags, err := s.notes.TagVocabulary(ctx, 60)
	if err != nil || tags == "" {
		return kb.TagRule
	}
	return kb.TagRule + "\nTags in use: " + tags + "."
}
