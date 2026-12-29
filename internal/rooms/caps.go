package rooms

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// errCapped ends a turn whose cost or tokens reached the member's cap.
var errCapped = errors.New("reached its cap")

// overCap says whether a member's use has reached a cap it has. A zero cap
// is no cap.
func overCap(cost float64, tokens int64, costCap float64, tokenCap int64) bool {
	return (costCap > 0 && cost >= costCap) || (tokenCap > 0 && tokens >= tokenCap)
}

// atCap reads a member's use and caps and says whether it is at a cap.
func (s *Store) atCap(room, name string) bool {
	var cost, costCap float64
	var tokens, tokenCap int64
	if s.db.QueryRow(`SELECT cost, cost_cap, tokens, token_cap FROM room_members WHERE room = ? AND name = ?`, room, name).
		Scan(&cost, &costCap, &tokens, &tokenCap) != nil {
		return false
	}
	return overCap(cost, tokens, costCap, tokenCap)
}

// usage is a member's use against its caps, as the room says it:
// "$1.02 of $1.00" or "52.1k of 50k tokens".
func usage(cost float64, tokens int64, costCap float64, tokenCap int64) string {
	var parts []string
	if costCap > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f of $%.2f", cost, costCap))
	}
	if tokenCap > 0 {
		parts = append(parts, fmt.Sprintf("%s of %s tokens", count(tokens), count(tokenCap)))
	}
	return strings.Join(parts, ", ")
}

func count(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// checkCap tells the room and the manager when a turn has left a member at
// its cap. It runs when a turn ends, so it says so once per capped turn.
func (s *Store) checkCap(room, name string) {
	var cost, costCap float64
	var tokens, tokenCap int64
	var left bool
	if s.db.QueryRow(`SELECT cost, cost_cap, tokens, token_cap, left_at IS NOT NULL FROM room_members WHERE room = ? AND name = ?`, room, name).
		Scan(&cost, &costCap, &tokens, &tokenCap, &left) != nil || left || !overCap(cost, tokens, costCap, tokenCap) {
		return
	}
	u := usage(cost, tokens, costCap, tokenCap)
	s.notice(context.Background(), room, "message",
		fmt.Sprintf("%s reached its cap (%s). It takes no more turns until the manager raises or clears the cap on the Rooms page.", name, u))
	s.alertManager(Urgent, room, name+" reached its cap", u)
}

// SetCap sets a headless member's caps: dollars, tokens, or 0 for none.
// Raising a cap lets a member that was held take turns again: its unread
// messages start the next one.
func (s *Store) SetCap(ctx context.Context, room, name string, costCap float64, tokenCap int64) error {
	if costCap < 0 || tokenCap < 0 {
		return fmt.Errorf("%w: a cap cannot be negative", ErrInvalid)
	}
	s.writes.Lock()
	m, err := s.headless(ctx, room, name)
	if err != nil {
		s.writes.Unlock()
		return err
	}
	var cost, oldCost float64
	var tokens, oldTokens int64
	if err := s.db.QueryRowContext(ctx, `SELECT cost, cost_cap, tokens, token_cap FROM room_members WHERE room = ? AND name = ?`, room, m.Name).
		Scan(&cost, &oldCost, &tokens, &oldTokens); err != nil {
		s.writes.Unlock()
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE room_members SET cost_cap = ?, token_cap = ? WHERE room = ? AND name = ?`,
		costCap, tokenCap, room, m.Name); err != nil {
		s.writes.Unlock()
		return err
	}
	s.writes.Unlock()
	was, now := overCap(cost, tokens, oldCost, oldTokens), overCap(cost, tokens, costCap, tokenCap)
	switch {
	case !m.In():
	case was && !now:
		s.notice(ctx, room, "message", fmt.Sprintf("The manager raised %s's cap, so it takes turns again.", m.Name))
	case now && !was:
		// Lowered below what it has used: it stops now. A running turn
		// says so when it ends; otherwise say it here.
		if !s.runner.Stop(room, m.Name) {
			s.checkCap(room, m.Name)
		}
	}
	s.publish("room.updated", room, "", "manager")
	return nil
}

// alertManager notifies the manager about a headless member, when
// NotifyManager is running.
func (s *Store) alertManager(level Level, room, subtitle, body string) {
	s.alertMessage(level, room, subtitle, body, 0)
}

func (s *Store) alertMessage(level Level, room, subtitle, body string, message int64) {
	if room == AssistantID {
		return
	}
	f, _ := s.alert.Load().(RoomNotifyFunc)
	if f == nil {
		return
	}
	title := room
	if r, err := s.Get(context.Background(), room); err == nil {
		title = r.Title
	}
	f(level, room, title, subtitle, clip(strings.Join(strings.Fields(body), " "), 180), message)
}

// NotifyRoomDraft keeps the conversation and model output off the lock screen.
func (s *Store) NotifyRoomDraft(room string, success bool) {
	if success {
		s.alertManager(Info, room, "Room note ready", "Review the draft in Suggestions.")
	} else {
		s.alertManager(Info, room, "Room note failed", "Open the room and choose Draft note to try again.")
	}
}
