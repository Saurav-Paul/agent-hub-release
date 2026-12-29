package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"agent-hub/internal/kb"
	"agent-hub/internal/projects"
)

// Check once per local calendar month, including a late first start.
// Only explicit code examples are evidence. Never execute a note or
// follow it outside a configured project folder.
func (a *API) checkNotes(ctx context.Context, now time.Time) error {
	if a.Store == nil || a.Projects == nil {
		return nil
	}
	// Version the scan slot so an upgrade replaces already cached
	// placeholder findings on the first tick, even midway through a month.
	month := now.Format("2006-01") + ":v2"
	if last, err := a.Projects.CheckedMonth(ctx); err != nil || last >= month {
		return err
	}
	boards, err := a.Projects.Projects(ctx)
	if err != nil {
		return err
	}
	notes, err := a.Store.List(ctx, "", "", -1)
	if err != nil {
		return err
	}
	findings := []projects.NoteFinding{}
	for _, summary := range notes {
		n, err := a.Store.Get(ctx, summary.Slug)
		if errors.Is(err, kb.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if missing := missingReferences(n, boards); len(missing) > 0 {
			findings = append(findings, projects.NoteFinding{Slug: n.Slug, Title: n.Title, Version: n.Version, Missing: missing})
		}
	}
	return a.Projects.SaveFindings(ctx, month, findings)
}

// An edit resolves the old finding immediately. The next check reviews
// the new version again.
func (a *API) noteFindings(ctx context.Context) ([]projects.NoteFinding, error) {
	out := []projects.NoteFinding{}
	if a.Store == nil || a.Projects == nil {
		return out, nil
	}
	cached, err := a.Projects.Findings(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range cached {
		n, err := a.Store.Get(ctx, f.Slug)
		if errors.Is(err, kb.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n.Version == f.Version {
			out = append(out, f)
		}
	}
	return out, nil
}

var (
	inlineCode = regexp.MustCompile("\x60([^\x60\n]+)\x60")
	fileRef    = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)
	// Whole uppercase segments stand for roots like ROOT or DATA.
	// Dates are often placeholders inside a filename, e.g. hub-YYYY-MM-DD.db.gz.
	placeholderPath = regexp.MustCompile(`(^|/)[A-Z][A-Z0-9_]+(/|$)|(^|[^a-zA-Z0-9])(YYYY|MM|DD)+([^a-zA-Z0-9]|$)`)
	optionRef       = regexp.MustCompile(`^--[a-zA-Z][a-zA-Z0-9-]*$`)
	declaredOption  = regexp.MustCompile(`--[a-zA-Z][a-zA-Z0-9-]*`)
	scriptName      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_.-]*$`)
)

func missingReferences(n *kb.Note, boards []projects.Project) []string {
	// A project tag or name in the heading scopes relative paths. If
	// several projects match, only check absolute paths.
	var folders []string
	heading := "-" + projects.Slugify(n.Slug) + "-" + projects.Slugify(n.Title) + "-"
	for _, p := range boards {
		if slices.Contains(n.Tags, p.Slug) || strings.Contains(heading, "-"+p.Slug+"-") {
			if folders != nil && !slices.Equal(folders, p.Folders) {
				folders = nil
				break
			}
			folders = p.Folders
		}
	}
	var missing []string
	check := func(code string) {
		words := strings.Fields(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(code), "$ ")))
		if len(words) == 0 || len(missing) >= 10 {
			return
		}
		roots := folders
		if filepath.IsAbs(words[0]) {
			roots = nil
			for _, p := range boards {
				for _, dir := range p.Folders {
					if rel, err := filepath.Rel(dir, words[0]); err == nil && filepath.IsLocal(rel) {
						roots = []string{dir}
						words[0] = "./" + rel
						break
					}
				}
				if roots != nil {
					break
				}
			}
		}
		if len(roots) == 0 || (words[0] != "make" && words[0] != "npm" && words[0] != "pnpm" && words[0] != "yarn" && !strings.Contains(words[0], "/")) {
			return
		}
		// A file present in any checkout is enough. An inaccessible checkout
		// is inconclusive, as is disagreement about which option is missing.
		var issue string
		for _, dir := range roots {
			root, err := os.OpenRoot(dir)
			if err != nil {
				return
			}
			found := checkExample(root, words)
			root.Close()
			if found == "" || issue != "" && found != issue {
				return
			}
			issue = found
		}
		if !slices.Contains(missing, issue) {
			missing = append(missing, issue)
		}
	}
	fenced := false
	for line := range strings.SplitSeq(n.Body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			check(line)
			continue
		}
		for _, m := range inlineCode.FindAllStringSubmatch(line, -1) {
			check(m[1])
		}
	}
	return missing
}

func checkExample(root *os.Root, words []string) string {
	path := words[0]
	if path == "make" && len(words) == 2 && scriptName.MatchString(words[1]) {
		data := exampleFile(root, "Makefile")
		if data != "" && !strings.Contains(data, "include ") && !strings.Contains(data, "%:") && !strings.Contains(data, words[1]) {
			return "make " + words[1]
		}
		return ""
	}
	if (path == "npm" || path == "pnpm" || path == "yarn") && len(words) >= 3 && words[1] == "run" && scriptName.MatchString(words[2]) {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal([]byte(exampleFile(root, "package.json")), &pkg) == nil && pkg.Scripts != nil {
			if _, exists := pkg.Scripts[words[2]]; !exists {
				return strings.Join(words[:3], " ")
			}
		}
		return ""
	}
	// The file allowlist already rejects <name>, {name} and $VAR.
	if !filepath.IsLocal(path) || !fileRef.MatchString(path) || placeholderPath.MatchString(path) ||
		strings.Contains(path, "..") || strings.Contains(path, "//") {
		return ""
	}
	// Require a recognizable source path, or a command explicitly
	// relative to the repo. Ignore generated output and hidden files.
	name := filepath.Clean(path)
	if strings.HasPrefix(name, ".") || strings.Contains(name, "/.") || strings.HasPrefix(name, "node_modules/") || strings.HasPrefix(name, "dist/") {
		return ""
	}
	if !strings.HasPrefix(path, "./") && (!strings.Contains(name, "/") || filepath.Ext(name) == "") {
		return ""
	}
	if _, err := root.Stat(name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path
		}
		return ""
	}
	if len(words) < 2 || !strings.HasPrefix(path, "./") {
		return ""
	}
	switch filepath.Ext(name) {
	case ".sh", ".py", ".js", ".ts":
	default:
		return ""
	}
	data := exampleFile(root, name)
	if !declaredOption.MatchString(data) {
		return ""
	}
	for _, arg := range words[1:] {
		flag, _, _ := strings.Cut(arg, "=")
		if optionRef.MatchString(flag) && !strings.Contains(data, flag) {
			return path + " " + flag
		}
	}
	return ""
}

func exampleFile(root *os.Root, path string) string {
	const limit = 256 << 10
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return ""
	}
	f, err := root.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit {
		return ""
	}
	return string(b)
}
