package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testBridge(t *testing.T, server *httptest.Server) (context.Context, mcp.Transport) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	a, b := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- bridgeStdio(ctx, b, port) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Error("bridge stuck on shutdown")
		}
	})
	return ctx, a
}

func TestDesktopBridge(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "echo", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if r.Session.InitializeParams().ClientInfo.Name != "claude-desktop" {
			t.Error("missing activity identity")
		}
		if err := r.Session.Ping(ctx, nil); err != nil {
			return nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(r.Params.Arguments)}}}, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	ready := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "claude-desktop" || r.Header.Get("Authorization") != "" || r.URL.RequestURI() != "/mcp" {
			t.Error("unexpected credentials or request path")
		}
		if r.Method == "GET" {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	ctx, pipe := testBridge(t, s)
	client := mcp.NewClient(&mcp.Implementation{Name: "Claude for Desktop", Version: "2"}, nil)
	session, err := client.Connect(ctx, pipe, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("missing server event stream")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 {
		t.Fatalf("tools: %v %v", tools, err)
	}
	for range 2 {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "hello"}})
		if err != nil || res.IsError || len(res.Content) != 1 || res.Content[0].(*mcp.TextContent).Text != `{"text":"hello"}` {
			t.Fatalf("echo failed: %v %v", res, err)
		}
	}
	count := 0
	for ss := range server.Sessions() {
		count++
		if err := ss.Ping(ctx, nil); err != nil {
			t.Fatal("standalone server ping", err)
		}
	}
	if count != 1 {
		t.Fatalf("expected one session, got %d", count)
	}
}

func TestDesktopDiscover(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "identity", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		info := r.ClientInfo()
		if info == nil || info.Name != "claude-desktop" || info.Version != "2" {
			t.Errorf("unexpected client: %v", info)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	s := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(s.Close)
	ctx, pipe := testBridge(t, s)
	c := mcp.NewClient(&mcp.Implementation{Name: "Claude", Version: "2"}, nil)
	session, err := c.Connect(ctx, pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "identity"}); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopCoreUnavailable(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	ctx, pipe := testBridge(t, s)
	s.Close()
	c := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	if _, err := c.Connect(ctx, pipe, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"}); err == nil || !strings.Contains(err.Error(), "agent-hub isn't running on this Mac") {
		t.Fatalf("want actionable protocol error, got %v", err)
	}
}

func TestDesktopNoRedirect(t *testing.T) {
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer dest.Close()
	s := httptest.NewServer(http.RedirectHandler(dest.URL, 307))
	t.Cleanup(s.Close)
	ctx, pipe := testBridge(t, s)
	c := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	if _, err := c.Connect(ctx, pipe, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"}); err == nil {
		t.Fatal("accepted redirect")
	}
	if err := mcpCmd([]string{"stdio", "--url", "https://example.org"}); err == nil {
		t.Fatal("accepted alternative endpoint")
	}
}
