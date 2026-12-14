package memory

import (
	"strconv"
	"strings"
)

// Memory is one file in a memory folder.
type Memory struct {
	Name        string // file path inside the folder, without ".md"
	Path        string
	FrontName   string
	Description string
	Type        string
	Source      string
	Modified    string
	Body        string
	HasFront    bool

	front []string
}

func parse(name, path string, data []byte) *Memory {
	m := &Memory{Name: name, Path: path}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	front, body, ok := splitFront(text)
	m.Body = strings.TrimSpace(body)
	if !ok {
		return m
	}
	m.HasFront = true
	m.front = front

	fields := map[string]string{}
	section := ""
	for i := 0; i < len(front); i++ {
		line := front[i]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		indented := line[0] == ' ' || line[0] == '\t'
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found {
			continue
		}
		value = strings.TrimSpace(value)
		if indented {
			if section != "" {
				fields[section+"."+key] = unquote(value)
			}
			continue
		}
		section = ""
		switch {
		case value == "":
			section = key
		case isBlockScalar(value):
			var parts []string
			for i+1 < len(front) && (strings.HasPrefix(front[i+1], " ") || strings.HasPrefix(front[i+1], "\t")) {
				i++
				parts = append(parts, strings.TrimSpace(front[i]))
			}
			fields[key] = strings.Join(parts, " ")
		default:
			fields[key] = unquote(value)
		}
	}
	m.FrontName = fields["name"]
	m.Description = fields["description"]
	m.Type = fields["metadata.type"]
	if m.Type == "" {
		m.Type = fields["type"]
	}
	m.Source = fields["metadata.source"]
	m.Modified = fields["metadata.modified"]
	return m
}

func splitFront(text string) (front []string, body string, ok bool) {
	rest, found := strings.CutPrefix(text, "---\n")
	if !found {
		return nil, text, false
	}
	if strings.HasPrefix(rest, "---\n") {
		return nil, rest[4:], true
	}
	end := strings.Index(rest, "\n---\n")
	switch {
	case end >= 0:
		body = rest[end+5:]
	case strings.HasSuffix(rest, "\n---"):
		end = len(rest) - 4
	default:
		return nil, text, false
	}
	return strings.Split(rest[:end], "\n"), body, true
}

func isBlockScalar(v string) bool {
	switch v {
	case ">", "|", ">-", "|-", ">+", "|+":
		return true
	}
	return false
}

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		if s, err := strconv.Unquote(v); err == nil {
			return s
		}
		return v[1 : len(v)-1]
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}

// yamlScalar writes s as a one-line YAML value, quoted only when a plain
// scalar would be read as something else.
func yamlScalar(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return `""`
	}
	plain := !strings.ContainsAny(s[:1], "!&*#?|>'\"%@`{}[],-:") &&
		!strings.Contains(s, ": ") && !strings.Contains(s, " #") &&
		!strings.HasSuffix(s, ":")
	switch strings.ToLower(s) {
	case "true", "false", "null", "yes", "no", "on", "off", "~":
		plain = false
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		plain = false
	}
	if plain {
		return s
	}
	return strconv.Quote(s)
}

// setFront replaces or adds "key: value" in frontmatter lines. An empty
// section means a top-level key.
func setFront(lines []string, section, key, value string) []string {
	entry := key + ": " + value
	if section == "" {
		for i, line := range lines {
			if !strings.HasPrefix(line, key+":") {
				continue
			}
			// Drop the continuation lines of a multi-line value.
			end := i + 1
			for end < len(lines) && (strings.HasPrefix(lines[end], " ") || strings.HasPrefix(lines[end], "\t")) {
				end++
			}
			return append(append(append([]string{}, lines[:i]...), entry), lines[end:]...)
		}
		for i, line := range lines {
			if isSectionOpener(line) {
				return append(append(append([]string{}, lines[:i]...), entry), lines[i:]...)
			}
		}
		return append(lines, entry)
	}

	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == section+":" && !strings.HasPrefix(line, " ") {
			start = i
			break
		}
	}
	if start < 0 {
		return append(lines, section+":", "  "+entry)
	}
	end := start + 1
	indent := "  "
	for end < len(lines) && (strings.HasPrefix(lines[end], " ") || strings.HasPrefix(lines[end], "\t")) {
		trimmed := strings.TrimLeft(lines[end], " \t")
		indent = lines[end][:len(lines[end])-len(trimmed)]
		if strings.HasPrefix(trimmed, key+":") {
			out := append([]string{}, lines...)
			out[end] = indent + entry
			return out
		}
		end++
	}
	return append(append(append([]string{}, lines[:end]...), indent+entry), lines[end:]...)
}

func isSectionOpener(line string) bool {
	if line == "" || line[0] == ' ' || line[0] == '\t' {
		return false
	}
	key, value, found := strings.Cut(line, ":")
	return found && key != "" && strings.TrimSpace(value) == ""
}

func render(front []string, body string) []byte {
	return []byte("---\n" + strings.Join(front, "\n") + "\n---\n\n" + strings.TrimSpace(body) + "\n")
}

func hasTopKey(lines []string, key string) bool {
	for _, line := range lines {
		if strings.HasPrefix(line, key+":") {
			return true
		}
	}
	return false
}
