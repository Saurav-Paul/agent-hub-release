package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/events"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
)

// Pairing is what the room tools need: the rooms, and the command that
// shows a room's chat to the manager.
type Pairing struct {
	Notify func(context.Context, rooms.Notification) (rooms.Notification, error)
	Rooms  *rooms.Store
	Chat   func(room string) []string
	// Projects is the project boards; nil leaves their tools out.
	Projects *projects.Store
	// Headless is set on the copy the headless endpoint uses: there a
	// member may change only the board task its own room was started on.
	Headless bool
	// Room and Member say whose turn a headless call comes from, from the
	// address agent-hub gave the turn; empty when it is not known.
	Room, Member string
}

type pairStartIn struct {
	Name     string `json:"name" jsonschema:"the name you go by in the room: short and yours, e.g. Totoro or Ponyo"`
	Partner  string `json:"partner,omitempty" jsonschema:"the other kind of agent: codex if you are Claude Code, claude if you are Codex; with a template, its pane agents say"`
	Title    string `json:"title,omitempty" jsonschema:"a short name for the work, a few words, shown to the manager; default the template's title"`
	Task     string `json:"task,omitempty" jsonschema:"the manager's task, in full: what to build or decide, constraints, what done means; with a template, default the template's first task"`
	Template string `json:"template,omitempty" jsonschema:"a saved room template's title or id, when the manager names one: it sets how the room works, your role and your partners' roles, and any headless helpers"`
	Terminal string `json:"terminal,omitempty" jsonschema:"Claude Code only: your Herdr terminal id, from echo $HC_TERMINAL_ID. Codex leaves it out"`
	Check    string `json:"check,omitempty" jsonschema:"the code from a pair-check, once you have echoed it"`
	Headless bool   `json:"headless,omitempty" jsonschema:"true when you are not running in a Herdr window, or run without a terminal pane (claude -p, codex exec): no pane is looked for or woken; read the room yourself. Your partners then come in by prompts the manager pastes"`
	Folder   string `json:"folder,omitempty" jsonschema:"the folder to work in; default your working folder"`
}

type followUpIn struct {
	Room    string `json:"room"`
	As      string `json:"as"`
	At      string `json:"at" jsonschema:"future date and time in RFC3339 with UTC offset"`
	Task    string `json:"task" jsonschema:"the specific check to carry out, without secrets"`
	ReplyTo int64  `json:"reply_to,omitempty" jsonschema:"message whose thread to return to"`
}

type roomCreateIn struct {
	Name     string `json:"name" jsonschema:"the name you go by in the room: short and yours, e.g. Totoro or Ponyo"`
	Title    string `json:"title" jsonschema:"a short name for the room, a few words"`
	Purpose  string `json:"purpose" jsonschema:"what the room is for, in full, as the manager put it: whoever joins reads this first"`
	Terminal string `json:"terminal,omitempty" jsonschema:"Claude Code only: your Herdr terminal id, from echo $HC_TERMINAL_ID. Codex leaves it out"`
	Check    string `json:"check,omitempty" jsonschema:"the code from a pair-check, once you have echoed it"`
	Headless bool   `json:"headless,omitempty" jsonschema:"true when you are not running in a Herdr window, or run without a terminal pane (claude -p, codex exec): no pane is looked for or woken; read the room yourself"`
	Folder   string `json:"folder,omitempty" jsonschema:"the folder the room works in; default your working folder"`
}

type roomJoinIn struct {
	Room     string `json:"room"`
	Name     string `json:"name" jsonschema:"the name you go by in the room: short and yours, e.g. Totoro or Ponyo. If it is taken, pick another"`
	Invite   string `json:"invite,omitempty" jsonschema:"the invitation code, when agent-hub opened your pane for the room"`
	Terminal string `json:"terminal,omitempty" jsonschema:"Claude Code only: your Herdr terminal id, from echo $HC_TERMINAL_ID. Codex leaves it out"`
	Check    string `json:"check,omitempty" jsonschema:"the code from a pair-check, once you have echoed it"`
	Headless bool   `json:"headless,omitempty" jsonschema:"true when you are not running in a Herdr window, or run without a terminal pane (claude -p, codex exec): no pane is looked for or woken; read the room yourself"`
}

type roomAsIn struct {
	Room string `json:"room"`
	As   string `json:"as" jsonschema:"your name in the room, as you joined"`
}

type roomHistoryIn struct {
	roomAsIn
	Before int64 `json:"before,omitempty" jsonschema:"messages strictly before this message ID; omit for the latest page"`
	Limit  int   `json:"limit,omitempty" jsonschema:"page size, default 40, maximum 100"`
	Thread int64 `json:"thread,omitempty" jsonschema:"a message ID: its whole thread, the first message and every reply, instead of a page"`
}

type roomSearchIn struct {
	roomAsIn
	Query string `json:"query" jsonschema:"words to find in the messages, in any order"`
	Limit int    `json:"limit,omitempty" jsonschema:"default 20, maximum 100"`
}

type roomSearchOut struct {
	Hits []rooms.SearchHit `json:"hits"`
}

type roomLeaveIn struct {
	Room string `json:"room"`
	As   string `json:"as" jsonschema:"your name in the room, as you joined"`
	Note string `json:"note,omitempty" jsonschema:"a word on why, or what you leave unfinished"`
}

type checkResultIn struct {
	roomAsIn
	Verdict string `json:"verdict" jsonschema:"done, not yet, or problem"`
	Detail  string `json:"detail" jsonschema:"what the check found and any next step"`
}

type roomPostIn struct {
	Room string `json:"room"`
	As   string `json:"as" jsonschema:"your name in the room, as you joined"`
	Body string `json:"body" jsonschema:"the message, in Markdown"`
	To   names  `json:"to,omitempty" jsonschema:"who it is for: omit for the whole room; member names to address them (only they are woken, though everyone can read it); or manager"`
	Kind string `json:"kind,omitempty" jsonschema:"message (default), plan, question (a decision for the manager), answer (the manager's answer, when they gave it to you in your pane), review, done"`
	// ReplyTo puts the message in a thread.
	ReplyTo int64 `json:"reply_to,omitempty" jsonschema:"a message ID: reply in its thread. Without to, the reply goes to the people already in the thread, not the whole room"`
}

// names is a list of member names that also takes one name as a string:
// models often write to: "manager", and losing the post for that helps no one.
type names []string

func (n *names) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		if one != "" {
			*n = names{one}
		}
		return nil
	}
	var many []string
	err := json.Unmarshal(b, &many)
	*n = many
	return err
}

// postSchema is room_post's input schema, with to as a name or a list.
func postSchema() *jsonschema.Schema {
	sch, err := jsonschema.For[roomPostIn](nil)
	if err != nil {
		panic(err)
	}
	if to := sch.Properties["to"]; to != nil {
		to.Type, to.Types = "", []string{"null", "array", "string"}
		to.Items = &jsonschema.Schema{Type: "string"}
	}
	return sch
}

type roomStateIn struct {
	Room    string  `json:"room"`
	As      string  `json:"as" jsonschema:"your name in the room, as you joined"`
	Message int64   `json:"message,omitempty" jsonschema:"a message's id, to set where it stands; leave out to set your own status"`
	State   string  `json:"state,omitempty" jsonschema:"with message: needs approval (it waits for the manager, who is told), in progress, ready, blocked, done, or a few words of your own; empty clears it"`
	Title   *string `json:"title,omitempty" jsonschema:"without message: a specific room name, up to 80 characters. A manager title is final."`
	Status  *string `json:"status,omitempty" jsonschema:"without message: what you are doing now, in a line (reviewing the API, waiting on Lark); empty clears it"`
}

type roomMarkIn struct {
	Room    string `json:"room"`
	As      string `json:"as" jsonschema:"your name in the room, as you joined"`
	Message int64  `json:"message" jsonschema:"the message's id"`
	Mark    string `json:"mark" jsonschema:"a reaction: approve, agree, looking (you are on it too), disagree, unclear; or pick (you take it on, the others wait for you), done (the message you picked is handled)"`
	Note    string `json:"note,omitempty" jsonschema:"needed with disagree and unclear: why, sent to the message's author"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"take your reaction back, or with pick release the message"`
}

type roomTaskIn struct {
	Room   string    `json:"room"`
	As     string    `json:"as" jsonschema:"your name in the room, as you joined"`
	ID     int64     `json:"id,omitempty" jsonschema:"the task to change; omit to add one"`
	Title  *string   `json:"title,omitempty"`
	Owner  *string   `json:"owner,omitempty" jsonschema:"the member who owns it, by name"`
	Status *string   `json:"status,omitempty" jsonschema:"todo, doing, review or done"`
	Files  *[]string `json:"files,omitempty" jsonschema:"paths or globs the task changes, relative to the room folder; other members cannot claim them while the task is open"`
	Note   *string   `json:"note,omitempty"`
	After  *[]int64  `json:"after,omitempty" jsonschema:"ids of tasks on this board it waits on; when the last of them is done, agent-hub tells its owner it can start. An empty list clears it"`
}

type roomFolderIn struct {
	Room string `json:"room"`
	As   string `json:"as" jsonschema:"your name in the room, as you joined"`
	Path string `json:"path" jsonschema:"the folder's absolute path"`
}

type roomListOut struct {
	Rooms []roomSummary `json:"rooms"`
}

type roomSummary struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Status  string   `json:"status"`
	Folder  string   `json:"folder"`
	Members []string `json:"members_in_it"`
	Updated string   `json:"updated_at"`
}

type joinedOut struct {
	You   string       `json:"you"`
	Inbox *rooms.Inbox `json:"room"`
	Next  string       `json:"next"`
	// Paste is set when pair_start opened no panes: prompts for the
	// manager to paste into the partners.
	Paste []rooms.Paste `json:"paste,omitempty"`
}

// memberKind is which kind of room member an MCP client is.
func memberKind(req *mcp.CallToolRequest) string {
	n := strings.ToLower(clientName(req))
	switch {
	case strings.Contains(n, "codex"):
		return "codex"
	case strings.Contains(n, "claude"):
		return "claude"
	}
	return ""
}

// seated answers a check request: a step for the agent to take, sent as an
// error result so that its text reaches it.
func seated(err error) (*mcp.CallToolResult, bool) {
	var check *rooms.CheckNeeded
	if errors.As(err, &check) {
		// An error result: a typed tool's plain result gets an empty
		// structured result, which clients show in place of this text.
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: check.Error()}}}, true
	}
	return nil, false
}

const intro = "Introduce yourself to the room with room_post: your name, that you are %s, what you are good at, and what you will take on. " +
	"Then follow the room skill."

func addRoomTools(s *mcp.Server, p *Pairing, here *place) {
	if p == nil || p.Rooms == nil {
		return
	}
	rs := p.Rooms
	if p.Notify != nil {
		addNotifyTool(s, p)
	}
	notAgent := errorResult("rooms are for Claude Code and Codex")

	mcp.AddTool(s, &mcp.Tool{
		Name: "pair_start",
		Description: "Start pair programming with the other kind of agent (Claude Code with Codex, or Codex with Claude Code) when the user asks " +
			"you to pair or collaborate with it. Opens a room with you in it, starts the partner in a pane right of yours, invited to join, and " +
			"the room's live chat below it for the user, who is your manager. When the manager names a room template (e.g. \"pair with the review template\"), pass it as template: it sets how the room works, the roles and the partners. If you are already in an open room for this folder, the new task goes " +
			"there instead, to the partner you have (one room per session). Outside the Herdr desktop app it opens no panes: it creates the room and returns, in paste, a prompt per partner for the manager to paste into that agent. Follow the pair skill.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in pairStartIn) (*mcp.CallToolResult, *joinedOut, error) {
		me := memberKind(req)
		if me == "" {
			return notAgent, nil, nil
		}
		folder := in.Folder
		if folder == "" {
			folder = here.folder(ctx, sessionOf(req))
		}
		pr, err := rs.PairWith(events.WithSource(ctx, clientName(req)), rooms.PairRequest{Starter: me, Name: in.Name,
			Partner: strings.ToLower(strings.TrimSpace(in.Partner)), Terminal: in.Terminal, Check: in.Check, Folder: folder,
			Title: in.Title, Task: in.Task, Template: in.Template, Chat: p.Chat, Headless: in.Headless})
		if res, ok := seated(err); ok {
			return res, nil, nil
		}
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		r := pr.Room
		if pr.Reused {
			inbox, _ := rs.Read(ctx, r.ID, pr.Me)
			next := fmt.Sprintf("You were already in room %s for this folder, so the new task went there, as %s: one room per session. ", r.ID, pr.Me)
			if pr.Mate != "" {
				next += fmt.Sprintf("It was posted to %s, your partner there. Plan it together and carry on as before.", pr.Mate)
			} else {
				next += "Your partner had gone, so a new one is starting in the pane to your right and will join this room. Post your approach (kind plan) and wait for its introduction."
			}
			return nil, &joinedOut{You: pr.Me, Inbox: inbox, Next: next}, nil
		}
		inbox, _ := rs.Read(ctx, r.ID, in.Name)
		if len(pr.Paste) > 0 {
			return nil, &joinedOut{You: in.Name, Inbox: inbox, Paste: pr.Paste, Next: fmt.Sprintf(
				"You are not in a Herdr window, so agent-hub opened no panes. Room %s is ready, with you in it. Show the manager each prompt in paste "+
					"exactly as it is, in its own code block, saying which agent it is for (Claude Code or Codex) and that the agent should be started in %s. "+
					"They paste it into that agent, which joins the room. Nothing wakes you when a message arrives: post your approach (kind plan), "+
					"then check the room with room_read whenever you finish a step, and when the manager asks.", r.ID, r.Folder)}, nil
		}
		return nil, &joinedOut{You: in.Name, Inbox: inbox, Next: fmt.Sprintf(
			"Your partner is starting in the pane to your right and will join room %s under a name of its own. Post your approach "+
				"(kind plan) and wait for its introduction and plan before agreeing on one.", r.ID)}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_create",
		Description: "Create a room for agents to work in together, when the user asks for one, and join it. Give the user the room id: they open " +
			"other Claude Code or Codex sessions and ask them to join it. Follow the room skill.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomCreateIn) (*mcp.CallToolResult, *joinedOut, error) {
		me := memberKind(req)
		if me == "" {
			return notAgent, nil, nil
		}
		folder := in.Folder
		if folder == "" {
			folder = here.folder(ctx, sessionOf(req))
		}
		var terminal string
		var err error
		if !in.Headless {
			terminal, err = rooms.Where(rs.Panes, me, in.Terminal, in.Check)
		}
		if res, ok := seated(err); ok {
			return res, nil, nil
		}
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		r, err := rs.Create(ctx, in.Name, in.Title, in.Purpose, folder)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if _, err := rs.Join(ctx, r.ID, in.Name, me, terminal); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		inbox, _ := rs.Read(ctx, r.ID, in.Name)
		return nil, &joinedOut{You: in.Name, Inbox: inbox, Next: fmt.Sprintf(
			"Tell the manager the room id, %s: they can ask other sessions to join it, and follow it with `agent-hub room %s` or in the agent-hub app.", r.ID, r.ID)}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_join",
		Description: "Join a room when the user asks you to, under a name you pick. You get the purpose, board, members and latest 40 messages. " +
			"Use room_history for earlier messages. Rejoining reopens an archived room and resumes unread messages. " +
			"If remaining is positive, call room_read until caught up. Introduce yourself and follow the room skill.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomJoinIn) (*mcp.CallToolResult, *joinedOut, error) {
		me := memberKind(req)
		if me == "" {
			return notAgent, nil, nil
		}
		if in.Headless && strings.TrimSpace(in.Invite) != "" {
			return errorResult("an invitation is for the pane agent-hub opened for you: join without headless"), nil, nil
		}
		var terminal string
		if !in.Headless {
			t, err := rs.Seat(ctx, in.Room, me, in.Terminal, in.Check, in.Invite)
			if res, ok := seated(err); ok {
				return res, nil, nil
			}
			if err != nil {
				return errorResult(err.Error()), nil, nil
			}
			terminal = t
		}
		if _, err := rs.Join(ctx, in.Room, in.Name, me, terminal); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if strings.TrimSpace(in.Invite) != "" {
			rs.Used(ctx, in.Room, in.Name, in.Invite)
		}
		inbox, err := rs.ReadOnJoin(ctx, in.Room, in.Name)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		what := map[string]string{"claude": "Claude Code", "codex": "Codex"}[me]
		return nil, &joinedOut{You: in.Name, Inbox: inbox, Next: fmt.Sprintf(intro, what)}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "room_leave",
		Description: "Leave a room: say so in the note, and hand over anything unfinished first. The last member to leave archives the room.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomLeaveIn) (*mcp.CallToolResult, *struct{}, error) {
		if _, err := rs.Member(ctx, in.Room, in.As, memberKind(req)); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if err := rs.Leave(ctx, in.Room, in.As, in.Note); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, &struct{}{}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_read",
		Description: "Read what is new in a room since you last read it: messages to you, to the whole room and between others, the task board, " +
			"and the others in the room: what each is doing, and which of your messages it has not read yet. Call it when woken, and before you " +
			"finish a step. Returns up to 40 messages in order. If remaining is positive, call room_read again until caught up.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomAsIn) (*mcp.CallToolResult, *rooms.Inbox, error) {
		if _, err := rs.Member(ctx, in.Room, in.As, memberKind(req)); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		inbox, err := rs.Read(ctx, in.Room, in.As)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, inbox, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "room_history",
		Annotations: readOnly,
		Description: "Look back through a room you are in, including your own messages. Does not mark anything read. " +
			"Messages are oldest first. If earlier is positive, pass the first message ID as before to fetch the previous page. " +
			"Pass thread with a message ID to read its whole thread.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomHistoryIn) (*mcp.CallToolResult, *rooms.History, error) {
		kind := memberKind(req)
		if kind == "" {
			return notAgent, nil, nil
		}
		if _, err := rs.Member(ctx, in.Room, in.As, kind); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if in.Thread != 0 {
			ms, err := rs.Thread(ctx, in.Room, in.Thread)
			if err != nil {
				return errorResult(err.Error()), nil, nil
			}
			return nil, &rooms.History{Messages: ms}, nil
		}
		page, err := rs.History(ctx, in.Room, in.Before, in.Limit)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, page, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "room_search",
		Annotations: readOnly,
		Description: "Find messages in a room you are in, including your own posts, without marking them read. " +
			"Use room_history with before set to the matching id plus one for context.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomSearchIn) (*mcp.CallToolResult, *roomSearchOut, error) {
		kind := memberKind(req)
		if kind == "" {
			return notAgent, nil, nil
		}
		if _, err := rs.Member(ctx, in.Room, in.As, kind); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		hits, err := rs.Search(ctx, in.Room, in.Query, in.Limit)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		plain := strings.NewReplacer("\x02", "", "\x03", "")
		for i, h := range hits {
			hits[i].Snippet = plain.Replace(h.Snippet)
		}
		return nil, &roomSearchOut{Hits: hits}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "room_post",
		InputSchema: postSchema(),
		Description: "Post to a room: to the whole room, to members by name (only they are woken; everyone can read it and step in), or to the " +
			"manager. Kinds: plan for a proposed approach or split, question for a decision only the manager can make, answer to relay the " +
			"manager's answer, review for findings on someone's work, done when your part is finished and verified. " +
			"Read again before posting. Only the picker answers a broadcast. Keep answers in the manager’s thread with reply_to. Omit reply_to for a new subject. Send relays directly to members.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomPostIn) (*mcp.CallToolResult, *rooms.Message, error) {
		m, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		msg, err := rs.Reply(ctx, in.Room, m.Name, in.ReplyTo, []string(in.To), in.Kind, in.Body)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, msg, nil
	})

	mcp.AddTool(s, &mcp.Tool{Name: "room_follow_up_result", Description: "For the assigned scheduled checker only. Report a follow-up verdict to its room and Digest, then stop."}, func(ctx context.Context, req *mcp.CallToolRequest, in checkResultIn) (*mcp.CallToolResult, *rooms.Message, error) {
		if !p.Headless || p.Room != in.Room || !strings.EqualFold(p.Member, in.As) {
			return errorResult("only the assigned headless checker may report"), nil, nil
		}
		msg, err := rs.FollowUpResult(ctx, p.Room, p.Member, in.Verdict, in.Detail)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, msg, nil
	})

	mcp.AddTool(s, &mcp.Tool{Name: "room_follow_up", Description: "A check or task that only needs to happen once is always proposed as a one-off follow-up; never suggest a template or repeating schedule for it. Propose one check in this room at a future RFC3339 instant. Include all details for an independent read-only agent. The manager must approve it before it runs. The result appears in the thread and Digest."}, func(ctx context.Context, req *mcp.CallToolRequest, in followUpIn) (*mcp.CallToolResult, *rooms.FollowUp, error) {
		if p.Headless && (p.Room != in.Room || !strings.EqualFold(p.Member, in.As)) {
			return errorResult("schedule only for your own room member"), nil, nil
		}
		m, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		f, err := rs.ProposeFollowUp(ctx, in.Room, m.Name, in.At, in.Task, in.ReplyTo)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, f, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_mark",
		Description: "Mark a message instead of replying when a mark says it: it wakes no one and uses none of the room's messages. " +
			"React approve or agree rather than posting that you agree; disagree or unclear with a note, which goes to the author. " +
			"Pick a message you take on, so the others wait for you instead of answering it too; mark it done when it is handled. " +
			"If someone has picked a message, do not answer it as well unless you are asked: react, or wait for their reply.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomMarkIn) (*mcp.CallToolResult, *rooms.Message, error) {
		m, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		msg, err := rs.SetMark(ctx, in.Room, m.Name, rooms.MarkInput{Message: in.Message, Mark: in.Mark, Remove: in.Remove, Note: in.Note})
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, msg, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_state",
		Description: "Say where things stand without a message: it wakes no one and uses none of the room's messages. With message, set " +
			"where your message (or one you picked) stands: needs approval puts it on the manager's list and tells the manager, who approves " +
			"it or asks for changes; in progress, ready, blocked, done, or a few words of your own. Without message, set your status: what " +
			"you are doing now, shown beside your name. Update it as you go rather than posting progress. " +
			"The lead can name the room with title, alone or with status, unless the manager named it.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomStateIn) (*mcp.CallToolResult, any, error) {
		m, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if in.Message == 0 {
			if in.State != "" {
				return errorResult("state goes with message; to say what you are doing, set status"), nil, nil
			}
			if in.Title != nil {
				title, err := rs.SetTitleAndStatus(ctx, in.Room, m.Name, *in.Title, in.Status)
				if err != nil {
					return errorResult(err.Error()), nil, nil
				}
				out := map[string]string{"name": m.Name, "title": title}
				if in.Status != nil {
					out["status"] = strings.Join(strings.Fields(*in.Status), " ")
				}
				return nil, out, nil
			}
			status := ""
			if in.Status != nil {
				status = *in.Status
			}
			if err := rs.SetStatus(ctx, in.Room, m.Name, status); err != nil {
				return errorResult(err.Error()), nil, nil
			}
			return nil, map[string]string{"name": m.Name, "status": status}, nil
		}
		if in.Title != nil || in.Status != nil && *in.Status != "" {
			return errorResult("use title or status without message; a message takes state"), nil, nil
		}
		msg, err := rs.SetState(ctx, in.Room, m.Name, in.Message, in.State)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, msg, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_role",
		Description: "Take a role in a room, or drop yours (role: \"none\"). A role is an agent from agent-hub's library, such as planner, " +
			"builder, reviewer or tester: you get its instructions and work by them, and the room shows you as Name (role). By default " +
			"nobody has a role. A role the manager gave you sticks: you cannot change or drop it. Set manager_assigned only to record a " +
			"role the manager gave in your own pane, to you or, with member, to another member.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomRoleIn) (*mcp.CallToolResult, *roomRoleOut, error) {
		me, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		who, by := me.Name, "self"
		if in.ManagerAssigned {
			by = "manager"
		}
		if in.Member != "" && !strings.EqualFold(in.Member, me.Name) {
			if !in.ManagerAssigned {
				return errorResult("you can only take or drop a role yourself; the manager gives others theirs"), nil, nil
			}
			who = in.Member
		}
		brief, err := rs.SetRole(ctx, in.Room, who, in.Role, by)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		out := &roomRoleOut{Member: who, Role: "none"}
		if brief != nil {
			out.Role = brief.Name
			if who == me.Name {
				out.Instructions = brief.Instructions
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_task",
		Description: "Add or change a task on a room's board: its owner (a member), status (todo, doing, review, done) and the files it changes. " +
			"Claim files before you edit them; a claim another member holds is refused, so agree in the room first. " +
			"A task can wait on others (after): it shows as blocked until they are done, and then its owner is woken to start it.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomTaskIn) (*mcp.CallToolResult, *rooms.Task, error) {
		m, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		t, err := rs.SaveTask(ctx, in.Room, m.Name, rooms.TaskInput{ID: in.ID, Title: in.Title, Owner: in.Owner, Status: in.Status, Files: in.Files, Note: in.Note, After: in.After})
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, t, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "room_folder",
		Description: "Add a folder you work in to the room's Code tab, so the manager can review its changes and files there. " +
			"Use it when you work in a folder other than the room's own, such as another worktree or project. The room's own folder and its repository's worktrees are there already. " +
			"It must be inside the home folder; the manager can remove it.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in roomFolderIn) (*mcp.CallToolResult, *rooms.Folder, error) {
		m, err := rs.Member(ctx, in.Room, in.As, memberKind(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		f, err := rs.AddFolder(ctx, in.Room, in.Path, m.Name)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, f, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "room_list",
		Annotations: readOnly,
		Description: "List rooms: open ones with who is in them, then archived ones, newest first. Use it to find a room the user names by its topic.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *roomListOut, error) {
		all, err := rs.List(ctx)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		out := &roomListOut{Rooms: []roomSummary{}}
		for _, r := range all {
			x := roomSummary{ID: r.ID, Title: r.Title, Status: r.Status, Folder: r.Folder, Members: []string{}, Updated: r.UpdatedAt}
			for _, m := range r.Members {
				if m.In() {
					x.Members = append(x.Members, m.Label())
				}
			}
			out.Rooms = append(out.Rooms, x)
			if len(out.Rooms) == 30 {
				break
			}
		}
		return nil, out, nil
	})
}

type roomRoleIn struct {
	Room            string `json:"room"`
	As              string `json:"as" jsonschema:"your name in the room, as you joined"`
	Role            string `json:"role" jsonschema:"an agent from agent-hub's library, e.g. planner, builder, reviewer, tester; none to drop yours"`
	Member          string `json:"member,omitempty" jsonschema:"whose role it is, when the manager gave another member a role in your pane; default you"`
	ManagerAssigned bool   `json:"manager_assigned,omitempty" jsonschema:"true only when the manager gave this role, in your pane"`
}

type roomRoleOut struct {
	Member       string `json:"member"`
	Role         string `json:"role"`
	Instructions string `json:"instructions,omitempty" jsonschema:"the role's instructions: work by them while you hold it"`
}
