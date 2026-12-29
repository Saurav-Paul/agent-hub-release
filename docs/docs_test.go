package docs

import (
	"regexp"
	"strings"
	"testing"
)

func TestManual(t *testing.T) {
	pages, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) == 0 {
		t.Fatal("empty manual")
	}
	privacy := regexp.MustCompile(`(?i)\b100\.(?:[0-9]{1,3}\.){2}[0-9]{1,3}\b|/Users[/]|\broom-[0-9a-f]{6}\b`)
	slug := regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")
	links := regexp.MustCompile(`\]\(([^)]+)\)`)
	anchors := map[string]map[string]bool{}
	for i, p := range pages {
		if !slug.MatchString(p.Slug) || p.Title == "" || p.Summary == "" || p.Body == "" || i > 0 && pages[i-1].Order >= p.Order {
			t.Errorf("%s: check title, order, summary, slug and content", p.Slug)
		}
		b, err := files.ReadFile(p.Slug + ".md")
		if err != nil || privacy.Match(b) {
			t.Errorf("%s: check private addresses, paths and identifiers", p.Slug)
		}
		ids := map[string]bool{}
		for line := range strings.SplitSeq(p.Body, "\n") {
			if title, ok := sectionTitle(line); ok {
				id := anchor(title)
				if id == "" || ids[id] {
					t.Errorf("%s: ambiguous heading %q", p.Slug, title)
				}
				ids[id] = true
			}
		}
		anchors[p.Slug] = ids
	}
	for _, p := range pages {
		for _, link := range links.FindAllStringSubmatch(p.Body, -1) {
			ref := link[1]
			if strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "http://") {
				continue
			}
			dest, hash, _ := strings.Cut(ref, "#")
			key := p.Slug
			if dest != "" {
				if !strings.HasSuffix(dest, ".md") {
					t.Errorf("%s: expected a relative Markdown link, got %q", p.Slug, ref)
				}
				key = strings.TrimSuffix(dest, ".md")
			}
			if ids, ok := anchors[key]; !ok || hash != "" && !ids[hash] {
				t.Errorf("%s: broken link %q", p.Slug, ref)
			}
		}
	}
}

func TestDocsSearch(t *testing.T) {
	list, err := Search("")
	if err != nil || len(list) == 0 || list[0].Slug != "getting-started" || list[0].Body != "" {
		t.Fatal(list, err)
	}
	hits, err := Search("ROTATE access")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range hits {
		if p.Slug == "settings-and-access" && p.Heading == "access-and-devices" && p.Body == "" && p.Excerpt != "" {
			return
		}
	}
	t.Fatalf("no matching section: %+v", hits)
}
