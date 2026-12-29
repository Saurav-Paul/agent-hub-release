package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/events"
	"agent-hub/internal/gateway"
	"agent-hub/internal/kb"
	"agent-hub/internal/storage"
)

const addr = "127.0.0.1:7788"

func newServer(t *testing.T) (http.Handler, *events.Bus) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, kb.ImagesSchema, gateway.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := kb.Migrate(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bus := events.NewBus()
	mux := http.NewServeMux()
	(&API{Store: kb.New(db, bus), Gateway: gateway.New(gateway.NewRegistry(db, bus)), Bus: bus}).Register(mux)
	return fromHere(Guard(addr, mux)), bus
}

// fromHere makes test requests come from this machine, as the web app's do;
// httptest's default peer is a remote documentation address.
func fromHere(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RemoteAddr == "192.0.2.1:1234" {
			r.RemoteAddr = "127.0.0.1:50000"
		}
		h.ServeHTTP(w, r)
	})
}

func do(t *testing.T, h http.Handler, method, path, body string, hdr ...string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = addr
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw, _ := io.ReadAll(rec.Body)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return rec.Code, out
}

func TestNoteLifecycle(t *testing.T) {
	h, bus := newServer(t)
	events, cancel := bus.Subscribe()
	defer cancel()

	code, n := do(t, h, "POST", "/api/notes", `{"slug":"go-tips","title":"Go tips","body":"Use **gofmt**.","tags":["Go"," tips "]}`)
	if code != 201 || n["version"] != 1.0 || n["updated_by"] != "web" {
		t.Fatalf("create: %d %v", code, n)
	}
	if e := <-events; e.Type != "note.saved" || e.Key != "go-tips" || e.Source != "web" {
		t.Fatalf("event: %+v", e)
	}
	if tags := n["tags"].([]any); len(tags) != 2 || tags[0] != "go" || tags[1] != "tips" {
		t.Fatalf("tags not cleaned: %v", tags)
	}

	if code, _ := do(t, h, "POST", "/api/notes", `{"slug":"Bad Slug","title":"x"}`); code != 400 {
		t.Fatalf("bad slug: %d", code)
	}
	if code, _ := do(t, h, "PUT", "/api/notes/go-tips", `{"title":"Go tips","body":"v2","version":1}`); code != 200 {
		t.Fatalf("update: %d", code)
	}
	code, conflict := do(t, h, "PUT", "/api/notes/go-tips", `{"title":"Go tips","body":"stale","version":1}`)
	if code != 409 || conflict["current"].(map[string]any)["body"] != "v2" {
		t.Fatalf("conflict: %d %v", code, conflict)
	}
	if code, _ := do(t, h, "DELETE", "/api/notes/go-tips?version=1", ""); code != 409 {
		t.Fatalf("stale delete: %d", code)
	}
	if code, _ := do(t, h, "DELETE", "/api/notes/go-tips?version=2", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := do(t, h, "GET", "/api/notes/go-tips", ""); code != 404 {
		t.Fatalf("after delete: %d", code)
	}
}

func TestServerSecretsAreWriteOnly(t *testing.T) {
	h, _ := newServer(t)
	body := `{"transport":"http","url":"http://127.0.0.1:1/mcp","headers":{"Authorization":"Bearer s3cret"}}`
	if code, _ := do(t, h, "PUT", "/api/servers/demo", body); code != 200 {
		t.Fatalf("put: %d", code)
	}
	// Saving with a null value keeps the stored secret.
	body = `{"transport":"http","url":"http://127.0.0.1:1/mcp","description":"d","headers":{"Authorization":null}}`
	if code, _ := do(t, h, "PUT", "/api/servers/demo", body); code != 200 {
		t.Fatalf("put keep: %d", code)
	}

	req := httptest.NewRequest("GET", "/api/servers", nil)
	req.Host = addr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw := rec.Body.String()
	if strings.Contains(raw, "s3cret") {
		t.Fatalf("secret leaked: %s", raw)
	}
	if !strings.Contains(raw, `"header_keys":["Authorization"]`) {
		t.Fatalf("header key missing (secret dropped?): %s", raw)
	}
}

func TestGuard(t *testing.T) {
	h, _ := newServer(t)
	cases := []struct {
		name   string
		method string
		body   string
		hdr    []string
		host   string
		want   int
	}{
		// A page re-pointed at loopback names its own host: it counts as remote and has no key.
		{"rebinding host", "GET", "", nil, "evil.example:7788", http.StatusUnauthorized},
		{"form post", "POST", "", []string{"Content-Type", "text/plain"}, addr, http.StatusUnsupportedMediaType},
		{"cross-site delete", "DELETE", "", []string{"Sec-Fetch-Site", "cross-site"}, addr, http.StatusForbidden},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, "/api/notes/x?version=1", strings.NewReader(c.body))
		req.Host = c.host
		for i := 0; i+1 < len(c.hdr); i += 2 {
			req.Header.Set(c.hdr[i], c.hdr[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
		}
	}
}
