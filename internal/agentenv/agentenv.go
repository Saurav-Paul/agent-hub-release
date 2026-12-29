// Package agentenv finds the coding agents' programs and gives them the
// environment they start in, for every way agent-hub launches one.
package agentenv

import (
	"os"
	"path/filepath"
	"strings"
)

// SearchPath is PATH with the places agents and their tools are
// installed in, which a service started by launchd does not have.
func SearchPath() string {
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"}
	return strings.Join(append(dirs, filepath.SplitList(os.Getenv("PATH"))...), string(os.PathListSeparator))
}

// Binary is the full path of a program on SearchPath, or its bare name
// when it is not there.
func Binary(name string) string {
	for _, dir := range filepath.SplitList(SearchPath()) {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return name
}

// Env is the service's environment for an agent, with PATH extended and
// without the variables a Claude Code session sets: a child inherits its
// permission behaviour from them.
func Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "CLAUDE") || k == "PATH" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "PATH="+SearchPath())
}
