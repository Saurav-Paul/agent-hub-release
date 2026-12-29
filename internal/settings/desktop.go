package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"
)

// ConnectTarget is an explicit action on this Mac. Desktop is deliberately
// absent from the automatic startup connections in Connect.
func (s *Store) ConnectTarget(ctx context.Context, target, url string) Connection {
	var c Connection
	switch target {
	case "claude-desktop":
		return s.ConnectDesktop()
	case "claude":
		c = s.connectClaude(ctx, url)
	case "codex":
		c = s.connectCodex(url)
	default:
		return Connection{Agent: target, Result: "failed", Detail: "Unknown MCP client."}
	}
	c.Agent = target
	return c
}

func (s *Store) ConnectDesktop() Connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := Connection{Agent: "claude-desktop", Result: "failed"}
	binary, err := os.Executable()
	if err == nil {
		binary, err = filepath.Abs(binary)
	}
	if err != nil {
		c.Detail = "Could not locate the agent-hub executable."
		return c
	}
	file := filepath.Join(s.home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	if _, err := os.Stat(filepath.Dir(file)); errors.Is(err, os.ErrNotExist) {
		c.Result = "absent"
		c.Detail = "Open Claude Desktop on this Mac once, then try again."
		return c
	}
	added, err := installDesktop(file, binary)
	if err != nil {
		c.Detail = err.Error()
		return c
	}
	c.Result = "present"
	if added {
		c.Result = "added"
	}
	c.Detail = "Configured. Quit and restart Claude Desktop to load agent-hub."
	return c
}

// Locate a single member without reserializing the surrounding JSON. The
// offset is relative to src, even when the value contains escaped strings.
func desktopMember(src []byte, name string) (start int, value json.RawMessage, err error) {
	dec := json.NewDecoder(bytes.NewReader(src))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return 0, nil, errors.New("Expected a JSON object in Claude Desktop settings. File unchanged.")
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, nil, err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return 0, nil, err
		}
		if key == name {
			if value != nil {
				return 0, nil, fmt.Errorf("duplicate %q in Claude Desktop settings. File unchanged", name)
			}
			start, value = int(dec.InputOffset())-len(raw), raw
		}
	}
	return start, value, nil
}

func desktopConfig(src []byte, binary string) ([]byte, error) {
	if !json.Valid(src) || !utf8.Valid(src) {
		return nil, errors.New("Invalid Claude Desktop JSON. File unchanged.")
	}
	offset, servers, err := desktopMember(src, "mcpServers")
	if err != nil {
		return nil, err
	}
	entry := mustJSON(map[string]any{"command": binary, "args": []string{"mcp", "stdio"}})
	member := `"agent-hub": ` + string(entry)
	if servers == nil {
		servers = src
		member = `"mcpServers": {` + member + "}"
	} else {
		_, existing, err := desktopMember(servers, "agent-hub")
		if err != nil {
			return nil, err
		}
		if existing != nil {
			var cfg struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			}
			if json.Unmarshal(existing, &cfg) != nil || cfg.Command != binary || len(cfg.Args) != 2 || cfg.Args[0] != "mcp" || cfg.Args[1] != "stdio" {
				return nil, errors.New("Claude Desktop already has a different agent-hub entry. File unchanged.")
			}
			return nil, nil
		}
	}
	// Insert before the first existing member, preserving even whitespace,
	// large integers and the order and spelling of unrelated keys.
	where := bytes.IndexByte(servers, '{') + 1
	if bytes.TrimSpace(servers[where:])[0] != '}' {
		member += ","
	}
	i := offset + where
	updated := bytes.Join([][]byte{src[:i], []byte(member), src[i:]}, nil)
	if !json.Valid(updated) {
		return nil, errors.New("Could not safely update Claude Desktop settings. File unchanged.")
	}
	return updated, nil
}

func installDesktop(path, binary string) (bool, error) {
	st, err := os.Lstat(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	old := []byte("{}\n")
	if exists {
		if !st.Mode().IsRegular() {
			return false, errors.New("Claude Desktop config must be a regular file. File unchanged.")
		}
		old, err = os.ReadFile(path)
		if err != nil {
			return false, err
		}
	}
	data, err := desktopConfig(old, binary)
	if err != nil || data == nil {
		return false, err
	}
	if exists {
		stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
		if err := backupOnce(path+"."+stamp, old, 0600); err != nil {
			return false, fmt.Errorf("backing up Claude Desktop settings: %w", err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claude-desktop-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return false, err
	}
	if !exists {
		// Do not replace a file created concurrently by Claude Desktop.
		err = os.Link(tmp.Name(), path)
		return err == nil, err
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(st, current) {
		return false, errors.New("Claude Desktop settings changed. Try again.")
	}
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, old) {
		return false, errors.New("Claude Desktop settings changed. Try again.")
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, nil
}
