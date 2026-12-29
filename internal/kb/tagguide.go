package kb

import (
	"context"
	"fmt"
	"strings"
)

// TagRule is how agents tag a note, the same wording everywhere agents
// write notes, so the tags stay a small shared vocabulary that can find
// things when the knowledge base grows.
const TagRule = "Tag every note with 2 to 5 lowercase kebab-case tags: the tools, languages or services it is about " +
	"(tmux, fastapi, tailscale), the project when it belongs to one (agent-hub, shop, blog), and its kind when " +
	"one fits (case for a solved problem, setup for an install or configuration, gotcha, technique). " +
	"Reuse a tag in use before inventing a synonym (docker, not containers). Never tag ai for who wrote it: " +
	"agent-hub records the author."

// noTag are tags that say who wrote a note, not what it is about.
var noTag = map[string]bool{"ai": true}

// AgentTags cleans an agent's tags: lowercase, deduplicated, kebab-case,
// without authorship tags.
func AgentTags(tags []string) []string {
	var out []string
	for _, t := range cleanTags(tags) {
		t = strings.Join(strings.Fields(t), "-")
		if !noTag[t] {
			out = append(out, t)
		}
	}
	return out
}

// TagVocabulary lists the tags in use, most used first, for agents to
// reuse; at most limit of them.
func (s *Store) TagVocabulary(ctx context.Context, limit int) (string, error) {
	tags, err := s.Tags(ctx)
	if err != nil {
		return "", err
	}
	var names []string
	for _, t := range tags {
		if noTag[t.Tag] {
			continue
		}
		if len(names) == limit {
			break
		}
		names = append(names, fmt.Sprintf("%s (%d)", t.Tag, t.Count))
	}
	return strings.Join(names, ", "), nil
}
