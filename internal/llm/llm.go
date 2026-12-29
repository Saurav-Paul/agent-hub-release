// Package llm asks a model for structured answers, through the user's own
// Claude Code run headless: no API key of agent-hub's own, and the same
// account the sessions themselves use.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Runner answers prompt with JSON matching the JSON Schema schema.
type Runner func(ctx context.Context, prompt, schema string) (json.RawMessage, error)

// Model is the Claude model agent-hub's own work runs on.
const Model = "sonnet"

type haikuKey struct{}

// WithHaiku selects the smaller model for short, frequent summaries.
// The runner's tool and hook restrictions stay the same.
func WithHaiku(ctx context.Context) context.Context {
	return context.WithValue(ctx, haikuKey{}, true)
}

// Claude runs `claude -p` in dir with no tools, no MCP servers and no hooks:
// the run must not start agent-hub's session hooks again, nor act on anything.
func Claude(dir string) Runner {
	return func(ctx context.Context, prompt, schema string) (json.RawMessage, error) {
		bin, err := claudeBin()
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		model := Model
		if ctx.Value(haikuKey{}) == true {
			model = "haiku"
		}
		cmd := exec.CommandContext(ctx, bin, "-p",
			"--model", model,
			"--tools", "",
			"--strict-mcp-config",
			"--settings", `{"disableAllHooks":true}`,
			"--no-session-persistence",
			"--output-format", "json",
			"--json-schema", schema)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(prompt)
		cmd.Env = append(os.Environ(), "AGENT_HUB_INTERNAL=1")
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("claude: %v: %s", err, clip(stderr.String()+out.String(), 400))
		}
		var res struct {
			IsError          bool            `json:"is_error"`
			Result           string          `json:"result"`
			StructuredOutput json.RawMessage `json:"structured_output"`
		}
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			return nil, fmt.Errorf("claude: unreadable answer: %s", clip(out.String(), 400))
		}
		if res.IsError {
			return nil, fmt.Errorf("claude: %s", clip(res.Result, 400))
		}
		if len(res.StructuredOutput) > 0 && string(res.StructuredOutput) != "null" {
			return res.StructuredOutput, nil
		}
		if json.Valid([]byte(res.Result)) {
			return json.RawMessage(res.Result), nil
		}
		return nil, errors.New("claude: no structured answer")
	}
}

func claudeBin() (string, error) {
	if p, err := exec.LookPath("claude"); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(home, ".local", "bin", "claude"), "/opt/homebrew/bin/claude", "/usr/local/bin/claude"} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("claude: Claude Code is not installed")
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
