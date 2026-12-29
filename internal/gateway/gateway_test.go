package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/storage"
)

// When this env var is set, the test binary acts as a stdio MCP server, so
// the gateway can be tested against a real child process without a network.
const childEnv = "AGENT_HUB_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		echoServer(os.Getenv(childEnv)).Run(context.Background(), &mcp.StdioTransport{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type echoIn struct {
	Text string `json:"text"`
}

func echoServer(name string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: name}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "echo text back"},
		func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: name + ":" + in.Text}}}, nil, nil
		})
	return s
}

func newGateway(t *testing.T) *Gateway {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(NewRegistry(db, nil))
}

func callText(t *testing.T, gw *Gateway, server string) string {
	t.Helper()
	res, err := gw.Call(context.Background(), server, "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("call %s: %v", server, err)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

func TestStdioServer(t *testing.T) {
	gw := newGateway(t)
	ctx := context.Background()
	self, _ := os.Executable()
	must(t, gw.reg.Put(ctx, Server{Name: "child", Transport: "stdio", Command: self,
		Env: map[string]string{childEnv: "one"}, Enabled: true}))

	if gw.Connected("child") {
		t.Fatal("connected before first use")
	}
	tools, err := gw.Tools(ctx, "child")
	if err != nil || len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %v, %v", tools, err)
	}
	if got := callText(t, gw, "child"); got != "one:hi" {
		t.Fatalf("got %q", got)
	}

	// Changing the settings starts a new process with them.
	must(t, gw.reg.Put(ctx, Server{Name: "child", Transport: "stdio", Command: self,
		Env: map[string]string{childEnv: "two"}, Enabled: true}))
	if got := callText(t, gw, "child"); got != "two:hi" {
		t.Fatalf("after change got %q", got)
	}

	// An idle session is closed by the janitor.
	gw.IdleTimeout = 0
	time.Sleep(10 * time.Millisecond)
	gw.closeWhere(func(c *conn) bool { return c.inflight == 0 && c.lastUsed.Before(time.Now()) })
	if gw.Connected("child") {
		t.Fatal("idle session still open")
	}
	// ...and reopens on the next call.
	if got := callText(t, gw, "child"); got != "two:hi" {
		t.Fatalf("after idle got %q", got)
	}
	gw.closeWhere(func(*conn) bool { return true })
}

func TestHTTPServerWithHeaders(t *testing.T) {
	var gotAuth string
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return echoServer("web") }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()

	gw := newGateway(t)
	must(t, gw.reg.Put(context.Background(), Server{Name: "web", Transport: "http", URL: ts.URL,
		Headers: map[string]string{"Authorization": "Bearer secret"}, Enabled: true}))
	if got := callText(t, gw, "web"); got != "web:hi" {
		t.Fatalf("got %q", got)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("header not forwarded: %q", gotAuth)
	}
	gw.closeWhere(func(*conn) bool { return true })
}

func TestUnknownAndDisabled(t *testing.T) {
	gw := newGateway(t)
	ctx := context.Background()
	if _, err := gw.Call(ctx, "nope", "echo", nil); err == nil {
		t.Fatal("unknown server: want error")
	}
	must(t, gw.reg.Put(ctx, Server{Name: "off", Transport: "http", URL: "http://127.0.0.1:1", Enabled: false}))
	if _, err := gw.Call(ctx, "off", "echo", nil); err == nil {
		t.Fatal("disabled server: want error")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestVaultReferences(t *testing.T) {
	ctx := context.Background()
	g := newGateway(t)
	reg := g.Registry()
	err := reg.Put(ctx, Server{Name: "leaky", Transport: "stdio", Command: "x", Args: []string{"--password={{vault:P}}"}, Enabled: true})
	if err == nil || !strings.Contains(err.Error(), "ps") {
		t.Fatalf("ref in args accepted: %v", err)
	}
	g.Secrets = func(_ context.Context, s string) (string, error) {
		return strings.ReplaceAll(s, "{{vault:P}}", "secret"), nil
	}
	cfg := &Server{Name: "db", Transport: "stdio", Command: "x", Env: map[string]string{"PGPASSWORD": "{{vault:P}}", "MODE": "ro"}}
	run, refs, err := g.withSecrets(cfg)
	if err != nil || run.Env["PGPASSWORD"] != "secret" || run.Env["MODE"] != "ro" || cfg.Env["PGPASSWORD"] != "{{vault:P}}" {
		t.Fatalf("run %+v refs %v err %v; original %+v", run.Env, refs, err, cfg.Env)
	}
	if len(refs) != 1 || refs[0] != "P" {
		t.Fatalf("refs %v", refs)
	}
}

// A headless agent's call is decided on one revision of the server's
// settings: changing the headless setting makes a new one, and a call
// decided on the old revision is refused before it connects.
func TestAHeadlessChangeVoidsCallsDecidedBefore(t *testing.T) {
	ctx := t.Context()
	gw := newGateway(t)
	reg := gw.Registry()
	if err := reg.Put(ctx, Server{Name: "prod", Transport: "http", URL: "http://127.0.0.1:1/mcp", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	before, _ := reg.Get(ctx, "prod")
	if before.Headless != HeadlessAsk {
		t.Fatalf("default %q", before.Headless)
	}
	if err := reg.SetHeadless(ctx, "prod", HeadlessAllow); err != nil {
		t.Fatal(err)
	}
	after, _ := reg.Get(ctx, "prod")
	if after.Headless != HeadlessAllow || after.UpdatedAt == before.UpdatedAt {
		t.Fatalf("no new revision: %+v", after)
	}
	if _, err := gw.CallAt(ctx, "prod", before.UpdatedAt, "query", nil); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale revision: %v", err)
	}
	if err := reg.SetHeadless(ctx, "prod", "sometimes"); err == nil {
		t.Fatal("accepted an unknown setting")
	}
}

func TestANewServerStartsWithTheDefaultHeadlessSetting(t *testing.T) {
	ctx := t.Context()
	reg := newGateway(t).Registry()
	if err := reg.SetDefaultHeadless(ctx, HeadlessOff); err != nil {
		t.Fatal(err)
	}
	if err := reg.Put(ctx, Server{Name: "new", Transport: "http", URL: "http://127.0.0.1:1/mcp", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if s, _ := reg.Get(ctx, "new"); s.Headless != HeadlessOff {
		t.Fatalf("new server %q", s.Headless)
	}
	// Saving a server again keeps the setting it has.
	reg.SetHeadless(ctx, "new", HeadlessAllow)
	reg.SetDefaultHeadless(ctx, HeadlessAsk)
	if err := reg.Put(ctx, Server{Name: "new", Transport: "http", URL: "http://127.0.0.1:2/mcp", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if s, _ := reg.Get(ctx, "new"); s.Headless != HeadlessAllow {
		t.Fatalf("resaved server %q", s.Headless)
	}
}
