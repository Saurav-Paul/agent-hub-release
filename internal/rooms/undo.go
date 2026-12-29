package rooms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
)

// Undoing a turn puts the files a writing member's turn changed back the
// way the turn found them, by applying its patch in reverse to the working
// tree. The index, commits and every other file stay as they are. It is
// all or nothing, and refused whenever the patch cannot say exactly what
// the files were: then the manager undoes it by hand.

var undoMu sync.Mutex // one undo at a time: the check and the apply must see the same files

// Undone is a turn log entry saying an earlier changes entry was undone.
type Undone struct {
	Entry int64    `json:"entry"`
	Files []string `json:"files"`
}

// UndoTurn reverses the changes entry n of a member's turn log.
func (s *Store) UndoTurn(ctx context.Context, room, name string, n int64) (*Undone, error) {
	undoMu.Lock()
	defer undoMu.Unlock()
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	m, err := s.anyMember(ctx, room, name)
	if err != nil {
		return nil, err
	}
	for _, o := range r.Members {
		if o.In() && s.runner.Running(room, o.Name) {
			return nil, fmt.Errorf("%w: %s is in the middle of a turn; stop it or wait for it to finish", ErrInvalid, o.Name)
		}
	}
	var typ, text string
	err = s.db.QueryRowContext(ctx, `SELECT type, text FROM room_turn_log WHERE id = ? AND room = ? AND name = ?`, n, room, m.Name).Scan(&typ, &text)
	if err != nil || typ != "changes" {
		return nil, fmt.Errorf("%w: no such turn changes", ErrNotFound)
	}
	var done int
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_turn_log WHERE room = ? AND name = ? AND type = 'undone' AND json_extract(text, '$.entry') = ?`, room, m.Name, n).Scan(&done)
	if done > 0 {
		return nil, fmt.Errorf("%w: these changes were already undone", ErrInvalid)
	}
	var tc TurnChanges
	if err := json.Unmarshal([]byte(text), &tc); err != nil {
		return nil, fmt.Errorf("%w: the changes entry cannot be read", ErrInvalid)
	}
	if why := notUndoable(&tc); why != "" {
		return nil, fmt.Errorf("%w: cannot undo exactly: %s", ErrInvalid, why)
	}

	top, err := git(ctx, r.Folder, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%w: the room's folder is not a git repository any more", ErrInvalid)
	}
	dir := strings.TrimSpace(string(top))
	if out, err := apply(ctx, dir, tc.Patch, "--check"); err != nil {
		return nil, fmt.Errorf("%w: the files changed since this turn, so it cannot be undone exactly: %s", ErrInvalid, clip(out, 300))
	}
	if out, err := apply(ctx, dir, tc.Patch); err != nil {
		return nil, fmt.Errorf("undo failed, files left as they were: %s", clip(out, 300))
	}

	u := &Undone{Entry: n, Files: []string{}}
	for _, f := range tc.Files {
		u.Files = append(u.Files, f.Path)
	}
	b, _ := json.Marshal(u)
	s.turnLog(room, m.Name, "undone", string(b))
	list := strings.Join(u.Files, ", ")
	if len(u.Files) > 10 {
		list = strings.Join(u.Files[:10], ", ") + fmt.Sprintf(" and %d more", len(u.Files)-10)
	}
	s.insert(ctx, room, "agent-hub", "", "message", fmt.Sprintf(
		"The manager undid the changes from one of %s's turns: %s are back the way that turn found them. Read them again before relying on what that turn did.", m.Name, list))
	s.publish("room.updated", room, "", "agent-hub")
	return u, nil
}

// notUndoable says why a turn's record is not enough to restore its files.
func notUndoable(tc *TurnChanges) string {
	switch {
	case len(tc.Files) == 0:
		return "the turn changed nothing that was recorded"
	case tc.Clipped || tc.More > 0:
		return "the turn changed more than its log keeps"
	case !tc.Exact:
		return "this turn's record cannot restore the files byte for byte (text that is not UTF-8, or recorded before undo existed)"
	case len(tc.Others) > 0:
		return strings.Join(tc.Others, ", ") + " also worked in the folder during the turn, so some changes may be theirs"
	}
	for _, f := range tc.Files {
		switch {
		case f.Binary:
			return f.Path + " is binary"
		case f.Large:
			return f.Path + " was not compared"
		case f.BeforeUnknown:
			return f.Path + " had uncommitted changes that were not kept"
		}
	}
	return ""
}

// apply runs git apply in reverse on the working tree only.
func apply(ctx context.Context, dir, patch string, extra ...string) (string, error) {
	args := append([]string{"-c", "core.fsmonitor=false", "apply", "-R", "--whitespace=nowarn"}, extra...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(patch)
	cmd.Env = gitEnv()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}
