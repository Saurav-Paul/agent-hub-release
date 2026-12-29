// Package events fans out change notifications to live subscribers, such as
// the web interface's event stream.
package events

import (
	"context"
	"sync"
	"time"
)

type Event struct {
	Type   string `json:"type"`             // note.saved, note.deleted, server.saved, server.removed
	Key    string `json:"key"`              // note slug or server name
	Title  string `json:"title,omitempty"`  // note title, for display
	Source string `json:"source,omitempty"` // who made the change: web, claude-code, codex, ...
	// NotificationID identifies a stored alert. ID is its optional desktop claim token.
	Message        int64  `json:"message,omitempty"`
	NotificationID int64  `json:"notification_id,omitempty"`
	ID             string `json:"id,omitempty"`
	Subtitle       string `json:"subtitle,omitempty"`
	Body           string `json:"body,omitempty"`
	// Level of a notify event: info or urgent. Quiet marks one held in the
	// bell during quiet hours, shown without a banner or sound.
	Level string    `json:"level,omitempty"`
	Quiet bool      `json:"quiet,omitempty"`
	At    time.Time `json:"at"`
}

type Bus struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func NewBus() *Bus { return &Bus{subs: map[chan Event]struct{}{}} }

// Publish never blocks: a subscriber too slow to keep up misses events and
// is expected to refetch.
func (b *Bus) Publish(e Event) {
	if b == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Subscribe returns a channel of events and a function that ends the
// subscription.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 32)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

type sourceKey struct{}

// WithSource records who is making changes (web, claude-code, codex, ...).
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey{}, source)
}

// SourceOf is the source WithSource recorded, or "".
func SourceOf(ctx context.Context) string {
	s, _ := ctx.Value(sourceKey{}).(string)
	return s
}
