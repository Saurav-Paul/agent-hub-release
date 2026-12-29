package rooms

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// Board tasks can wait on other tasks of the same room. A task waiting on
// one that is not done shows as blocked, and when the last task it waits
// on is done, agent-hub tells its owner it can start.

// addTaskAfter adds the waits_on column to boards made before it.
func addTaskAfter(db *sql.DB) error {
	var has int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('room_tasks') WHERE name = 'waits_on'`).Scan(&has); err != nil {
		return err
	}
	if has > 0 {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE room_tasks ADD COLUMN waits_on TEXT NOT NULL DEFAULT '[]'`); err != nil {
		return fmt.Errorf("adding waits_on to room tasks: %w", err)
	}
	return nil
}

func statuses(tasks []Task) map[int64]string {
	out := make(map[int64]string, len(tasks))
	for _, t := range tasks {
		out[t.ID] = t.Status
	}
	return out
}

func waiting(status map[int64]string, t Task) bool {
	for _, id := range t.After {
		if st, ok := status[id]; ok && st != "done" {
			return true
		}
	}
	return false
}

// blocked says whether t waits on a task of the board that is not done.
// The board is as it was before t changed; t's own row in it is ignored.
func blocked(board []Task, t Task) bool {
	return waiting(statuses(board), t)
}

func markBlocked(tasks []Task) {
	status := statuses(tasks)
	for i := range tasks {
		tasks[i].Blocked = waiting(status, tasks[i])
	}
}

// checkAfter cleans the tasks one waits on: tasks of this board, not itself,
// and not waiting on it in turn, however indirectly.
func checkAfter(board []Task, self int64, ids []int64) ([]int64, error) {
	byID := make(map[int64]Task, len(board))
	for _, t := range board {
		byID[t.ID] = t
	}
	out := []int64{}
	for _, id := range ids {
		if slices.Contains(out, id) {
			continue
		}
		if id == self && self != 0 {
			return nil, fmt.Errorf("%w: a task cannot wait on itself", ErrInvalid)
		}
		if _, ok := byID[id]; !ok {
			return nil, fmt.Errorf("%w: no task %d on this board to wait on", ErrInvalid, id)
		}
		out = append(out, id)
	}
	if self == 0 {
		return out, nil // a new task: nothing waits on it yet
	}
	// Walk what the chosen tasks wait on; reaching self is a loop.
	seen := map[int64]bool{}
	next := slices.Clone(out)
	for len(next) > 0 {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		for _, a := range byID[id].After {
			if a == self {
				return nil, fmt.Errorf("%w: task %d already waits on task %d, so %d cannot wait on it", ErrInvalid, id, self, self)
			}
			next = append(next, a)
		}
	}
	return out, nil
}

// unblocked lists the open tasks that waited on done and wait on nothing
// else now. board is as it was before done changed.
func unblocked(board []Task, done Task) []Task {
	status := statuses(board)
	status[done.ID] = "done"
	var out []Task
	for _, t := range board {
		if t.ID == done.ID || t.Status == "done" || !slices.Contains(t.After, done.ID) {
			continue
		}
		if !waiting(status, t) {
			out = append(out, t)
		}
	}
	return out
}

// tellReady tells the owner of each task that done unblocked it, waking
// it; a task without an owner is announced to the room.
func (s *Store) tellReady(ctx context.Context, room string, done *Task, ready []Task) {
	if len(ready) == 0 {
		return
	}
	r, err := s.Get(ctx, room)
	if err != nil || r.Status != "open" {
		return
	}
	by := map[string][]Task{}
	var owners []string
	for _, t := range ready {
		o := ""
		for _, m := range r.Members {
			if t.Owner != "" && strings.EqualFold(m.Name, t.Owner) && m.In() {
				o = m.Name
			}
		}
		if _, ok := by[o]; !ok {
			owners = append(owners, o)
		}
		by[o] = append(by[o], t)
	}
	for _, o := range owners {
		var names []string
		for _, t := range by[o] {
			names = append(names, fmt.Sprintf("#%d (%s)", t.ID, clip(t.Title, 80)))
		}
		what := "task " + names[0] + " is"
		if len(names) > 1 {
			what = "tasks " + strings.Join(names, ", ") + " are"
		}
		lead := fmt.Sprintf("Task #%d (%s) is done", done.ID, clip(done.Title, 80))
		if o == "" {
			s.notice(ctx, room, "message", fmt.Sprintf("%s, so %s no longer blocked; no one in the room owns it yet.", lead, what))
			continue
		}
		s.insert(ctx, room, "agent-hub", o, "message", fmt.Sprintf("%s, so your %s ready to start, %s.", lead, what, o))
	}
}
