package phone

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Real loopback listeners exercise transport behavior that a ResponseRecorder
// cannot simulate. Nothing here contacts a daemon, app or real tailnet.
func serveFixture(t *testing.T, h http.HandlerFunc) int {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return portOf(t, srv)
}

func TestPreviewStreams(t *testing.T) {
	for _, mode := range []string{"stop", "expire"} {
		t.Run(mode, func(t *testing.T) { checkPreviewStreams(t, mode) })
	}
}

func checkPreviewStreams(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ui := serveFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "fixture" {
			http.Error(w, "missing token", 400)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"vite-hmr"}})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		typ, msg, err := conn.Read(ctx)
		if err == nil {
			err = conn.Write(ctx, typ, msg)
		}
		if err == nil {
			_, _, _ = conn.Read(ctx)
		}
	})
	ended := make(chan struct{})
	api := serveFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/events" {
			http.NotFound(w, r)
			return
		}
		defer close(ended)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: ready\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	})
	fake := newFake()
	p := newPreviews(fake, filepath.Join(t.TempDir(), "previews.json"), 7788)
	defer p.Close(context.Background())
	pv, err := p.Start(ctx, PreviewSpec{Name: "stream", UI: ui, API: api})
	if err != nil {
		t.Fatal(err)
	}
	base := fake.target(pv.Port)
	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/?token=fixture"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{Subprotocols: []string{"vite-hmr"}, HTTPHeader: http.Header{"Tailscale-User-Login": {testOwner}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != "vite-hmr" {
		t.Fatalf("lost websocket subprotocol: %q", conn.Subprotocol())
	}
	if err = conn.Write(ctx, websocket.MessageText, []byte("update")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := conn.Read(ctx); err != nil || string(msg) != "update" {
		t.Fatalf("HMR: %q, %v", msg, err)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := owner.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	// The upstream won't close until disconnected. A buffering proxy stalls here.
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || line != "data: ready\n" {
		t.Fatalf("SSE: %q, %v", line, err)
	}
	if mode == "stop" {
		if err := p.Stop(ctx, pv.ID); err != nil {
			t.Fatal(err)
		}
	} else {
		p.mu.Lock()
		p.live[pv.ID].timer.Reset(10 * time.Millisecond)
		p.mu.Unlock()
	}
	select {
	case <-ended:
	case <-ctx.Done():
		t.Fatal("stopping preview left the API stream open")
	}
	if _, _, err := conn.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("stopping preview left HMR open: %v", err)
	}
}
