package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yagcioglutoprak/crossmem/internal/fsx"
)

type Options struct {
	Home      string // the Codex home, usually ~/.codex
	Bin       string // absolute path of the crossmem binary
	Approve   bool   // let Codex call the memory tools without asking
	AgentsMD  bool   // add the memory rules to AGENTS.md
	DryRun    bool
	BackupDir string
}

// Change is one file and what happened to it.
type Change struct {
	Path   string
	Action string // created, updated, removed, unchanged
	What   string
}

type Result struct {
	Changes []Change
	// OtherMemoryHooks are SessionStart hooks that look like they load memory
	// too. With two of them the index lands in the context twice.
	OtherMemoryHooks []string
	BackedUp         bool
}

type plan struct {
	path   string
	what   string
	before []byte
	after  []byte // nil means delete
	exists bool
	mode   fs.FileMode
}

func read(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

func (o Options) apply(plans []plan) (*Result, error) {
	res := &Result{}
	for _, p := range plans {
		change := Change{Path: p.path, What: p.what}
		switch {
		case p.after == nil && !p.exists, p.after != nil && p.exists && string(p.before) == string(p.after):
			change.Action = "unchanged"
		case p.after == nil:
			change.Action = "removed"
		case !p.exists:
			change.Action = "created"
		default:
			change.Action = "updated"
		}
		res.Changes = append(res.Changes, change)
		if o.DryRun || change.Action == "unchanged" {
			continue
		}
		if p.exists && o.BackupDir != "" {
			if err := os.MkdirAll(o.BackupDir, 0o700); err != nil {
				return res, err
			}
			// config.toml can hold tokens, so the copy is private.
			if err := os.WriteFile(filepath.Join(o.BackupDir, filepath.Base(p.path)), p.before, 0o600); err != nil {
				return res, err
			}
			res.BackedUp = true
		}
		if p.after == nil {
			if err := os.Remove(p.path); err != nil {
				return res, err
			}
			continue
		}
		if err := fsx.WriteAtomic(p.path, p.after, p.mode); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Install adds the session hook, the MCP server and the AGENTS.md rules. It
// is safe to run again: a second run changes nothing.
func Install(o Options) (*Result, error) {
	if info, err := os.Stat(o.Home); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("no Codex home at %s: install Codex and start it once, or set CODEX_HOME", o.Home)
	}
	hooksPath := filepath.Join(o.Home, "hooks.json")
	configPath := filepath.Join(o.Home, "config.toml")
	agentsPath := filepath.Join(o.Home, "AGENTS.md")

	hooksData, hooksExist, err := read(hooksPath)
	if err != nil {
		return nil, err
	}
	configData, configExists, err := read(configPath)
	if err != nil {
		return nil, err
	}
	agentsData, agentsExist, err := read(agentsPath)
	if err != nil {
		return nil, err
	}

	command := HookCommand(o.Bin)
	inline := usesInlineHooks(string(configData))
	var plans []plan
	var others []string

	if inline {
		if hooksExist {
			after, gone, err := removeHook(hooksData)
			if err != nil {
				return nil, err
			}
			if gone {
				after = nil
			}
			plans = append(plans, plan{hooksPath, "session hook (moved to config.toml)", hooksData, after, true, 0o644})
		}
		after := addMCP(string(configData), o.Bin, o.Approve, command)
		plans = append(plans, plan{configPath, "MCP server and session hook", configData, []byte(after), configExists, 0o600})
	} else {
		after, found, err := addHook(hooksData, command)
		if err != nil {
			return nil, err
		}
		others = found
		plans = append(plans, plan{hooksPath, "session hook", hooksData, after, hooksExist, 0o644})
		config := addMCP(string(configData), o.Bin, o.Approve, "")
		plans = append(plans, plan{configPath, "MCP server", configData, []byte(config), configExists, 0o600})
	}
	if o.AgentsMD {
		after := addAgentsBlock(string(agentsData))
		plans = append(plans, plan{agentsPath, "memory rules", agentsData, []byte(after), agentsExist, 0o644})
	}

	res, err := o.apply(plans)
	if res != nil {
		res.OtherMemoryHooks = others
	}
	return res, err
}

// Uninstall removes everything Install added and leaves the rest as it was.
func Uninstall(o Options) (*Result, error) {
	var plans []plan
	hooksPath := filepath.Join(o.Home, "hooks.json")
	if data, ok, err := read(hooksPath); err != nil {
		return nil, err
	} else if ok {
		after, gone, err := removeHook(data)
		if err != nil {
			return nil, err
		}
		if gone {
			after = nil
		}
		plans = append(plans, plan{hooksPath, "session hook", data, after, true, 0o644})
	}
	configPath := filepath.Join(o.Home, "config.toml")
	if data, ok, err := read(configPath); err != nil {
		return nil, err
	} else if ok {
		plans = append(plans, plan{configPath, "MCP server", data, []byte(removeMCP(string(data))), true, 0o600})
	}
	agentsPath := filepath.Join(o.Home, "AGENTS.md")
	if data, ok, err := read(agentsPath); err != nil {
		return nil, err
	} else if ok {
		after := []byte(removeAgentsBlock(string(data)))
		if strings.TrimSpace(string(after)) == "" && strings.TrimSpace(string(data)) != "" {
			after = nil
		}
		plans = append(plans, plan{agentsPath, "memory rules", data, after, true, 0o644})
	}
	return o.apply(plans)
}

// Status says which parts are in place.
type Status struct {
	Home             string
	Exists           bool
	HookFile         string // file that declares the hook, empty when missing
	HookCommand      string
	HookTrusted      bool
	MCP              bool
	MCPCommand       string
	AgentsMD         bool
	OtherMemoryHooks []string
}

func Inspect(home string) Status {
	st := Status{Home: home}
	info, err := os.Stat(home)
	st.Exists = err == nil && info.IsDir()
	if !st.Exists {
		return st
	}
	config, _, _ := read(filepath.Join(home, "config.toml"))
	hooksPath := filepath.Join(home, "hooks.json")
	if data, ok, _ := read(hooksPath); ok {
		if _, _, refs, err := sessionStartHooks(data); err == nil {
			for _, ref := range refs {
				switch {
				case isOurCommand(ref.command):
					st.HookFile, st.HookCommand = hooksPath, ref.command
					// Codex writes this key once the user has trusted the hook in /hooks.
					key := fmt.Sprintf("[hooks.state.%q]", fmt.Sprintf("%s:session_start:%d:%d", hooksPath, ref.group, ref.index))
					st.HookTrusted = trustRecorded(string(config), key)
				case strings.Contains(strings.ToLower(ref.command), "memory"):
					st.OtherMemoryHooks = append(st.OtherMemoryHooks, ref.command)
				}
			}
		}
	}
	if st.HookFile == "" {
		if command := inlineHookCommand(string(config)); command != "" {
			st.HookFile, st.HookCommand = filepath.Join(home, "config.toml"), command
		}
	}
	st.MCPCommand, st.MCP = hasMCP(string(config))
	agents, _, _ := read(filepath.Join(home, "AGENTS.md"))
	st.AgentsMD = strings.Contains(string(agents), mdStart)
	return st
}

func trustRecorded(config, header string) bool {
	lines := strings.Split(config, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != header {
			continue
		}
		for _, next := range lines[i+1:] {
			if _, isHeader := isTableHeader(next); isHeader {
				break
			}
			if strings.HasPrefix(strings.TrimSpace(next), "trusted_hash") {
				return true
			}
		}
	}
	return false
}
