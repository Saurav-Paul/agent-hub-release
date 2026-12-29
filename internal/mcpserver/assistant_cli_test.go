package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/activity"
	"agent-hub/internal/gateway"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
)

// Opt in with AGENT_HUB_TEST_ASK_CLI=codex or claude. This starts one
// real CLI turn with a disposable database, synthetic content and no
// configured downstream servers. Normal test runs are entirely offline.
func TestAssistantCLI(t *testing.T) {
	kind := os.Getenv("AGENT_HUB_TEST_ASK_CLI")
	if kind != "codex" && kind != "claude" {
		t.Skip("requires explicit CLI selection")
	}
	f := newSuggestFixture(t)
	for _, schema := range []string{rooms.Schema, gateway.Schema, projects.Schema, settings.Schema} {
		if _, err := f.db.Exec(schema); err != nil {
			t.Fatal(err)
		}
	}
	if err := rooms.MigrateSearch(f.db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	rs := rooms.New(f.db, nil)
	runner := rooms.NewRunner(rs)
	dir := t.TempDir()
	ask := rs.EnableAssistant(dir, settings.New(f.db, nil, dir), nil)
	model := "sonnet"
	if kind == "codex" {
		model = os.Getenv("AGENT_HUB_TEST_ASK_MODEL")
	}
	if err := ask.SaveDefaults(ctx, rooms.AssistantDefaults{Kind: kind, Model: model}); err != nil {
		t.Fatal(err)
	}
	fixture, err := rs.Create(ctx, "manager", "Synthetic test", "Synthetic test", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rs.Post(ctx, fixture.ID, "manager", nil, "", "The code for the juniper test is AZURE47."); err != nil {
		t.Fatal(err)
	}
	log := activity.New(f.db, nil)
	p := &Pairing{Rooms: rs, Projects: projects.New(f.db, nil), Headless: true, Room: rooms.AssistantID, Member: rooms.AssistantName}
	gw := gateway.New(gateway.NewRegistry(f.db, nil))
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if r.URL.Query().Get("room") != rooms.AssistantID || r.URL.Query().Get("member") != rooms.AssistantName {
			return nil
		}
		return AssistantTools(New(r.Context(), f.notes, f.lib, gw, nil, log, nil, f.mem, p, f.sess, "", r.UserAgent()), rs)
	}, nil))
	defer srv.Close()
	runner.MCP = srv.URL + "/mcp/headless"
	if _, err := ask.Send(ctx, "Use the find_messages tool with query juniper to find the test code. Reply with the code only."); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); runner.Run(ctx, 100*time.Millisecond) }()
	defer func() { cancel(); <-stopped; runner.Wait(5 * time.Second) }()
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
		var n int
		if err := f.db.QueryRow("SELECT turns FROM room_members WHERE room=?", rooms.AssistantID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			break
		}
	}
	view, err := ask.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if last := view.Room.Members[0].LastError; last != "" {
		t.Fatalf("%s turn failed: %.300s", kind, last)
	}
	entries, err := log.List(ctx, activity.Filter{Kind: "call", Tool: "find_messages"})
	if err != nil {
		t.Fatal(err)
	}
	last := view.Messages[len(view.Messages)-1]
	if len(entries) == 0 || entries[0].Error != "" || last.Author != rooms.AssistantName || !strings.Contains(last.Body, "AZURE47") {
		t.Fatalf("%s: %d find_messages calls, last response %.300s", kind, len(entries), last.Body)
	}
	t.Logf("%s: %d find_messages calls logged and test code returned", kind, len(entries))
}
