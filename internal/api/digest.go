package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"agent-hub/internal/memory"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/sessions"
)

// The morning digest says what happened while the manager was away; the
// cleanup list suggests what to tidy. Both only read: every action on them
// goes through the routes that already change rooms, drafts and memories.

// DigestHours is how far back a digest looks when the client does not say.
const DigestHours = 12

// Cleanup thresholds.
const (
	draftAfter = 7 * 24 * time.Hour
)

type digestOut struct {
	Focus []projects.Task `json:"focus"`
	Weeks []projects.Week `json:"weeks"`
	*rooms.Digest
	Drafts      []sessions.Capture `json:"drafts"`       // proposed notes and memories waiting since
	DraftsOpen  int                `json:"drafts_open"`  // all waiting, whenever proposed
	MemoryCheck int                `json:"memory_check"` // memories the review flags
	// Board tasks open and due within two days (overdue included), and
	// tasks agents suggested since.
	TasksDue       []projects.Task `json:"tasks_due"`
	SuggestedTasks []projects.Task `json:"suggested_tasks"`
	// These lists are independent of the selected digest range.
	StaleTasks       []projects.Task `json:"stale_tasks"`
	StaleSuggestions []projects.Task `json:"stale_suggestions"`
}

type cleanupOut struct {
	Notes      []projects.NoteFinding `json:"notes"`
	IdleRooms  []rooms.RoomBrief      `json:"idle_rooms"` // eligible idle rooms
	OldRooms   []rooms.RoomBrief      `json:"old_rooms"`  // eligible archived rooms
	OldDrafts  []sessions.Capture     `json:"old_drafts"` // waiting over a week
	Memories   []memory.ReviewItem    `json:"memories"`   // conflicting, outdated or stale
	IdleDays   int                    `json:"idle_days"`
	ClosedDays int                    `json:"closed_days"`
	DraftDays  int                    `json:"draft_days"`
}

func (a *API) registerDigest(mux *http.ServeMux) {
	if a.Projects != nil {
		mux.HandleFunc("GET /api/projects/{slug}/week", func(w http.ResponseWriter, r *http.Request) {
			slug := r.PathValue("slug")
			if _, err := a.Projects.Project(r.Context(), slug); err != nil {
				projectRespond(w, http.StatusOK, nil, nil, err)
				return
			}
			weeks, err := a.Projects.Weeks(r.Context(), slug)
			if len(weeks) == 0 {
				respond(w, nil, err)
				return
			}
			respond(w, weeks[0], err)
		})
	}
	mux.HandleFunc("GET /api/digest", func(w http.ResponseWriter, r *http.Request) {
		since := time.Now().Add(-DigestHours * time.Hour)
		if v := r.URL.Query().Get("since"); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				fail(w, http.StatusBadRequest, "since is an RFC 3339 time")
				return
			}
			since = t
		}
		d, err := a.digest(r.Context(), since)
		respond(w, d, err)
	})
	mux.HandleFunc("GET /api/cleanup", func(w http.ResponseWriter, r *http.Request) {
		c, err := a.cleanup(r.Context())
		respond(w, c, err)
	})
}

func (a *API) digest(ctx context.Context, since time.Time) (*digestOut, error) {
	d, err := a.Rooms.Digest(ctx, since)
	if err != nil {
		return nil, err
	}
	out := &digestOut{
		Digest: d, Focus: []projects.Task{}, Weeks: []projects.Week{}, Drafts: []sessions.Capture{},
		TasksDue: []projects.Task{}, SuggestedTasks: []projects.Task{},
		StaleTasks: []projects.Task{}, StaleSuggestions: []projects.Task{},
	}
	if a.Projects != nil {
		if out.Focus, err = a.Projects.Focus(ctx); err != nil {
			return nil, err
		}
		if out.Weeks, err = a.Projects.Weeks(ctx, ""); err != nil {
			return nil, err
		}
		if out.TasksDue, err = a.Projects.Upcoming(ctx, a.Projects.Today().AddDate(0, 0, 2)); err != nil {
			return nil, err
		}
		if out.SuggestedTasks, err = a.Projects.SuggestedSince(ctx, since); err != nil {
			return nil, err
		}
		if out.StaleTasks, out.StaleSuggestions, err = a.Projects.Stale(ctx, 3, 7); err != nil {
			return nil, err
		}
	}
	if a.Sessions != nil {
		open, err := a.Sessions.Captures(ctx, "open")
		if err != nil {
			return nil, err
		}
		out.DraftsOpen = len(open)
		from := since.UTC().Format(time.RFC3339Nano)
		for _, c := range open {
			if strings.TrimSuffix(c.CreatedAt, "Z") >= strings.TrimSuffix(from, "Z") {
				out.Drafts = append(out.Drafts, c)
			}
		}
	}
	if items, err := a.memoryChecks(ctx); err == nil {
		out.MemoryCheck = len(items)
	}
	return out, nil
}

func (a *API) memoryChecks(ctx context.Context) ([]memory.ReviewItem, error) {
	if a.Memory == nil || a.Sessions == nil {
		return []memory.ReviewItem{}, nil
	}
	counts, _, err := a.Sessions.Counts(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]string{}
	for name, c := range counts["memory"] {
		used[name] = c.Last
	}
	items, err := a.Memory.Review(ctx, used)
	if items == nil {
		items = []memory.ReviewItem{}
	}
	return items, err
}

func (a *API) cleanup(ctx context.Context) (*cleanupOut, error) {
	now := time.Now()
	out := &cleanupOut{OldDrafts: []sessions.Capture{},
		IdleDays: int(rooms.CleanupAge.Hours() / 24), ClosedDays: int(rooms.CleanupAge.Hours() / 24), DraftDays: int(draftAfter.Hours() / 24),
		OldRooms: []rooms.RoomBrief{}, IdleRooms: []rooms.RoomBrief{}}
	candidates, err := a.Rooms.CleanupRooms(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range candidates {
		if r.Status == "open" {
			out.IdleRooms = append(out.IdleRooms, r.RoomBrief)
		} else {
			out.OldRooms = append(out.OldRooms, r.RoomBrief)
		}
	}
	if a.Sessions != nil {
		open, err := a.Sessions.Captures(ctx, "open")
		if err != nil {
			return nil, err
		}
		cut := now.Add(-draftAfter).UTC().Format(time.RFC3339Nano)
		for _, c := range open {
			if strings.TrimSuffix(c.CreatedAt, "Z") < strings.TrimSuffix(cut, "Z") {
				out.OldDrafts = append(out.OldDrafts, c)
			}
		}
	}
	if out.Notes, err = a.noteFindings(ctx); err != nil {
		return nil, err
	}
	if out.Memories, err = a.memoryChecks(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// Reminders sends the morning digest at DigestAt each day, if anything
// happened overnight, and the cleanup list on Mondays at CleanupAt, if
// there is anything to tidy. It also checks board deadlines each morning.
func (a *API) Reminders(ctx context.Context, notify rooms.NotifyFunc, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		a.remind(ctx, time.Now(), notify)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Reminder times, local.
const (
	DigestAt  = 8 // o'clock, every day
	CleanupAt = 9 // o'clock, Mondays
)

func (a *API) remind(ctx context.Context, now time.Time, notify rooms.NotifyFunc) {
	if a.Projects != nil {
		if now.Weekday() != time.Monday || now.Hour() >= DigestAt {
			monday := time.Date(now.Year(), now.Month(), now.Day(), DigestAt, 0, 0, 0, now.Location()).AddDate(0, 0, -(int(now.Weekday())+6)%7)
			if err := a.Projects.RefreshWeeks(ctx, monday, now); err != nil {
				log.Printf("weekly summary: %v", err)
			}
		}
		if err := a.checkNotes(ctx, now); err != nil {
			log.Printf("monthly note check: %v", err)
		}
	}
	day := now.Format("2006-01-02")
	morning := now.Hour() >= DigestAt && now.Hour() < DigestAt+4
	if morning && a.Rooms.Remind(ctx, "digest", day) {
		if d, err := a.digest(ctx, now.Add(-DigestHours*time.Hour)); err == nil {
			blocked, added := 0, 0
			if a.Projects != nil {
				blocked, added, err = a.Projects.MorningBlocks(ctx)
				if err != nil {
					log.Printf("morning blocks: %v", err)
					blocked, added = -1, 0
				}
			}
			if body := digestLine(d, day, blocked, added); body != "" {
				notify(rooms.Info, "", "agent-hub", "Your morning digest", body)
			}
		}
	}
	if morning && a.Projects != nil {
		a.remindDeadlines(ctx, now, notify)
	}
	if now.Weekday() == time.Monday && now.Hour() >= CleanupAt && now.Hour() < CleanupAt+4 && a.Rooms.Remind(ctx, "cleanup", day) {
		if c, err := a.cleanup(ctx); err == nil {
			if body := cleanupLine(c); body != "" {
				notify(rooms.Info, "", "agent-hub", "Things to tidy this week", body)
			}
		}
	}
}

// A task can be due today, then overdue once, even across a restart.
// Use its deadline as the slot so a later deadline gets fresh reminders.
func (a *API) remindDeadlines(ctx context.Context, now time.Time, notify rooms.NotifyFunc) {
	tasks, err := a.Projects.Upcoming(ctx, now)
	if err != nil {
		return // retry at the next tick
	}
	day := now.Format(time.DateOnly)
	for _, task := range tasks {
		kind, subtitle := "due", "Due today"
		if task.Due < day {
			kind, subtitle = "overdue", "Overdue"
		}
		if a.Rooms.Remind(ctx, fmt.Sprintf("project-task-%s-%d", kind, task.ID), task.Due) {
			notify(rooms.Info, "", "agent-hub", subtitle, fmt.Sprintf("%s #%d %s", task.Project, task.ID, task.Title))
		}
	}
}

func plural(n int, one string) string { return count(n, one, one+"s") }

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Keep the focus list and deadline counts together within the same
// 180-character budget as room notifications. Use the local reminder day.
func digestLine(d *digestOut, day string, blocked, added int) string {
	var parts []string
	due, late := 0, 0
	for _, task := range d.TasksDue {
		switch {
		case task.Due == day:
			due++
		case task.Due != "" && task.Due < day:
			late++
		}
	}
	if len(d.Focus) > 0 || due+late > 0 || blocked > 0 {
		counts := fmt.Sprintf("%d due today, %d overdue", due, late)
		if blocked >= 0 {
			counts += fmt.Sprintf(", %d blocked", blocked)
		}
		if added > 0 {
			counts += fmt.Sprintf(" (%d new)", added)
		}
		focus := d.Focus[:min(3, len(d.Focus))]
		if len(focus) > 0 {
			names := make([]string, 0, len(focus))
			for _, t := range focus {
				name := fmt.Sprintf("#%d %s", t.ID, strings.Join(strings.Fields(t.Title), " "))
				names = append(names, clipRunes(name, min(64, 102/len(focus))))
			}
			parts = append(parts, "Focus · "+strings.Join(names, " · "))
		}
		parts = append(parts, counts)
	}
	if d.Totals.Rooms > 0 {
		parts = append(parts, plural(d.Totals.Rooms, "room")+" active")
	}
	if d.Totals.TasksDone > 0 {
		parts = append(parts, plural(d.Totals.TasksDone, "task")+" done")
	}
	if n := len(d.Failed); n > 0 {
		parts = append(parts, plural(n, "schedule")+" failed")
	}
	if d.Waiting > 0 {
		parts = append(parts, plural(d.Waiting, "question")+" for you")
	}
	if n := len(d.Drafts); n > 0 {
		parts = append(parts, plural(n, "draft")+" to review")
	}
	return clipRunes(strings.Join(parts, ", "), 180)
}

func cleanupLine(c *cleanupOut) string {
	var parts []string
	if n := len(c.Notes); n > 0 {
		parts = append(parts, plural(n, "note")+" to check")
	}
	if n := len(c.IdleRooms); n > 0 {
		parts = append(parts, plural(n, "idle room"))
	}
	if n := len(c.OldRooms); n > 0 {
		parts = append(parts, plural(n, "old closed room"))
	}
	if n := len(c.OldDrafts); n > 0 {
		parts = append(parts, plural(n, "old draft"))
	}
	if n := len(c.Memories); n > 0 {
		parts = append(parts, count(n, "memory", "memories")+" to check")
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ")
}
