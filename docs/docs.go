// Package docs serves the versioned manual compiled into the core.
// It never reads the user's database or a caller-supplied file path.
package docs

import (
	"cmp"
	"embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed *.md
var files embed.FS

type Page struct {
	Slug    string `json:"slug" yaml:"-"`
	Order   int    `json:"order" yaml:"order"`
	Title   string `json:"title" yaml:"title"`
	Summary string `json:"summary" yaml:"summary"`
	Body    string `json:"body,omitempty" yaml:"-"`
	Heading string `json:"heading,omitempty" yaml:"-"`
	Excerpt string `json:"excerpt,omitempty" yaml:"-"`
}

var catalog = sync.OnceValues(func() ([]Page, error) {
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var pages []Page
	for _, f := range entries {
		b, err := files.ReadFile(f.Name())
		if err != nil {
			return nil, err
		}
		p := Page{Slug: strings.TrimSuffix(f.Name(), ".md")}
		text, start := strings.CutPrefix(strings.ReplaceAll(string(b), "\r\n", "\n"), "---\n")
		front, body, end := strings.Cut(text, "\n---\n")
		if !start || !end {
			return nil, fmt.Errorf("%s: missing front matter", f.Name())
		}
		if err := yaml.Unmarshal([]byte(front), &p); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		p.Body = strings.TrimSpace(body)
		if p.Order <= 0 || p.Title == "" || p.Summary == "" || p.Body == "" {
			return nil, fmt.Errorf("%s: incomplete page", f.Name())
		}
		pages = append(pages, p)
	}
	slices.SortFunc(pages, func(a, b Page) int { return cmp.Compare(a.Order, b.Order) })
	return pages, nil
})

func Get(slug string) (Page, bool, error) {
	pages, err := catalog()
	if err != nil {
		return Page{}, false, err
	}
	for _, p := range pages {
		if p.Slug == slug {
			return p, true, nil
		}
	}
	return Page{}, false, nil
}

var separators = regexp.MustCompile("[^a-z0-9]+")

func anchor(title string) string {
	return strings.Trim(separators.ReplaceAllString(strings.ToLower(title), "-"), "-")
}

func sectionTitle(line string) (string, bool) {
	if h, ok := strings.CutPrefix(line, "### "); ok {
		return h, true
	}
	return strings.CutPrefix(line, "## ")
}

// Search returns the table of contents for an empty query. All query words
// must match a page. Link to the section with the most matches on one line.
func Search(query string) ([]Page, error) {
	pages, err := catalog()
	if err != nil {
		return nil, err
	}
	out := []Page{}
	words := strings.Fields(strings.ToLower(query))
	for _, p := range pages {
		if len(words) > 0 {
			text := strings.ToLower(p.Title + " " + p.Summary + " " + p.Body)
			if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
				continue
			}
			heading, best := "", 0
			for line := range strings.SplitSeq(p.Body, "\n") {
				if h, ok := sectionTitle(line); ok {
					heading = anchor(h)
				}
				lower := strings.ToLower(line)
				count := 0
				for _, w := range words {
					if strings.Contains(lower, w) {
						count++
					}
				}
				if count > best {
					best = count
					p.Heading = heading
					p.Excerpt = strings.TrimLeft(line, "# -")
					if s := []rune(p.Excerpt); len(s) > 200 {
						p.Excerpt = string(s[:200]) + "…"
					}
				}
			}
		}
		p.Body = ""
		out = append(out, p)
	}
	return out, nil
}
