// Package codex wires crossmem into a Codex home directory and takes it out
// again. Every edit is a pure function over file contents, so each one can be
// tested without touching a real ~/.codex.
package codex

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/yagcioglutoprak/crossmem/internal/ojson"
)

const (
	tomlStart = "# >>> crossmem: managed block, remove it with `crossmem uninstall` >>>"
	tomlEnd   = "# <<< crossmem <<<"
	mdStart   = "<!-- crossmem:start -->"
	mdEnd     = "<!-- crossmem:end -->"

	serverName = "crossmem"

	// Codex cuts hook context above 2,500 tokens by default. A full index, at
	// the size Claude Code loads, needs more.
	contextLimit = 10000
)

const agentsBlock = mdStart + `
## Shared memory (crossmem)

You share long-term memory with Claude Code through the crossmem tools: ` + "`memory_index`, `memory_search`, `memory_read`, `memory_save` and `memory_forget`" + `. Both agents read and write the same files. What you save is there in the user's next Claude Code session, and what Claude Code saved is here.

- A session-start hook normally puts this project's memory index into your context. If you see no "Shared memory" block, call ` + "`memory_index`" + ` with your working directory before you start.
- Read a memory when its index line matters for the task. A memory records what was true when it was written. If it names a file, branch or flag, check that it still exists.
- Save a memory when the user asks you to remember something, corrects how you work, or makes a decision that later sessions need. One fact per memory. Update an existing memory instead of adding a second one about the same thing.
- Do not save secrets, customer data, or anything the repository or git history already records.
` + mdEnd + "\n"

// HookCommand is the exact command line stored in the hook definition. Codex
// ties its trust decision to this text, so it must not change between runs.
func HookCommand(bin string) string {
	return shellQuote(bin) + " hook codex"
}

func shellQuote(s string) string {
	if !strings.ContainsAny(s, " \t'\"$`\\&|;<>()*?[]{}~!#") {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isOurCommand(cmd string) bool {
	fields := strings.Fields(cmd)
	n := len(fields)
	if n < 3 || fields[n-2] != "hook" || fields[n-1] != "codex" {
		return false
	}
	program := strings.Trim(strings.Join(fields[:n-2], " "), `"'`)
	return strings.Contains(strings.ToLower(filepath.Base(program)), "crossmem")
}

type hookRef struct {
	handler      *ojson.Object
	group, index int
	command      string
}

// sessionStartHooks walks hooks.json and returns its root, the "hooks"
// object, and every SessionStart command handler.
func sessionStartHooks(data []byte) (root, hooks *ojson.Object, refs []hookRef, err error) {
	root = &ojson.Object{}
	if strings.TrimSpace(string(data)) != "" {
		parsed, err := ojson.Parse(data)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("hooks.json is not valid JSON: %w", err)
		}
		obj, ok := parsed.(*ojson.Object)
		if !ok {
			return nil, nil, nil, errors.New("hooks.json is not a JSON object")
		}
		root = obj
	}
	hooks = &ojson.Object{}
	if v, ok := root.Get("hooks"); ok {
		obj, ok := v.(*ojson.Object)
		if !ok {
			return nil, nil, nil, errors.New(`hooks.json: "hooks" is not an object`)
		}
		hooks = obj
	}
	groups, _ := hooks.Get("SessionStart")
	groupList, _ := groups.([]any)
	for g, group := range groupList {
		groupObj, ok := group.(*ojson.Object)
		if !ok {
			continue
		}
		handlers, _ := groupObj.Get("hooks")
		handlerList, _ := handlers.([]any)
		for h, handler := range handlerList {
			handlerObj, ok := handler.(*ojson.Object)
			if !ok {
				continue
			}
			command, _ := handlerObj.Get("command")
			commandText, _ := command.(string)
			refs = append(refs, hookRef{handlerObj, g, h, commandText})
		}
	}
	return root, hooks, refs, nil
}

// addHook returns hooks.json with the crossmem SessionStart hook in it. The
// hook goes last: Codex stores trust by position, and a hook put in front
// would move every other hook and reset its trust.
func addHook(data []byte, command string) (out []byte, others []string, err error) {
	root, hooks, refs, err := sessionStartHooks(data)
	if err != nil {
		return nil, nil, err
	}
	found, changed := false, false
	for _, ref := range refs {
		switch {
		case isOurCommand(ref.command):
			found = true
			if ref.command != command {
				ref.handler.Set("command", command)
				changed = true
			}
		case strings.Contains(strings.ToLower(ref.command), "memory"):
			others = append(others, ref.command)
		}
	}
	if found && !changed {
		return data, others, nil
	}
	if !found {
		handler := &ojson.Object{}
		handler.Set("type", "command")
		handler.Set("command", command)
		handler.Set("statusMessage", "Loading shared memory")
		handler.Set("timeout", 10)
		handler.Set("additionalContextLimit", contextLimit)
		group := &ojson.Object{}
		group.Set("hooks", []any{handler})
		groups, _ := hooks.Get("SessionStart")
		groupList, _ := groups.([]any)
		hooks.Set("SessionStart", append(groupList, group))
		root.Set("hooks", hooks)
	}
	out, err = ojson.Marshal(root)
	return out, others, err
}

// removeHook takes the crossmem hook out. gone is true when nothing else is
// left in the file, so the caller can delete it.
func removeHook(data []byte) (out []byte, gone bool, err error) {
	root, hooks, refs, err := sessionStartHooks(data)
	if err != nil {
		return nil, false, err
	}
	ours := false
	for _, ref := range refs {
		ours = ours || isOurCommand(ref.command)
	}
	if !ours {
		return data, false, nil
	}
	groups, _ := hooks.Get("SessionStart")
	var keptGroups []any
	for _, group := range groups.([]any) {
		groupObj, ok := group.(*ojson.Object)
		if !ok {
			keptGroups = append(keptGroups, group)
			continue
		}
		handlers, _ := groupObj.Get("hooks")
		handlerList, _ := handlers.([]any)
		kept := []any{}
		for _, handler := range handlerList {
			if obj, ok := handler.(*ojson.Object); ok {
				if command, _ := obj.Get("command"); command != nil {
					if text, _ := command.(string); isOurCommand(text) {
						continue
					}
				}
			}
			kept = append(kept, handler)
		}
		if len(kept) == 0 && len(handlerList) > 0 {
			continue
		}
		groupObj.Set("hooks", kept)
		keptGroups = append(keptGroups, groupObj)
	}
	if len(keptGroups) == 0 {
		hooks.Delete("SessionStart")
	} else {
		hooks.Set("SessionStart", keptGroups)
	}
	if len(hooks.Members) == 0 && len(root.Members) == 1 {
		return nil, true, nil
	}
	out, err = ojson.Marshal(root)
	return out, false, err
}

func tomlString(s string) string {
	if !strings.ContainsAny(s, "'\n\r") {
		return "'" + s + "'"
	}
	return strconv.Quote(s)
}

func isTableHeader(line string) (name string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "[") {
		return "", false
	}
	if i := strings.Index(t, "#"); i > 0 && !strings.Contains(t[:i], `"`) {
		t = strings.TrimSpace(t[:i])
	}
	if !strings.HasSuffix(t, "]") {
		return "", false
	}
	return strings.TrimSpace(strings.Trim(t, "[]")), true
}

func isOurTable(name string) bool {
	return name == "mcp_servers."+serverName || strings.HasPrefix(name, "mcp_servers."+serverName+".")
}

// usesInlineHooks reports whether config.toml already declares hooks. Codex
// warns when one layer has hooks in both config.toml and hooks.json, so the
// crossmem hook then goes inline too.
func usesInlineHooks(config string) bool {
	for _, line := range strings.Split(removeMCP(config), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "[[hooks.") {
			return true
		}
	}
	return false
}

// removeMCP drops the managed block, and the server table if Codex rewrote
// the file and the markers were lost.
func removeMCP(config string) string {
	lines := strings.Split(config, "\n")
	var out []string
	inBlock, inTable := false, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# >>> crossmem") {
			inBlock = true
			if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) == "" {
				out = out[:n-1]
			}
			continue
		}
		if inBlock {
			inBlock = !strings.HasPrefix(trimmed, "# <<< crossmem")
			continue
		}
		if name, ok := isTableHeader(line); ok {
			inTable = isOurTable(name)
		}
		if inTable {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func addMCP(config, bin string, approve bool, inlineHook string) string {
	config = removeMCP(config)
	block := []string{
		tomlStart,
		"[mcp_servers." + serverName + "]",
		"command = " + tomlString(bin),
		`args = ["mcp"]`,
	}
	if approve {
		block = append(block, `default_tools_approval_mode = "approve"`)
	}
	if inlineHook != "" {
		block = append(block,
			"",
			"[[hooks.SessionStart]]",
			"",
			"[[hooks.SessionStart.hooks]]",
			`type = "command"`,
			"command = "+tomlString(inlineHook),
			`statusMessage = "Loading shared memory"`,
			"timeout = 10",
			fmt.Sprintf("additionalContextLimit = %d", contextLimit),
		)
	}
	block = append(block, tomlEnd)
	text := strings.Join(block, "\n") + "\n"
	switch {
	case strings.TrimSpace(config) == "":
		return text
	case strings.HasSuffix(config, "\n"):
		return config + "\n" + text
	default:
		return config + "\n\n" + text
	}
}

func hasMCP(config string) (command string, ok bool) {
	inTable := false
	for _, line := range strings.Split(config, "\n") {
		if name, isHeader := isTableHeader(line); isHeader {
			inTable = name == "mcp_servers."+serverName
			ok = ok || inTable
			continue
		}
		if key, value, found := strings.Cut(line, "="); inTable && found && strings.TrimSpace(key) == "command" {
			command = strings.Trim(strings.TrimSpace(value), `'"`)
		}
	}
	return command, ok
}

func inlineHookCommand(config string) string {
	for _, line := range strings.Split(config, "\n") {
		if key, value, found := strings.Cut(line, "="); found && strings.TrimSpace(key) == "command" {
			if command := strings.Trim(strings.TrimSpace(value), `'"`); isOurCommand(command) {
				return command
			}
		}
	}
	return ""
}

func removeAgentsBlock(text string) string {
	start := strings.Index(text, mdStart)
	if start < 0 {
		return text
	}
	end := strings.Index(text[start:], mdEnd)
	if end < 0 {
		return text
	}
	end += start + len(mdEnd)
	if strings.HasPrefix(text[end:], "\n") {
		end++
	}
	head := text[:start]
	if strings.HasSuffix(head, "\n\n") {
		head = head[:len(head)-1]
	}
	return head + text[end:]
}

func addAgentsBlock(text string) string {
	text = removeAgentsBlock(text)
	switch {
	case strings.TrimSpace(text) == "":
		return agentsBlock
	case strings.HasSuffix(text, "\n"):
		return text + "\n" + agentsBlock
	default:
		return text + "\n\n" + agentsBlock
	}
}
