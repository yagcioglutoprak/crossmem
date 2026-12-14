package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yagcioglutoprak/crossmem/internal/memory"
)

type result struct {
	code           int
	stdout, stderr string
}

func crossmem(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errOut)
	return result{code, out.String(), errOut.String()}
}

func sandbox(t *testing.T) (claude, codexHome, project string) {
	t.Helper()
	claude, codexHome, project = t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("CROSSMEM_HOME", t.TempDir())
	return claude, codexHome, project
}

func TestCommandLineRoundTrip(t *testing.T) {
	claude, _, project := sandbox(t)

	r := crossmem(t, "Deploys go out on Tuesdays.\n", "save", "-C", project, "--name", "deploy-day", "--type", "project", "--description", "Deploy day is Tuesday")
	if r.code != 0 {
		t.Fatalf("save: %s", r.stderr)
	}
	if r := crossmem(t, "Again.", "save", "-C", project, "--name", "deploy-day", "--type", "project", "--description", "Deploy day"); r.code == 0 || !strings.Contains(r.stderr, "--overwrite") {
		t.Errorf("second save: code %d, %s", r.code, r.stderr)
	}
	if r := crossmem(t, "", "list", "-C", project); !strings.Contains(r.stdout, "deploy-day") {
		t.Errorf("list: %s", r.stdout)
	}
	if r := crossmem(t, "", "show", "-C", project, "deploy-day"); !strings.Contains(r.stdout, "Tuesdays") || !strings.Contains(r.stdout, "saved by: cli") {
		t.Errorf("show: %s", r.stdout)
	}
	if r := crossmem(t, "", "search", "-C", project, "tuesday"); !strings.Contains(r.stdout, "deploy-day [project]") {
		t.Errorf("search: %s", r.stdout)
	}
	if r := crossmem(t, "", "doctor", "-C", project); !strings.Contains(r.stdout, "1 memories") || !strings.Contains(r.stdout, "  ok") {
		t.Errorf("doctor: %s", r.stdout)
	}

	resolved, _ := filepath.EvalSymlinks(project)
	file := filepath.Join(claude, "projects", memory.Slug(resolved), "memory", "deploy-day.md")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("memory is not in Claude Code's folder: %v", err)
	}
	if r := crossmem(t, "", "forget", "-C", project, "deploy-day"); r.code != 0 {
		t.Errorf("forget: %s", r.stderr)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("file still there after forget")
	}
}

func TestHookGivesCodexTheIndex(t *testing.T) {
	_, _, project := sandbox(t)
	crossmem(t, "Body.", "save", "-C", project, "--name", "a-fact", "--type", "user", "--description", "Something to know")

	payload, _ := json.Marshal(map[string]any{"cwd": project, "hook_event_name": "SessionStart", "source": "startup"})
	r := crossmem(t, string(payload), "hook", "codex")
	if r.code != 0 {
		t.Fatalf("hook: %s", r.stderr)
	}
	var out struct {
		Hook struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("hook output is not JSON: %v\n%s", err, r.stdout)
	}
	if out.Hook.Event != "SessionStart" || !strings.Contains(out.Hook.Context, "- [A fact](a-fact.md): Something to know") {
		t.Errorf("context: %+v", out.Hook)
	}

	// Garbage on stdin must not break the session start.
	if r := crossmem(t, "not json", "hook", "codex"); r.code != 0 {
		t.Errorf("hook with bad input: code %d, %s", r.code, r.stderr)
	}
}

func TestInitStatusUninstall(t *testing.T) {
	claude, codexHome, project := sandbox(t)

	if r := crossmem(t, "", "init", "--dry-run", "--bin", "/usr/local/bin/crossmem"); r.code != 0 || !strings.Contains(r.stdout, "would be created") {
		t.Fatalf("dry run: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if entries, _ := os.ReadDir(codexHome); len(entries) != 0 {
		t.Fatal("dry run wrote files")
	}

	r := crossmem(t, "", "init", "--bin", "/usr/local/bin/crossmem")
	if r.code != 0 || !strings.Contains(r.stdout, "Done.") || !strings.Contains(r.stdout, "/hooks") {
		t.Fatalf("init: %d %s %s", r.code, r.stdout, r.stderr)
	}
	// A custom Claude directory has to survive Codex's reduced environment.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	env, err := memory.DefaultEnv()
	if err != nil || env.ClaudeDir != claude {
		t.Errorf("Claude directory not remembered: %q, %v", env.ClaudeDir, err)
	}

	r = crossmem(t, "", "status", "-C", project)
	for _, want := range []string{"not trusted yet", "MCP server     installed", "memory rules installed", "does not exist"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("status lacks %q:\n%s", want, r.stdout)
		}
	}

	if r := crossmem(t, "", "uninstall"); r.code != 0 {
		t.Fatalf("uninstall: %s", r.stderr)
	}
	if r := crossmem(t, "", "status", "-C", project); !strings.Contains(r.stdout, "missing, run: crossmem init") {
		t.Errorf("status after uninstall:\n%s", r.stdout)
	}
}

func TestUnknownCommand(t *testing.T) {
	if r := crossmem(t, "", "frobnicate"); r.code != 2 {
		t.Errorf("code %d", r.code)
	}
	if r := crossmem(t, "", "version"); !strings.Contains(r.stdout, "crossmem") {
		t.Errorf("version: %s", r.stdout)
	}
}
