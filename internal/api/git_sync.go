package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// BranchState is what git and GitHub say about a ticket's branch.
type BranchState struct {
	Pushed  bool   // the branch is on origin
	PR      int    // its newest pull request, 0 when none
	PRState string // OPEN, MERGED or CLOSED
	URL     string
}

// gitBranch is a branch name safe to pass as an argument.
var gitBranch = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,200}$`)

// branchState asks gh and git, read-only and without a shell, about a
// branch of the checkout in dir.
func (a *API) branchState(ctx context.Context, dir, branch string) (BranchState, error) {
	if a.gitState != nil {
		return a.gitState(ctx, dir, branch)
	}
	var st BranchState
	if !gitBranch.MatchString(branch) || strings.Contains(branch, "..") {
		return st, fmt.Errorf("unsafe branch name %q", branch)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var prs []struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		URL    string `json:"url"`
	}
	// Without gh (missing, signed out, a non-GitHub remote) the branch can
	// still count as pushed.
	if out, err := tool(ctx, dir, "gh", "pr", "list", "--head", branch, "--state", "all", "--limit", "1", "--json", "number,state,url"); err == nil {
		json.Unmarshal(out, &prs)
	}
	if len(prs) > 0 {
		st.PR, st.PRState, st.URL, st.Pushed = prs[0].Number, prs[0].State, prs[0].URL, true
		return st, nil
	}
	// No pull request: is the branch at least pushed? Exit 2 means no.
	_, err := tool(ctx, dir, "git", "ls-remote", "--exit-code", "--heads", "origin", "refs/heads/"+branch)
	var ee *exec.ExitError
	switch {
	case err == nil:
		st.Pushed = true
	case errors.As(err, &ee) && ee.ExitCode() == 2:
	default:
		return st, err
	}
	return st, nil
}

// tool runs a command found in the tool path, in dir, and gives its output.
func tool(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	path := lookTool(name)
	if path == "" {
		return nil, fmt.Errorf("%s not found", name)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+toolPath(), "GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return out, err
		}
		return out, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// withNote puts an event ahead of a task's note, or gives nil when the two
// do not fit: what someone wrote is never cut.
func withNote(event, note string) *string {
	if note != "" {
		event += " " + note
	}
	if utf8.RuneCountInString(event) > 2000 {
		return nil
	}
	return &event
}
