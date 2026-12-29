package mcpserver

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/rooms"
)

func TestNotifyHeadless(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	if _, err := f.db.Exec(rooms.Schema); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(f.db, nil)
	r, err := rs.Create(ctx, "manager", "Sample", "Testing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(ctx, r.ID, "Ponyo", "codex", ""); err != nil {
		t.Fatal(err)
	}
	p := &Pairing{Rooms: rs, Notify: rs.SaveNotification, Headless: true, Member: "Ponyo", Room: r.ID}
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addRoomTools(server, p, nil)
	OnlyTools(server, rooms.HeadlessTools)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "codex"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "notify" && tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
			t.Fatal("notify must be a write")
		}
	}
	call := func(in notifyIn, wantError bool) {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: in})
		if err != nil || res.IsError != wantError {
			t.Fatalf("notify %+v: %+v %v", in, res, err)
		}
	}
	call(notifyIn{Title: "Ready"}, false)
	call(notifyIn{Title: strings.Repeat("ä", 80), Body: strings.Repeat("🙂", 300), Room: r.ID, As: "Ponyo"}, false)
	for _, bad := range []notifyIn{{Title: " "}, {Title: strings.Repeat("ä", 81)}, {Title: "Hi", Body: strings.Repeat("ä", 301)}, {Title: "Hi", As: "Ponyo"}, {Title: "Hi", Room: r.ID, As: "Other"}, {Title: "Hi", Room: "other"}} {
		call(bad, true)
	}
	out, err := rs.Notifications(ctx, 10)
	if err != nil || out.Unread != 2 || out.Notifications[0].Author != "Ponyo" || out.Notifications[0].Room != r.ID || out.Notifications[1].Author != "codex" {
		t.Fatalf("inbox %+v, %v", out, err)
	}
}
