package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopSettings(t *testing.T) {
	for _, old := range []string{
		`{"coworkUserFilesPath":"a/b","preferences": { "id": 9007199254740993, "escaped": "a\u002fb" }}`,
		`{ "mcpServers" : {"existing":{"command":"other"}}, "custom": [1,2,3] }`,
		`{"mcpServers":{ }}`,
	} {
		s, home := newStore(t)
		path := filepath.Join(home, "Library/Application Support/Claude/claude_desktop_config.json")
		write(t, path, old)
		if c := s.ConnectDesktop(); c.Result != "added" {
			t.Fatal(c)
		}
		data := read(t, path)
		var cfg struct {
			Servers map[string]struct {
				Command string
				Args    []string
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(data), &cfg); err != nil {
			t.Fatal(err)
		}
		server := cfg.Servers["agent-hub"]
		binary, _ := os.Executable()
		if server.Command != binary || !filepath.IsAbs(server.Command) || strings.Join(server.Args, " ") != "mcp stdio" {
			t.Fatal(server)
		}
		for _, part := range []string{`"existing":{"command":"other"}`, `"custom": [1,2,3]`, `"coworkUserFilesPath":"a/b","preferences": { "id": 9007199254740993, "escaped": "a\u002fb" }`} {
			if strings.Contains(old, part) && !strings.Contains(data, part) {
				t.Fatal("changed unrelated config")
			}
		}
		before, _ := os.Stat(path)
		if c := s.ConnectDesktop(); c.Result != "present" {
			t.Fatal(c)
		}
		after, _ := os.Stat(path)
		if !os.SameFile(before, after) || read(t, path) != data {
			t.Fatal("rewrote unchanged file")
		}
		copies, _ := filepath.Glob(path + ".*.agent-hub-backup")
		if len(copies) != 1 || read(t, copies[0]) != old {
			t.Fatal("backup missing or changed")
		}
	}
}
func TestDesktopRefusesInvalidConfig(t *testing.T) {
	s, home := newStore(t)
	path := filepath.Join(home, "Library/Application Support/Claude/claude_desktop_config.json")
	for _, raw := range []string{"", "[]", "null", "{", "{} true", `{"mcpServers":null}`, `{"mcpServers":{},"mcpServers":{}}`, `{"mcpServers":{"agent-hub":{"command":"another"}}}`} {
		write(t, path, raw)
		if c := s.ConnectDesktop(); c.Result != "failed" || read(t, path) != raw {
			t.Fatal(raw, c)
		}
	}
	if copies, _ := filepath.Glob(path + ".*"); len(copies) != 0 {
		t.Fatal(copies)
	}
}
