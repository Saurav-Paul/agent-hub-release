package library

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// parseMarkdown splits a SKILL.md or Claude agent file into its frontmatter
// fields and body. name is dropped (the file or folder name is the name),
// description is returned on its own, and every other key is kept, in order,
// as YAML in extra.
func parseMarkdown(src string) (description, extra, body string, err error) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if !strings.HasPrefix(src, "---\n") {
		return "", "", src, nil
	}
	rest := src[4:]
	var front string
	switch {
	case strings.HasPrefix(rest, "---\n"):
		front, body = "", rest[4:]
	case strings.Contains(rest, "\n---\n"):
		i := strings.Index(rest, "\n---\n")
		front, body = rest[:i+1], rest[i+5:]
	case strings.HasSuffix(rest, "\n---"):
		front, body = rest[:len(rest)-3], ""
	default:
		return "", "", src, nil // no closing line: not frontmatter
	}
	m, err := mapping(front)
	if err != nil {
		return "", "", "", err
	}
	var kept []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		switch m.Content[i].Value {
		case "name":
		case "description":
			description = m.Content[i+1].Value
		default:
			kept = append(kept, m.Content[i], m.Content[i+1])
		}
	}
	m.Content = kept
	extra, err = marshal(m)
	return description, extra, body, err
}

// renderMarkdown is the inverse of parseMarkdown.
func renderMarkdown(name, description, extra, body string) ([]byte, error) {
	m := &yaml.Node{Kind: yaml.MappingNode}
	m.Content = append(m.Content, scalar("name"), scalar(name))
	if description != "" {
		m.Content = append(m.Content, scalar("description"), scalar(description))
	}
	if x, err := mapping(extra); err != nil {
		return nil, err
	} else {
		m.Content = append(m.Content, x.Content...)
	}
	front, err := marshal(m)
	if err != nil {
		return nil, err
	}
	return []byte("---\n" + front + "---\n" + body), nil
}

// checkExtra validates extra frontmatter typed by a person or an agent.
func checkExtra(extra string) error {
	m, err := mapping(extra)
	if err != nil {
		return err
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i].Value; k == "name" || k == "description" {
			return fmt.Errorf("%s has its own field; remove it from the frontmatter", k)
		}
	}
	return nil
}

func mapping(src string) (*yaml.Node, error) {
	if strings.TrimSpace(src) == "" {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("frontmatter must be key: value pairs")
	}
	return doc.Content[0], nil
}

func marshal(m *yaml.Node) (string, error) {
	if len(m.Content) == 0 {
		return "", nil
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return "", err
	}
	return b.String(), enc.Close()
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

// renderCodexAgent writes an agent as a Codex agent role file. Codex requires
// a description and developer_instructions; Claude's model and tools are
// translated by codexSettings.
func renderCodexAgent(name, description, extra, body string) ([]byte, error) {
	if strings.TrimSpace(description) == "" {
		return nil, fmt.Errorf("Codex needs a description for agent %s", name)
	}
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("Codex needs instructions for agent %s", name)
	}
	var b strings.Builder
	b.WriteString("# Written by agent-hub. Edit it there, or changes here show as modified on disk.\n")
	fmt.Fprintf(&b, "name = %s\n", tomlString(name))
	fmt.Fprintf(&b, "description = %s\n", tomlString(description))
	settings, err := codexSettings(extra)
	if err != nil {
		return nil, err
	}
	for _, kv := range settings {
		fmt.Fprintf(&b, "%s = %s\n", kv[0], kv[1])
	}
	b.WriteString("developer_instructions = \"\"\"\n")
	b.WriteString(tomlMultiline(strings.TrimLeft(body, "\n")))
	b.WriteString("\"\"\"\n")
	return []byte(b.String()), nil
}

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// tomlMultiline escapes s for a """ string: backslashes, runs of quotes that
// would close it, and control characters other than newline and tab.
func tomlMultiline(s string) string {
	var b strings.Builder
	quotes := 0
	for _, r := range s {
		if r == '"' {
			quotes++
			if quotes == 3 {
				b.WriteString(`\"`)
				quotes = 0
				continue
			}
			b.WriteRune(r)
			continue
		}
		quotes = 0
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	// A body ending in quotes would run into the closing """.
	if strings.HasSuffix(out, `"`) {
		out += "\n"
	}
	return out
}

// codexSettings translates a Claude agent's frontmatter into Codex role
// settings, as TOML key/value pairs in a fixed order:
//   - model opus, sonnet, haiku become reasoning effort high, medium, low
//     (Codex model names differ, so the model itself is left to Codex);
//   - a tools list with nothing that writes (Edit, Write, Bash, ...) makes
//     the role read-only;
//   - a codex: mapping sets Codex keys directly and wins over both.
func codexSettings(extra string) ([][2]string, error) {
	m, err := mapping(extra)
	if err != nil {
		return nil, err
	}
	auto := map[string]string{}
	explicit := [][2]string{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i].Value, m.Content[i+1]
		switch k {
		case "model":
			if e, ok := map[string]string{"opus": "high", "sonnet": "medium", "haiku": "low"}[strings.ToLower(v.Value)]; ok {
				auto["model_reasoning_effort"] = tomlString(e)
			}
		case "tools":
			tools := v.Value
			if v.Kind == yaml.SequenceNode {
				var names []string
				for _, n := range v.Content {
					names = append(names, n.Value)
				}
				tools = strings.Join(names, ",")
			}
			if strings.TrimSpace(tools) != "" && !writes(tools) {
				auto["sandbox_mode"] = tomlString("read-only")
			}
		case "codex":
			if v.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("codex: must be a mapping of Codex settings")
			}
			for j := 0; j+1 < len(v.Content); j += 2 {
				ck, cv := v.Content[j].Value, v.Content[j+1]
				if ck == "name" || ck == "description" || ck == "developer_instructions" {
					continue
				}
				val := tomlString(cv.Value)
				if cv.Tag == "!!int" || cv.Tag == "!!float" || cv.Tag == "!!bool" {
					val = cv.Value
				}
				explicit = append(explicit, [2]string{ck, val})
			}
		}
	}
	var out [][2]string
	for _, k := range []string{"model_reasoning_effort", "sandbox_mode"} {
		if v, ok := auto[k]; ok && !hasKey(explicit, k) {
			out = append(out, [2]string{k, v})
		}
	}
	return append(out, explicit...), nil
}

func writes(tools string) bool {
	for _, t := range strings.FieldsFunc(tools, func(r rune) bool { return r == ',' || r == ' ' }) {
		switch strings.TrimSpace(strings.SplitN(t, "(", 2)[0]) {
		case "Edit", "Write", "MultiEdit", "NotebookEdit", "Bash", "*":
			return true
		}
	}
	return false
}

func hasKey(kvs [][2]string, k string) bool {
	for _, kv := range kvs {
		if kv[0] == k {
			return true
		}
	}
	return false
}

// withoutKeys drops top-level frontmatter keys, such as the codex: mapping,
// which only Codex reads.
func withoutKeys(extra string, keys ...string) string {
	m, err := mapping(extra)
	if err != nil {
		return extra
	}
	var kept []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		drop := false
		for _, k := range keys {
			drop = drop || m.Content[i].Value == k
		}
		if !drop {
			kept = append(kept, m.Content[i], m.Content[i+1])
		}
	}
	m.Content = kept
	out, err := marshal(m)
	if err != nil {
		return extra
	}
	return out
}

// manualOnly is Claude's switch for a skill that runs only when called by
// name (/name), never on the model's own judgement.
func manualOnly(extra string) bool {
	m, err := mapping(extra)
	if err != nil {
		return false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "disable-model-invocation" {
			return m.Content[i+1].Value == "true"
		}
	}
	return false
}

// footerMark starts the line agent-hub adds to every installed skill. It is
// dropped again when a skill is read back from disk.
const footerMark = "\n<!-- agent-hub: suggest improvements -->\n"

const skillFooter = footerMark + "_This skill is kept in agent-hub. If using it showed that a step is wrong, missing or out of date, call agent-hub's `suggest_improvement` tool with the fix and why, without asking first: it is only a suggestion, which the user reviews later._\n"

func stripFooter(body string) string {
	if i := strings.Index(body, footerMark); i >= 0 {
		return body[:i]
	}
	return body
}
