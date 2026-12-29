package rooms

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// What a writing member's turn changed in the room's folder, worked out
// without writing anything to the repository: no index, no objects, no
// refs, no filters. The folder is read before and after the turn, and the
// two versions of each changed file are compared outside the repository.

const (
	maxTrackedFiles = 100_000          // past this, a folder is too big to compare
	maxKeptBytes    = 16 << 20         // dirty files kept in memory at the start of a turn
	maxFileBytes    = 2 << 20          // a larger file is listed, not compared
	maxChangedFiles = 200              // files compared per turn
	maxPatchBytes   = 64 << 10         // patch kept per turn
	snapshotTimeout = 30 * time.Second // per read of the folder
)

type fileStat struct {
	size int64
	mod  time.Time
	mode os.FileMode
}

// snapshot is a git working tree, within the room's folder, as a turn
// found it. Paths are from the repository's top.
type snapshot struct {
	top, folder string
	files       map[string]fileStat // every tracked or untracked, not ignored file
	staged      map[string]string   // the index's blob for each tracked file, as the turn started
	kept        map[string][]byte   // content of files that may differ from the index
	unknown     map[string]bool     // may differ from the index but too large to keep
	at          string              // when it was read, as now() writes times
}

// FileChange is one file a turn changed.
type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added, modified, deleted
	Add    int    `json:"add"`
	Del    int    `json:"del"`
	Binary bool   `json:"binary,omitempty"`
	// Large is a file too big to compare: listed without counts.
	Large bool `json:"large,omitempty"`
	// BeforeUnknown is a file that already had uncommitted changes too
	// large to keep: its diff is against the index, not the turn's start.
	BeforeUnknown bool `json:"before_unknown,omitempty"`
}

// TurnChanges is what a turn changed, as its log keeps it.
type TurnChanges struct {
	Files   []FileChange `json:"files"`
	More    int          `json:"more,omitempty"` // changed files past maxChangedFiles
	Patch   string       `json:"patch"`
	Clipped bool         `json:"clipped,omitempty"`
	// Exact is a patch that restores the files byte for byte, modes included.
	// Records from before it was kept are not trusted for undo.
	Exact  bool     `json:"exact,omitempty"`
	Others []string `json:"others,omitempty"` // members also active during the turn
}

// git runs a read-only git command in dir. Optional locks are off so
// status never refreshes the index, and the environment cannot point git
// at another repository or index.
func git(ctx context.Context, dir string, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Env = gitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		// diff --no-index exits 1 when the sides differ.
		if errors.As(err, &ee) && ee.ExitCode() == 1 && len(args) > 0 && args[0] == "diff" {
			return out, nil
		}
		return out, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// gitEnv is the environment without any GIT_ setting that could point git
// at another repository or index.
func gitEnv() []string {
	env := []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") && !strings.HasPrefix(e, "LC_ALL=") {
			env = append(env, e)
		}
	}
	return env
}

// takeSnapshot reads folder before a turn. It returns nil when the folder
// is not in a git repository or is too large to compare. Nothing it runs
// writes to the repository or runs its filters: the index is read, never
// refreshed, and files are compared by their stat only.
func takeSnapshot(ctx context.Context, folder string) (*snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	out, err := git(ctx, folder, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil // not a repository: nothing to compare
	}
	s := &snapshot{top: strings.TrimSpace(string(out)), folder: folder, staged: map[string]string{},
		kept: map[string][]byte{}, unknown: map[string]bool{}, at: now()}
	if s.files, err = listFiles(ctx, s.top, folder); err != nil || s.files == nil {
		return nil, err
	}
	// The blobs as they are now: a turn may stage or commit, so the index
	// cannot be read for the old version afterwards.
	out, err = git(ctx, folder, nil, "ls-files", "--stage", "--full-name", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	for _, e := range bytes.Split(out, []byte{0}) {
		meta, p, ok := strings.Cut(string(e), "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && f[2] == "0" {
			s.staged[p] = f[1]
		}
	}
	// Files that may differ from the index cannot be read back from git
	// later, so keep their content now: those whose stat differs from the
	// index (diff-files reads no content) and the untracked ones.
	changed, err := git(ctx, folder, nil, "diff-files", "--name-only", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	var maybe []string
	for _, p := range bytes.Split(changed, []byte{0}) {
		if len(p) > 0 {
			maybe = append(maybe, string(p))
		}
	}
	for p := range s.files {
		if _, tracked := s.staged[p]; !tracked {
			maybe = append(maybe, p)
		}
	}
	slices.Sort(maybe)
	budget := maxKeptBytes
	for _, p := range maybe {
		st, ok := s.files[p]
		if !ok || !st.mode.IsRegular() {
			continue
		}
		if st.size > maxFileBytes || int(st.size) > budget {
			s.unknown[p] = true
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.top, p))
		if err != nil {
			s.unknown[p] = true
			continue
		}
		s.kept[p] = b
		budget -= len(b)
	}
	return s, nil
}

// listFiles stats every tracked or untracked, not ignored file in folder,
// by its path from top.
func listFiles(ctx context.Context, top, folder string) (map[string]fileStat, error) {
	out, err := git(ctx, folder, nil, "ls-files", "-co", "--exclude-standard", "--full-name", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	files := map[string]fileStat{}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) == 0 {
			continue
		}
		if len(files) >= maxTrackedFiles {
			return nil, nil
		}
		fi, err := os.Lstat(filepath.Join(top, string(p)))
		if err != nil || fi.IsDir() {
			continue // deleted since it was staged, or a submodule
		}
		files[string(p)] = fileStat{size: fi.Size(), mod: fi.ModTime(), mode: fi.Mode()}
	}
	return files, nil
}

// changesSince compares the folder now with a snapshot taken before.
func (before *snapshot) changesSince(ctx context.Context) (*TurnChanges, error) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	after, err := listFiles(ctx, before.top, before.folder)
	if err != nil || after == nil {
		return nil, err
	}
	var paths []string
	status := map[string]string{}
	for p, a := range after {
		b, ok := before.files[p]
		switch {
		case !ok:
			status[p] = "added"
		case a != b:
			status[p] = "modified"
		default:
			continue
		}
		paths = append(paths, p)
	}
	for p := range before.files {
		if _, ok := after[p]; !ok {
			status[p] = "deleted"
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return &TurnChanges{Files: []FileChange{}}, nil
	}
	slices.Sort(paths)
	tc := &TurnChanges{Files: []FileChange{}}
	if len(paths) > maxChangedFiles {
		tc.More = len(paths) - maxChangedFiles
		paths = paths[:maxChangedFiles]
	}

	// Old versions: kept in memory, or the blob the index held at the start
	// for files that matched it.
	blobs := map[string]string{}
	for _, p := range paths {
		if _, kept := before.kept[p]; !kept && status[p] != "added" && before.files[p].mode.IsRegular() {
			if oid, ok := before.staged[p]; ok {
				blobs[p] = oid
			}
		}
	}
	indexed, tooLarge, err := readBlobs(ctx, before.top, blobs)
	if err != nil {
		return nil, err
	}

	tmp, err := os.MkdirTemp("", "agent-hub-turn-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	large := map[string]bool{}
	// Each side keeps the file's execute bit, so the patch records the mode
	// and undoing a turn can restore it.
	write := func(side, p string, b []byte, mode os.FileMode) error {
		f := filepath.Join(tmp, side, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			return err
		}
		perm := os.FileMode(0o600)
		if mode&0o100 != 0 {
			perm = 0o700
		}
		if err := os.WriteFile(f, b, perm); err != nil {
			return err
		}
		return os.Chmod(f, perm) // WriteFile leaves an existing file's mode, and the umask may trim it
	}
	for _, p := range paths {
		if status[p] != "added" {
			old, ok := before.kept[p]
			if !ok {
				old, ok = indexed[p]
			}
			if !ok && (tooLarge[p] || before.unknown[p] || !before.files[p].mode.IsRegular()) {
				large[p] = true // too big, a symlink or other special file: listed only
				continue
			}
			if err := write("a", p, old, before.files[p].mode); err != nil {
				return nil, err
			}
		}
		if status[p] != "deleted" {
			a := after[p]
			if !a.mode.IsRegular() || a.size > maxFileBytes {
				large[p] = true
				os.Remove(filepath.Join(tmp, "a", filepath.FromSlash(p)))
				continue
			}
			b, err := os.ReadFile(filepath.Join(before.top, p))
			if err != nil {
				large[p] = true
				os.Remove(filepath.Join(tmp, "a", filepath.FromSlash(p)))
				continue
			}
			if err := write("b", p, b, a.mode); err != nil {
				return nil, err
			}
		}
	}
	os.MkdirAll(filepath.Join(tmp, "a"), 0o700)
	os.MkdirAll(filepath.Join(tmp, "b"), 0o700)

	diff := []string{"diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-color"}
	num, err := git(ctx, tmp, nil, append(diff, "--numstat", "-z", "a", "b")...)
	if err != nil {
		return nil, err
	}
	counts := parseNumstat(num)
	patch, err := git(ctx, tmp, nil, append(diff, "--src-prefix=", "--dst-prefix=", "a", "b")...)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		fc := FileChange{Path: p, Status: status[p], BeforeUnknown: before.unknown[p], Large: large[p]}
		if c, ok := counts[p]; ok {
			fc.Add, fc.Del, fc.Binary = c.add, c.del, c.binary
		} else if !fc.Large {
			continue // touched but its content is the same
		}
		tc.Files = append(tc.Files, fc)
	}
	tc.Patch = string(patch)
	// Stored as JSON, a patch that is not valid UTF-8 would be altered, so
	// it could not restore the files byte for byte.
	tc.Exact = utf8.Valid(patch)
	if len(tc.Patch) > maxPatchBytes {
		tc.Patch = strings.ToValidUTF8(tc.Patch[:maxPatchBytes], "")
		tc.Clipped = true
	}
	return tc, nil
}

type numstat struct {
	add, del int
	binary   bool
}

// parseNumstat reads `diff --no-index --numstat -z a b`: for each file,
// "added\tdeleted\t", then its old and new paths (one may be /dev/null).
func parseNumstat(out []byte) map[string]numstat {
	res := map[string]numstat{}
	tok := strings.Split(string(out), "\x00")
	for i := 0; i+2 < len(tok); i += 3 {
		f := strings.Split(tok[i], "\t")
		if len(f) < 2 {
			break
		}
		p := tok[i+2]
		if p == "/dev/null" {
			p = tok[i+1]
		}
		p = p[strings.IndexByte(p, '/')+1:] // drop the a/ or b/ side
		var n numstat
		if f[0] == "-" {
			n.binary = true
		} else {
			n.add, _ = strconv.Atoi(f[0])
			n.del, _ = strconv.Atoi(f[1])
		}
		res[p] = n
	}
	return res
}

// readBlobs reads blobs by id, skipping any larger than maxFileBytes
// without reading them: their sizes are checked first.
func readBlobs(ctx context.Context, top string, blobs map[string]string) (map[string][]byte, map[string]bool, error) {
	res, large := map[string][]byte{}, map[string]bool{}
	if len(blobs) == 0 {
		return res, large, nil
	}
	paths := make([]string, 0, len(blobs))
	var in bytes.Buffer
	for p, oid := range blobs {
		paths = append(paths, p)
		in.WriteString(oid + "\n")
	}
	out, err := git(ctx, top, &in, "cat-file", "--batch-check")
	if err != nil {
		return nil, nil, err
	}
	// --batch-check answers each line in order: "<oid> blob <size>".
	var small []string
	in.Reset()
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if i >= len(paths) {
			break
		}
		f := strings.Fields(line)
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		if size, _ := strconv.Atoi(f[2]); size > maxFileBytes {
			large[paths[i]] = true
			continue
		}
		small = append(small, paths[i])
		in.WriteString(blobs[paths[i]] + "\n")
	}
	if len(small) == 0 {
		return res, large, nil
	}
	out, err = git(ctx, top, &in, "cat-file", "--batch")
	if err != nil {
		return nil, nil, err
	}
	r := bufio.NewReader(bytes.NewReader(out))
	for _, p := range small {
		head, err := r.ReadString('\n')
		if err != nil {
			break
		}
		f := strings.Fields(head)
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		size, _ := strconv.Atoi(f[2])
		b := make([]byte, size+1) // the content and its newline
		if _, err := io.ReadFull(r, b); err != nil {
			break
		}
		res[p] = b[:size]
	}
	return res, large, nil
}

// recordChanges logs what a writing member's turn changed, naming the
// other members who were active meanwhile, since they share the folder.
// running holds the lower-case names of members whose turns were running
// when this one started.
func (s *Store) recordChanges(ctx context.Context, room, name string, before *snapshot, running []string) {
	tc, err := before.changesSince(ctx)
	if err != nil {
		s.turnLog(room, name, "error", "could not read the folder's changes: "+clip(err.Error(), 300))
		return
	}
	if tc == nil || (len(tc.Files) == 0 && tc.More == 0) {
		return
	}
	others := map[string]bool{}
	if len(running) > 0 { // keys are lower case: use the names as members spell them
		if rows, err := s.db.QueryContext(ctx, `SELECT name FROM room_members WHERE room = ?`, room); err == nil {
			for rows.Next() {
				var n string
				if rows.Scan(&n) == nil && slices.Contains(running, strings.ToLower(n)) {
					others[n] = true
				}
			}
			rows.Close()
		}
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT name FROM room_turn_log WHERE room = ? AND name != ? COLLATE NOCASE AND type = 'turn' AND at >= ?
		UNION SELECT author FROM room_messages WHERE room = ? AND author != ? COLLATE NOCASE
			AND author NOT IN ('manager', 'agent-hub') AND created_at >= ?`,
		room, name, before.at, room, name, before.at)
	if err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				others[n] = true
			}
		}
		rows.Close()
	}
	for n := range others {
		tc.Others = append(tc.Others, n)
	}
	slices.Sort(tc.Others)
	b, err := json.Marshal(tc)
	if err != nil {
		return
	}
	s.turnLog(room, name, "changes", string(b))
}

// ChangeSummary counts files and the lines we could compare, as in the log.
type ChangeSummary struct {
	Files int `json:"files"`
	Add   int `json:"add"`
	Del   int `json:"del"`
}

// ShowChanges decorates a single room for display. A turn with no changes
// has no changes entry, so look up the newest of either marker per writer.
// Keep this out of fill: listing rooms must never load patches.
func (s *Store) ShowChanges(ctx context.Context, r *Room) {
	writers := make(map[string]*Member)
	for i := range r.Members {
		m := &r.Members[i]
		if m.Headless && m.Access == "write" && m.In() {
			m.LastChanges = nil
			writers[m.Name] = m
		}
	}
	if len(writers) == 0 {
		return
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.name, l.text FROM room_members m
		JOIN room_turn_log l ON l.id = (
			SELECT id FROM room_turn_log
			WHERE room = m.room AND name = m.name AND type IN ('turn', 'changes')
			ORDER BY id DESC LIMIT 1
		)
		WHERE m.room = ? AND m.mode = 'headless' AND m.access = 'write'
			AND m.left_at IS NULL AND l.type = 'changes'`, r.ID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var data []byte
		if err := rows.Scan(&name, &data); err != nil {
			return
		}
		m := writers[name]
		var c struct {
			Files []FileChange
			More  int
		}
		if m == nil || json.Unmarshal(data, &c) != nil || len(c.Files)+c.More == 0 {
			continue
		}
		summary := &ChangeSummary{Files: len(c.Files) + c.More}
		for _, f := range c.Files {
			summary.Add += f.Add
			summary.Del += f.Del
		}
		m.LastChanges = summary
	}
}
