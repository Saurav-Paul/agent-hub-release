// Package push delivers encrypted Web Push notifications to opted-in devices.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

const Schema = `
CREATE TABLE IF NOT EXISTS push_vapid (
 id INTEGER PRIMARY KEY CHECK(id=1),
 private TEXT NOT NULL, public TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS push_subscriptions (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 endpoint TEXT NOT NULL UNIQUE,
 p256dh TEXT NOT NULL,
 auth TEXT NOT NULL,
 label TEXT NOT NULL,
 created_at TEXT NOT NULL,
 last_ok TEXT NOT NULL DEFAULT '',
 access_tag BLOB NOT NULL
);`

// Device is the only subscription information exposed to other clients.
type Device struct {
	ID        int64  `json:"id"`
	Label     string `json:"label"`
	CreatedAt string `json:"created_at"`
	LastOK    string `json:"last_ok,omitempty"`
}

type Registration struct {
	webpush.Subscription
	Label string `json:"label"`
}

type Message struct {
	Message int64  `json:"message,omitempty"`
	ID      int64  `json:"notification_id"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Room    string `json:"room"`
}

type Service struct {
	db              *sql.DB
	current         func() (string, context.Context)
	public, private string
	client          webpush.HTTPClient
	mu              sync.Mutex
	pending         map[int64]map[int64]bool
}

func New(db *sql.DB, current func() (string, context.Context)) (*Service, error) {
	s := &Service{db: db, current: current, pending: make(map[int64]map[int64]bool), client: &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	load := func() error {
		return db.QueryRow("SELECT private,public FROM push_vapid WHERE id=1").Scan(&s.private, &s.public)
	}
	err := load()
	if errors.Is(err, sql.ErrNoRows) {
		priv, pub, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		if _, err = db.Exec("INSERT OR IGNORE INTO push_vapid VALUES(1,?,?)", priv, pub); err != nil {
			return nil, err
		}
		return s, load()
	}
	return s, err
}

func (s *Service) PublicKey() string { return s.public }

// Access key rotation revokes subscriptions, even after a restart. No
// bearer key goes into the database or the service worker.
func (s *Service) access() ([]byte, context.Context) {
	key, ctx := s.current()
	tag := sha256.Sum256([]byte(key))
	return tag[:], ctx
}

var ErrInvalid = errors.New("invalid push subscription")

// Only known push services may receive outbound requests. No credentials,
// alternative ports, arbitrary hosts or redirects.
func valid(sub webpush.Subscription) bool {
	u, err := url.Parse(sub.Endpoint)
	if err != nil || len(sub.Endpoint) > 4096 || u.Scheme != "https" || u.User != nil || len(u.Path) < 2 || u.Fragment != "" {
		return false
	}
	switch u.Host {
	case "web.push.apple.com", "fcm.googleapis.com", "updates.push.services.mozilla.com":
	default:
		return false
	}
	auth, err := base64.RawURLEncoding.DecodeString(sub.Keys.Auth)
	if err != nil || len(auth) != 16 {
		return false
	}
	pub, err := base64.RawURLEncoding.DecodeString(sub.Keys.P256dh)
	if err != nil {
		return false
	}
	_, err = ecdh.P256().NewPublicKey(pub)
	return err == nil
}

func (s *Service) Subscribe(ctx context.Context, in Registration) (Device, error) {
	var d Device
	in.Label = strings.Join(strings.Fields(in.Label), " ")
	if !valid(in.Subscription) || len(in.Label) > 120 || in.Label == "" {
		return d, ErrInvalid
	}
	tag, _ := s.access()
	err := s.db.QueryRowContext(ctx, `INSERT INTO push_subscriptions(endpoint,p256dh,auth,label,created_at,access_tag)
 VALUES(?,?,?,?,?,?) ON CONFLICT(endpoint) DO UPDATE SET p256dh=excluded.p256dh,auth=excluded.auth,label=excluded.label,access_tag=excluded.access_tag
 RETURNING id,label,created_at,last_ok`, in.Endpoint, in.Keys.P256dh, in.Keys.Auth, in.Label, time.Now().UTC().Format(time.RFC3339), tag).Scan(&d.ID, &d.Label, &d.CreatedAt, &d.LastOK)
	return d, err
}

func (s *Service) Devices(ctx context.Context) ([]Device, error) {
	tag, _ := s.access()
	rows, err := s.db.QueryContext(ctx, "SELECT id,label,created_at,last_ok FROM push_subscriptions WHERE access_tag=? ORDER BY id DESC", tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Label, &d.CreatedAt, &d.LastOK); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (s *Service) Remove(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE id=?", id)
	return err
}

// Queue starts before SSE publication. Give an open window a brief chance
// to acknowledge its banner. WebKit requires every delivered push to show
// a system notification, so deduplicate here, before sending to the provider.
func (s *Service) Queue(m Message) {
	s.mu.Lock()
	s.pending[m.ID] = make(map[int64]bool)
	s.mu.Unlock()
	time.AfterFunc(1500*time.Millisecond, func() { s.deliver(m) })
}

func (s *Service) Banner(id, device int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if shown := s.pending[id]; shown != nil {
		shown[device] = true
	}
}

func payload(m Message) []byte {
	// Leave space for the encryption header and padding, even for long room
	// names, emoji or JSON escapes. The full message remains in the inbox.
	data, _ := json.Marshal(m)
	for len(data) > 3900 {
		switch {
		case len(m.Body) > 0:
			m.Body = string([]rune(m.Body)[:len([]rune(m.Body))/2])
		case len(m.Title) > 0:
			m.Title = string([]rune(m.Title)[:len([]rune(m.Title))/2])
		default:
			m.Room = ""
		}
		data, _ = json.Marshal(m)
	}
	return data
}

func (s *Service) deliver(m Message) {
	s.mu.Lock()
	shown := s.pending[m.ID]
	delete(s.pending, m.ID)
	s.mu.Unlock()
	tag, life := s.access()
	ctx, cancel := context.WithTimeout(life, 10*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, "SELECT id,endpoint,p256dh,auth FROM push_subscriptions WHERE access_tag=?", tag)
	if err != nil {
		return
	}
	// Release SQLite's single connection before contacting any provider.
	subs := map[int64]webpush.Subscription{}
	for rows.Next() {
		var sub webpush.Subscription
		var id int64
		if err := rows.Scan(&id, &sub.Endpoint, &sub.Keys.P256dh, &sub.Keys.Auth); err != nil {
			rows.Close()
			return
		}
		if !shown[id] && valid(sub) {
			subs[id] = sub
		}
	}
	rows.Close()
	if rows.Err() != nil || len(subs) == 0 {
		return
	}
	data := payload(m)
	var wg sync.WaitGroup
	for id, sub := range subs {
		wg.Go(func() {
			// webpush-go pads the buffer in place. Each concurrent send needs its own backing array.
			res, err := webpush.SendNotificationWithContext(ctx, bytes.Clone(data), &sub, &webpush.Options{
				HTTPClient: s.client, Subscriber: "https://github.com/Saurav-Paul/agent-hub-release",
				VAPIDPublicKey: s.public, VAPIDPrivateKey: s.private, TTL: 3600, Urgency: webpush.UrgencyHigh,
			})
			if err != nil {
				// Network errors may include a private endpoint URL.
				log.Printf("push device %d: delivery failed", id)
				return
			}
			defer res.Body.Close()
			switch {
			case res.StatusCode == 404 || res.StatusCode == 410:
				_, err = s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE id=? AND auth=?", id, sub.Keys.Auth)
			case res.StatusCode >= 200 && res.StatusCode < 300:
				_, err = s.db.ExecContext(ctx, "UPDATE push_subscriptions SET last_ok=? WHERE id=? AND auth=?", time.Now().UTC().Format(time.RFC3339), id, sub.Keys.Auth)
			default:
				err = fmt.Errorf("provider returned HTTP %d", res.StatusCode)
			}
			if err != nil {
				log.Printf("push device %d: %v", id, err)
			}
		})
	}
	wg.Wait()
}
