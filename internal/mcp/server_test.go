package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yagcioglutoprak/crossmem/internal/memory"
)

type reply struct {
	ID     int `json:"id"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Tools           []struct {
			Name string `json:"name"`
		} `json:"tools"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Code int `json:"code"`
	} `json:"error"`
}

// session sends requests the way an MCP client does and returns the answers
// by request id.
func session(t *testing.T, env memory.Env, requests ...string) map[int]reply {
	t.Helper()
	var out bytes.Buffer
	server := &Server{Env: env, Version: "test"}
	if err := server.Serve(strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	replies := map[int]reply{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var r reply
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("bad reply %q: %v", line, err)
		}
		replies[r.ID] = r
	}
	return replies
}

func call(id int, tool string, args map[string]any) string {
	data, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	return string(data)
}

func text(r reply) string {
	if len(r.Result.Content) == 0 {
		return ""
	}
	return r.Result.Content[0].Text
}

func TestSession(t *testing.T) {
	env := memory.Env{ClaudeDir: t.TempDir(), StateDir: t.TempDir(), Now: time.Now}
	cwd := t.TempDir()
	save := map[string]any{
		"cwd": cwd, "name": "prefers-pnpm", "type": "feedback",
		"description": "Package manager is always pnpm",
		"body":        "Use pnpm, never npm.\n\n**Why:** the lockfiles are pnpm.",
	}
	replies := session(t, env,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"codex-mcp-client","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "memory_index", map[string]any{"cwd": cwd}),
		call(4, "memory_save", save),
		call(5, "memory_save", save),
		call(6, "memory_read", map[string]any{"cwd": cwd, "name": "prefers-pnpm"}),
		call(7, "memory_search", map[string]any{"cwd": cwd, "query": "lockfiles"}),
		call(8, "memory_index", map[string]any{"cwd": cwd}),
		call(9, "memory_forget", map[string]any{"cwd": cwd, "name": "prefers-pnpm"}),
		call(10, "memory_read", map[string]any{"cwd": cwd, "name": "prefers-pnpm"}),
		call(11, "memory_save", map[string]any{"cwd": "relative/path", "name": "x"}),
		`{"jsonrpc":"2.0","id":12,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":13,"method":"ping"}`,
	)
	if len(replies) != 13 {
		t.Fatalf("got %d replies, want 13 (the notification gets none)", len(replies))
	}
	if got := replies[1].Result.ProtocolVersion; got != "2025-03-26" {
		t.Errorf("protocol version %q", got)
	}
	if len(replies[2].Result.Tools) != 5 {
		t.Errorf("tools: %+v", replies[2].Result.Tools)
	}
	if !strings.Contains(text(replies[3]), "Nothing is saved for this project yet") {
		t.Errorf("empty index: %q", text(replies[3]))
	}
	if replies[4].Result.IsError || !strings.Contains(text(replies[4]), "Saved") {
		t.Errorf("save: %q", text(replies[4]))
	}
	if !replies[5].Result.IsError || !strings.Contains(text(replies[5]), "overwrite=true") {
		t.Errorf("second save should explain how to update: %q", text(replies[5]))
	}
	if !strings.Contains(text(replies[6]), "saved by: codex") || !strings.Contains(text(replies[6]), "Use pnpm, never npm.") {
		t.Errorf("read: %q", text(replies[6]))
	}
	if !strings.Contains(text(replies[7]), "prefers-pnpm [feedback]") {
		t.Errorf("search: %q", text(replies[7]))
	}
	if !strings.Contains(text(replies[8]), "- [Prefers pnpm](prefers-pnpm.md): Package manager is always pnpm") {
		t.Errorf("index: %q", text(replies[8]))
	}
	if replies[9].Result.IsError {
		t.Errorf("forget: %q", text(replies[9]))
	}
	if !replies[10].Result.IsError || !replies[11].Result.IsError {
		t.Error("reading a forgotten memory and a relative cwd should be tool errors")
	}
	if replies[12].Error == nil || replies[12].Error.Code != -32601 {
		t.Errorf("unknown method: %+v", replies[12])
	}
	if replies[13].Error != nil {
		t.Error("ping failed")
	}

	// The file must be where Claude Code looks for it.
	resolved, _ := filepath.EvalSymlinks(cwd)
	dir := filepath.Join(env.ClaudeDir, "projects", memory.Slug(resolved), "memory")
	if _, err := os.Stat(filepath.Join(dir, memory.IndexFile)); err != nil {
		t.Errorf("no index in Claude Code's folder: %v", err)
	}
}

func TestSearchAllProjects(t *testing.T) {
	env := memory.Env{ClaudeDir: t.TempDir(), StateDir: t.TempDir(), Now: time.Now}
	one, two := t.TempDir(), t.TempDir()
	replies := session(t, env,
		call(1, "memory_save", map[string]any{"cwd": one, "name": "staging-url", "type": "reference", "description": "Where staging lives", "body": "The staging dashboard is on the internal wiki."}),
		call(2, "memory_search", map[string]any{"cwd": two, "query": "staging"}),
		call(3, "memory_search", map[string]any{"cwd": two, "query": "staging", "all_projects": true}),
	)
	if !strings.Contains(text(replies[2]), "No memory matches") {
		t.Errorf("project search leaked another project: %q", text(replies[2]))
	}
	if !strings.Contains(text(replies[3]), "staging-url") {
		t.Errorf("all-projects search: %q", text(replies[3]))
	}
}

func TestBadJSONGetsParseError(t *testing.T) {
	var out bytes.Buffer
	server := &Server{Env: memory.Env{ClaudeDir: t.TempDir(), StateDir: t.TempDir(), Now: time.Now}}
	if err := server.Serve(strings.NewReader("{oops\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "-32700") {
		t.Errorf("reply: %s", out.String())
	}
}
