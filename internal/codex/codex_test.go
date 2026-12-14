package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yagcioglutoprak/crossmem/internal/ojson"
)

const bin = "/opt/homebrew/bin/crossmem"

func options(home string) Options {
	return Options{Home: home, Bin: bin, AgentsMD: true, BackupDir: filepath.Join(home, "..", "backup")}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func actions(res *Result) string {
	var parts []string
	for _, c := range res.Changes {
		parts = append(parts, filepath.Base(c.Path)+"="+c.Action)
	}
	return strings.Join(parts, " ")
}

func TestInstallIntoEmptyHome(t *testing.T) {
	home := t.TempDir()
	res, err := Install(options(home))
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(res); got != "hooks.json=created config.toml=created AGENTS.md=created" {
		t.Errorf("first run: %s", got)
	}
	wantHooks := `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/opt/homebrew/bin/crossmem hook codex",
            "statusMessage": "Loading shared memory",
            "timeout": 10,
            "additionalContextLimit": 10000
          }
        ]
      }
    ]
  }
}
`
	if got := readFile(t, filepath.Join(home, "hooks.json")); got != wantHooks {
		t.Errorf("hooks.json:\n%s", got)
	}
	wantConfig := tomlStart + `
[mcp_servers.crossmem]
command = '/opt/homebrew/bin/crossmem'
args = ["mcp"]
` + tomlEnd + "\n"
	if got := readFile(t, filepath.Join(home, "config.toml")); got != wantConfig {
		t.Errorf("config.toml:\n%s", got)
	}

	st := Inspect(home)
	if st.HookFile == "" || !st.MCP || !st.AgentsMD || st.HookTrusted || st.MCPCommand != bin {
		t.Errorf("status: %+v", st)
	}

	res, err = Install(options(home))
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(res); got != "hooks.json=unchanged config.toml=unchanged AGENTS.md=unchanged" {
		t.Errorf("second run: %s", got)
	}

	res, err = Uninstall(options(home))
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(res); got != "hooks.json=removed config.toml=updated AGENTS.md=removed" {
		t.Errorf("uninstall: %s", got)
	}
	if got := readFile(t, filepath.Join(home, "config.toml")); strings.TrimSpace(got) != "" {
		t.Errorf("config.toml after uninstall: %q", got)
	}
}

const otherHooks = `{
  "description": "my hooks",
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "timeout": 30,
            "type": "command",
            "command": "notify.sh > /dev/null 2>&1"
          }
        ]
      }
    ],
    "SessionStart": [
      {
        "matcher": "startup|resume",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/python3 -I /Users/me/.codex/hooks/load_claude_memory.py",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
`

const otherConfig = `model = "some-model"
notify = ["a", "b"]

[features]
js_repl = false

[mcp_servers.node_repl]
command = "/bin/node_repl"   # keep this comment

[mcp_servers.node_repl.env]
KEY = "value"

[hooks.state."HOME/hooks.json:session_start:1:0"]
trusted_hash = "sha256:abc"
`

const otherAgents = "# Global rules\n\n## Writing\n\nShort sentences.\n"

func writeExisting(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "hooks.json"), []byte(otherHooks), 0o644)
	config := strings.ReplaceAll(otherConfig, "HOME", home)
	os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600)
	os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte(otherAgents), 0o644)
	return home
}

func TestInstallKeepsWhatIsThere(t *testing.T) {
	home := writeExisting(t)
	config := readFile(t, filepath.Join(home, "config.toml"))

	res, err := Install(options(home))
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(res); got != "hooks.json=updated config.toml=updated AGENTS.md=updated" {
		t.Errorf("install: %s", got)
	}
	if len(res.OtherMemoryHooks) != 1 || !strings.Contains(res.OtherMemoryHooks[0], "load_claude_memory.py") {
		t.Errorf("did not report the other memory hook: %v", res.OtherMemoryHooks)
	}

	hooks := readFile(t, filepath.Join(home, "hooks.json"))
	// The other hooks come first, byte for byte, and ours is appended after
	// them, so the position Codex stored their trust under does not move.
	prefix := otherHooks[:strings.Index(otherHooks, "      }\n    ]\n  }\n}")]
	if !strings.HasPrefix(hooks, prefix) {
		t.Errorf("existing hooks were changed:\n%s", hooks)
	}
	if !strings.Contains(hooks, `"command": "/opt/homebrew/bin/crossmem hook codex"`) {
		t.Errorf("our hook is missing:\n%s", hooks)
	}

	st := Inspect(home)
	if !st.HookTrusted {
		t.Error("trust entry for group 1, handler 0 was not found")
	}
	if got := readFile(t, filepath.Join(home, "config.toml")); !strings.HasPrefix(got, config) {
		t.Errorf("config.toml was changed above the block:\n%s", got)
	}
	if info, _ := os.Stat(filepath.Join(home, "config.toml")); info.Mode().Perm() != 0o600 {
		t.Errorf("config.toml mode is %v, want 0600", info.Mode().Perm())
	}
	if got := readFile(t, filepath.Join(home, "..", "backup", "config.toml")); got != config {
		t.Error("backup does not hold the old config.toml")
	}

	if _, err := Uninstall(options(home)); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(home, "config.toml")); got != config {
		t.Errorf("config.toml not restored:\n%q\nwant:\n%q", got, config)
	}
	if got := readFile(t, filepath.Join(home, "AGENTS.md")); got != otherAgents {
		t.Errorf("AGENTS.md not restored: %q", got)
	}
	if got := readFile(t, filepath.Join(home, "hooks.json")); got != otherHooks {
		t.Errorf("hooks.json not restored:\n%s", got)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	home := writeExisting(t)
	o := options(home)
	o.DryRun = true
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(res); got != "hooks.json=updated config.toml=updated AGENTS.md=updated" {
		t.Errorf("plan: %s", got)
	}
	if readFile(t, filepath.Join(home, "hooks.json")) != otherHooks || readFile(t, filepath.Join(home, "AGENTS.md")) != otherAgents {
		t.Error("dry run changed files")
	}
	if _, err := os.Stat(o.BackupDir); err == nil {
		t.Error("dry run made a backup")
	}
}

func TestReinstallAfterBinaryMoved(t *testing.T) {
	home := t.TempDir()
	if _, err := Install(options(home)); err != nil {
		t.Fatal(err)
	}
	o := options(home)
	o.Bin = "/Users/me/My Tools/crossmem"
	o.Approve = true
	if _, err := Install(o); err != nil {
		t.Fatal(err)
	}
	hooks := readFile(t, filepath.Join(home, "hooks.json"))
	if strings.Count(hooks, "hook codex") != 1 || !strings.Contains(hooks, `'/Users/me/My Tools/crossmem' hook codex`) {
		t.Errorf("hooks.json:\n%s", hooks)
	}
	config := readFile(t, filepath.Join(home, "config.toml"))
	if strings.Count(config, "[mcp_servers.crossmem]") != 1 || !strings.Contains(config, `command = '/Users/me/My Tools/crossmem'`) || !strings.Contains(config, `default_tools_approval_mode = "approve"`) {
		t.Errorf("config.toml:\n%s", config)
	}
}

// Codex can rewrite config.toml and drop comments. Without the markers the
// server table must still be found, replaced and removed.
func TestServerTableWithoutMarkers(t *testing.T) {
	config := "model = \"m\"\n\n[mcp_servers.crossmem]\ncommand = '/old/crossmem'\nargs = [\"mcp\"]\n\n[mcp_servers.crossmem.env]\nA = \"b\"\n\n[features]\nx = true\n"
	added := addMCP(config, bin, false, "")
	if strings.Count(added, "[mcp_servers.crossmem]") != 1 || strings.Contains(added, "/old/crossmem") || strings.Contains(added, "crossmem.env") {
		t.Errorf("old table not replaced:\n%s", added)
	}
	if got, want := removeMCP(added), "model = \"m\"\n\n[features]\nx = true\n"; got != want {
		t.Errorf("after removal:\n%q\nwant:\n%q", got, want)
	}
}

func TestInlineHooksStayInOneFile(t *testing.T) {
	home := t.TempDir()
	config := "[[hooks.Stop]]\n\n[[hooks.Stop.hooks]]\ntype = \"command\"\ncommand = \"notify.sh\"\n"
	os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600)
	o := options(home)
	o.AgentsMD = false
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(res); got != "config.toml=updated" {
		t.Errorf("install: %s", got)
	}
	if _, err := os.Stat(filepath.Join(home, "hooks.json")); err == nil {
		t.Error("hooks.json was created next to inline hooks")
	}
	got := readFile(t, filepath.Join(home, "config.toml"))
	if !strings.Contains(got, "[[hooks.SessionStart.hooks]]") || !strings.Contains(got, "command = '/opt/homebrew/bin/crossmem hook codex'") {
		t.Errorf("config.toml:\n%s", got)
	}
	if st := Inspect(home); !strings.HasSuffix(st.HookFile, "config.toml") || !st.MCP {
		t.Errorf("status: %+v", st)
	}
	if _, err := Uninstall(o); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(home, "config.toml")); got != config {
		t.Errorf("not restored:\n%q", got)
	}
}

func TestBrokenHooksFileIsNotOverwritten(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "hooks.json"), []byte("{ not json"), 0o644)
	if _, err := Install(options(home)); err == nil {
		t.Fatal("want an error")
	}
	if got := readFile(t, filepath.Join(home, "hooks.json")); got != "{ not json" {
		t.Errorf("file was changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); err == nil {
		t.Error("config.toml was written although the install failed")
	}
}

func TestMissingCodexHome(t *testing.T) {
	if _, err := Install(options(filepath.Join(t.TempDir(), "nope"))); err == nil {
		t.Fatal("want an error")
	}
}

func TestIsOurCommand(t *testing.T) {
	yes := []string{"/opt/homebrew/bin/crossmem hook codex", "'/Users/me/My Tools/crossmem' hook codex", `"C:\tools\crossmem.exe" hook codex`}
	no := []string{"/usr/bin/python3 load_memory.py", "crossmem mcp", "/bin/other hook codex", ""}
	for _, c := range yes {
		if !isOurCommand(c) {
			t.Errorf("not recognised: %s", c)
		}
	}
	for _, c := range no {
		if isOurCommand(c) {
			t.Errorf("wrongly recognised: %s", c)
		}
	}
}

func TestHooksJSONStaysValid(t *testing.T) {
	out, _, err := addHook([]byte(otherHooks), HookCommand(bin))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ojson.Parse(out); err != nil {
		t.Errorf("output is not JSON: %v", err)
	}
}
