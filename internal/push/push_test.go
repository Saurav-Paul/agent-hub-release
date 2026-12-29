package push

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agent-hub/internal/storage"
	webpush "github.com/SherClockHolmes/webpush-go"
)

type fakeClient func(*http.Request) (*http.Response, error)

func (f fakeClient) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestDelivery(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "push.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	access := "first"
	key := func() (string, context.Context) { return access, ctx }
	s, err := New(db, key)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(db, key)
	if err != nil || s.PublicKey() == "" || restarted.PublicKey() != s.PublicKey() || s.private != restarted.private {
		t.Fatal("VAPID identity did not persist")
	}
	_, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	sub := Registration{Label: "Test phone", Subscription: webpush.Subscription{Keys: webpush.Keys{P256dh: public, Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16))}}}
	for _, endpoint := range []string{"http://web.push.apple.com/id", "https://127.0.0.1/x", "https://web.push.apple.com.evil.example/a", "https://fcm.googleapis.com:444/abc", "https://example.org@web.push.apple.com/x"} {
		sub.Endpoint = endpoint
		if _, err := s.Subscribe(ctx, sub); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %q", endpoint)
		}
	}
	add := func(path string) Device {
		t.Helper()
		sub.Endpoint = "https://web.push.apple.com/" + path
		d, err := s.Subscribe(ctx, sub)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	active := add("open")
	if add("open").ID != active.ID {
		t.Fatal("duplicate device")
	}
	add("gone")
	add("missing")
	locked := add("locked")
	sub.Keys.Auth = "bad"
	if _, err := s.Subscribe(ctx, sub); !errors.Is(err, ErrInvalid) {
		t.Error("accepted invalid auth")
	}
	m := Message{ID: 5, Message: 71, Title: "Private title", Body: "Private details", Room: "room-test"}
	data := payload(m)
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil || obj["message"] != float64(71) || obj["notification_id"] != float64(5) || obj["title"] != m.Title || obj["body"] != m.Body || obj["room"] != m.Room {
		t.Fatalf("payload: %s", data)
	}
	if large := payload(Message{ID: 8, Title: strings.Repeat("😀", 1200), Body: strings.Repeat("<", 2000)}); len(large) > 3900 || !json.Valid(large) {
		t.Fatal("invalid oversized payload")
	}
	var requests atomic.Int32
	// Intercept the request after webpush-go encrypted and signed it. No network.
	s.client = fakeClient(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		data, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || len(data) != 4096 || bytes.Contains(data, []byte("Private")) {
			t.Error("expected encrypted VAPID request")
		}
		code := map[string]int{"/gone": 410, "/missing": 404, "/locked": 201}[r.URL.Path]
		if code == 0 {
			t.Errorf("unexpected send to %s", r.URL.Path)
		}
		return &http.Response{StatusCode: code, Body: http.NoBody}, nil
	})
	s.pending[m.ID] = make(map[int64]bool)
	s.Banner(m.ID, active.ID)
	s.deliver(m)
	devices, err := s.Devices(ctx)
	if err != nil || requests.Load() != 3 || len(devices) != 2 || devices[0].ID != locked.ID || devices[0].LastOK == "" || devices[1].LastOK != "" {
		t.Fatalf("delivery or expiry: %+v %v", devices, err)
	}
	access = "rotated"
	s.deliver(Message{ID: 6})
	if list, err := s.Devices(ctx); err != nil || len(list) != 0 || requests.Load() != 3 {
		t.Error("revoked devices still active")
	}
}
