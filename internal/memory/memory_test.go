package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testEnv(t *testing.T) Env {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return Env{ClaudeDir: t.TempDir(), StateDir: t.TempDir(), Now: func() time.Time { return now }}
}

func testStore(t *testing.T) *Store {
	t.Helper()
	store, err := testEnv(t).Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func mustSave(t *testing.T, s *Store, req SaveRequest) {
	t.Helper()
	if _, err := s.Save(req); err != nil {
		t.Fatalf("save %s: %v", req.Name, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"/Users/me/Downloads":       "-Users-me-Downloads",
		"/Users/me/Memet Kebab/app": "-Users-me-Memet-Kebab-app",
		"/Users/me/easyjob.com":     "-Users-me-easyjob-com",
		"/private/tmp/a_b":          "-private-tmp-a-b",
		"/home/me/café":             "-home-me-caf-",
		"/home/me/\U0001F600":       "-home-me---",
		`C:\Users\me\proj`:          "C--Users-me-proj",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProjectRoot(t *testing.T) {
	base := t.TempDir()

	plain := filepath.Join(base, "plain", "sub")
	os.MkdirAll(plain, 0o755)
	if got := ProjectRoot(plain); got != plain {
		t.Errorf("outside git: got %s, want the directory itself", got)
	}

	repo := filepath.Join(base, "repo")
	deep := filepath.Join(repo, "a", "b")
	os.MkdirAll(filepath.Join(repo, ".git", "worktrees", "wt"), 0o755)
	os.MkdirAll(deep, 0o755)
	if got := ProjectRoot(deep); got != repo {
		t.Errorf("subdirectory: got %s, want %s", got, repo)
	}

	// A linked worktree shares the memory of the main checkout.
	worktree := filepath.Join(base, "wt")
	os.MkdirAll(filepath.Join(worktree, "src"), 0o755)
	gitdir := filepath.Join(repo, ".git", "worktrees", "wt")
	os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o644)
	os.WriteFile(filepath.Join(gitdir, "commondir"), []byte("../..\n"), 0o644)
	if got := ProjectRoot(filepath.Join(worktree, "src")); got != repo {
		t.Errorf("worktree: got %s, want %s", got, repo)
	}

	// A submodule has a .git file but is its own project.
	sub := filepath.Join(repo, "vendor", "lib")
	os.MkdirAll(sub, 0o755)
	os.MkdirAll(filepath.Join(repo, ".git", "modules", "lib"), 0o755)
	os.WriteFile(filepath.Join(sub, ".git"), []byte("gitdir: ../../.git/modules/lib\n"), 0o644)
	if got := ProjectRoot(sub); got != sub {
		t.Errorf("submodule: got %s, want %s", got, sub)
	}
}

func TestOpenUsesClaudeLayout(t *testing.T) {
	env := testEnv(t)
	project := t.TempDir()
	resolved, _ := filepath.EvalSymlinks(project)
	store, err := env.Open(project)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(env.ClaudeDir, "projects", Slug(resolved), "memory")
	if store.Dir != want {
		t.Errorf("Dir = %s, want %s", store.Dir, want)
	}

	custom := filepath.Join(t.TempDir(), "mem")
	os.WriteFile(filepath.Join(env.ClaudeDir, "settings.json"), []byte(`{"autoMemoryDirectory": "`+filepath.ToSlash(custom)+`"}`), 0o644)
	store, _ = env.Open(project)
	if store.Dir != custom {
		t.Errorf("autoMemoryDirectory: Dir = %s, want %s", store.Dir, custom)
	}
}

func TestSaveWritesClaudeFormat(t *testing.T) {
	s := testStore(t)
	mustSave(t, s, SaveRequest{
		Name:        "prefers-pnpm",
		Description: "Package manager: always pnpm, never npm",
		Type:        "feedback",
		Body:        "Use pnpm in every project.\n\n**Why:** the lockfiles are pnpm.",
		Source:      "codex",
	})
	got := readFile(t, filepath.Join(s.Dir, "prefers-pnpm.md"))
	want := `---
name: prefers-pnpm
description: "Package manager: always pnpm, never npm"
metadata:
  type: feedback
  source: codex
  modified: 2026-01-02T03:04:05.000Z
---

Use pnpm in every project.

**Why:** the lockfiles are pnpm.
`
	if got != want {
		t.Errorf("file:\n%s\nwant:\n%s", got, want)
	}
	index := readFile(t, filepath.Join(s.Dir, IndexFile))
	if index != "- [Prefers pnpm](prefers-pnpm.md): Package manager: always pnpm, never npm\n" {
		t.Errorf("index: %q", index)
	}
	m, err := s.Get("prefers-pnpm.md")
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "Package manager: always pnpm, never npm" || m.Type != "feedback" || m.Source != "codex" {
		t.Errorf("parsed back wrong: %+v", m)
	}
}

// A file written by Claude Code has fields crossmem does not know. An update
// must keep them.
func TestOverwriteKeepsUnknownFrontmatter(t *testing.T) {
	s := testStore(t)
	os.MkdirAll(s.Dir, 0o755)
	original := `---
name: no-gui-launches
description: Never open GUI windows while testing
metadata:
  node_type: memory
  type: feedback
  originSessionId: 8ca884fe-aaaa
  modified: 2025-10-01T11:14:09.647Z
---

Use headless modes only.
`
	os.WriteFile(filepath.Join(s.Dir, "no-gui-launches.md"), []byte(original), 0o644)
	os.WriteFile(filepath.Join(s.Dir, IndexFile), []byte("- [No GUI launches](no-gui-launches.md) : headless only\n- [Other](other.md): x\n"), 0o644)

	req := SaveRequest{Name: "no-gui-launches", Description: "Never open GUI windows, on any machine", Type: "feedback", Body: "Use headless modes only, also on the VPS."}
	var exists *ExistsError
	if _, err := s.Save(req); !errors.As(err, &exists) {
		t.Fatalf("want ExistsError, got %v", err)
	}
	req.Overwrite = true
	mustSave(t, s, req)

	got := readFile(t, filepath.Join(s.Dir, "no-gui-launches.md"))
	for _, want := range []string{
		"  node_type: memory\n",
		"  originSessionId: 8ca884fe-aaaa\n",
		"description: Never open GUI windows, on any machine\n",
		"  modified: 2026-01-02T03:04:05.000Z\n",
		"also on the VPS.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "modified:") != 1 {
		t.Errorf("modified written twice:\n%s", got)
	}
	index := readFile(t, filepath.Join(s.Dir, IndexFile))
	want := "- [No GUI launches](no-gui-launches.md): Never open GUI windows, on any machine\n- [Other](other.md): x\n"
	if index != want {
		t.Errorf("index:\n%s\nwant:\n%s", index, want)
	}
}

func TestSimilarMemoryIsNotSavedTwice(t *testing.T) {
	s := testStore(t)
	mustSave(t, s, SaveRequest{
		Name:        "oss-commit-email",
		Description: "Personal open-source commits use the private Gmail address, never the work email",
		Type:        "feedback",
		Body:        "For personal open-source contributions, author commits with the private Gmail address. The global git config has the work email, which must not leak into public history.",
	})
	mustSave(t, s, SaveRequest{
		Name:        "vps-no-port-forwarding",
		Description: "The VPS has SSH port forwarding disabled",
		Type:        "reference",
		Body:        "Use the command channel instead of tunnels when talking to the server.",
	})

	reworded := SaveRequest{
		Name:        "git-email-for-oss",
		Description: "Open-source commits use the private Gmail address, not the work email",
		Type:        "feedback",
		Body:        "Author personal open-source commits with the private Gmail address. The work email in the global git config must not leak into public history.",
	}
	var similar *SimilarError
	if _, err := s.Save(reworded); !errors.As(err, &similar) {
		t.Fatalf("want SimilarError, got %v", err)
	}
	if len(similar.Matches) != 1 || similar.Matches[0].Name != "oss-commit-email" {
		t.Errorf("matches: %+v", similar.Matches)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "git-email-for-oss.md")); err == nil {
		t.Error("the duplicate was written")
	}

	reworded.Distinct = true
	mustSave(t, s, reworded)

	report, err := s.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Duplicates) != 1 || report.Duplicates[0].A != "git-email-for-oss" || report.Duplicates[0].B != "oss-commit-email" {
		t.Errorf("doctor duplicates: %+v", report.Duplicates)
	}
}

func TestForgetMovesToTrash(t *testing.T) {
	s := testStore(t)
	mustSave(t, s, SaveRequest{Name: "keep-me", Description: "Stays in memory", Type: "user", Body: "A fact that stays."})
	mustSave(t, s, SaveRequest{Name: "drop-me", Description: "Wrong and outdated", Type: "project", Body: "Something that turned out to be false."})

	trash, err := s.Forget("drop-me")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, trash), "turned out to be false") {
		t.Error("trash file does not hold the memory")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "drop-me.md")); err == nil {
		t.Error("file still in the memory folder")
	}
	if index := readFile(t, filepath.Join(s.Dir, IndexFile)); index != "- [Keep me](keep-me.md): Stays in memory\n" {
		t.Errorf("index: %q", index)
	}
	if _, err := s.Forget("drop-me"); err == nil {
		t.Error("forgetting twice should fail")
	}
}

func TestDoctorFindsAndFixesIndex(t *testing.T) {
	s := testStore(t)
	mustSave(t, s, SaveRequest{Name: "listed", Description: "In the index", Type: "user", Body: "Alpha."})
	os.WriteFile(filepath.Join(s.Dir, "orphan.md"), []byte("---\nname: orphan\ndescription: Written but never indexed\n---\n\nBeta gamma.\n"), 0o644)
	os.WriteFile(filepath.Join(s.Dir, "bare.md"), []byte("# A note\n\nNo frontmatter here.\n"), 0o644)
	index := readFile(t, filepath.Join(s.Dir, IndexFile))
	os.WriteFile(filepath.Join(s.Dir, IndexFile), []byte("# Memory\n\n"+index+"- [Gone](gone.md): deleted long ago\n"), 0o644)

	report, err := s.Check()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(report.Orphans, ",") != "bare,orphan" || strings.Join(report.Dead, ",") != "gone.md" || strings.Join(report.NoFrontmatter, ",") != "bare" {
		t.Errorf("report: %+v", report)
	}

	added, removed, full, err := s.FixIndex()
	if err != nil || added != 2 || removed != 1 || full {
		t.Fatalf("FixIndex = %d, %d, %v, %v", added, removed, full, err)
	}
	want := "# Memory\n\n- [Listed](listed.md): In the index\n- [Bare](bare.md): A note\n- [Orphan](orphan.md): Written but never indexed\n"
	if got := readFile(t, filepath.Join(s.Dir, IndexFile)); got != want {
		t.Errorf("index:\n%s\nwant:\n%s", got, want)
	}
	if report, _ := s.Check(); len(report.Orphans)+len(report.Dead) != 0 {
		t.Errorf("still broken: %+v", report)
	}
}

func TestSearchRanksNameAndAllWordsFirst(t *testing.T) {
	s := testStore(t)
	mustSave(t, s, SaveRequest{Name: "deploy-steps", Description: "How the staging deploy works", Type: "project", Body: "Run the pipeline, then check the dashboard."})
	mustSave(t, s, SaveRequest{Name: "editor-setup", Description: "Editor preferences", Type: "user", Body: "Tabs. Mentions deploy once, deploy twice, deploy three times."})
	mustSave(t, s, SaveRequest{Name: "unrelated", Description: "Coffee order", Type: "user", Body: "Flat white."})

	hits, err := s.Search("staging deploy", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Memory.Name != "deploy-steps" || hits[1].Memory.Name != "editor-setup" {
		t.Errorf("hits: %+v", hits)
	}
	if hits[1].Snippet == "" {
		t.Error("no snippet for a body match")
	}
}

func TestIndexIsCutLikeClaudeCode(t *testing.T) {
	s := testStore(t)
	os.MkdirAll(s.Dir, 0o755)
	var b strings.Builder
	for i := 0; i < 250; i++ {
		b.WriteString("- [Entry](entry.md): line\n")
	}
	os.WriteFile(filepath.Join(s.Dir, IndexFile), []byte(b.String()), 0o644)
	text, truncated, err := s.Index()
	if err != nil || !truncated || strings.Count(text, "\n") != IndexMaxLines {
		t.Errorf("lines = %d, truncated = %v, err = %v", strings.Count(text, "\n"), truncated, err)
	}
	context, _ := s.SessionContext()
	if !strings.Contains(context, "memory_search") || !strings.Contains(context, s.Dir) {
		t.Error("context does not explain the cut or name the folder")
	}
}

func TestRejectsBadInput(t *testing.T) {
	s := testStore(t)
	base := SaveRequest{Name: "valid-name", Description: "A description", Type: "user", Body: "A body."}
	cases := map[string]func(*SaveRequest){
		"name":        func(r *SaveRequest) { r.Name = "../escape" },
		"index name":  func(r *SaveRequest) { r.Name = "MEMORY" },
		"type":        func(r *SaveRequest) { r.Type = "note" },
		"description": func(r *SaveRequest) { r.Description = " " },
		"body":        func(r *SaveRequest) { r.Body = "" },
		"secret":      func(r *SaveRequest) { r.Body = "token is ghp_" + strings.Repeat("a1B2", 9) },
		"private key": func(r *SaveRequest) { r.Body = "-----BEGIN OPENSSH PRIVATE KEY-----" },
	}
	for name, mutate := range cases {
		req := base
		mutate(&req)
		if _, err := s.Save(req); err == nil {
			t.Errorf("%s: saved, want an error", name)
		}
	}
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
		t.Errorf("rejected saves left files behind: %v", entries)
	}
}

func TestParsesHandWrittenFrontmatter(t *testing.T) {
	data := "---\r\nname: x\r\ndescription: >\r\n  folded over\r\n  two lines\r\ntype: reference\r\n---\r\nBody.\r\n"
	m := parse("x", "x.md", []byte(data))
	if m.Description != "folded over two lines" || m.Type != "reference" || m.Body != "Body." {
		t.Errorf("parsed: %+v", m)
	}
	quoted := parse("y", "y.md", []byte("---\ndescription: 'it''s quoted'\n---\ntext"))
	if quoted.Description != "it's quoted" {
		t.Errorf("single quotes: %q", quoted.Description)
	}
}

// Claude Code groups related memories on one index line and writes hooks by
// hand. Edits must not flatten that.
func TestGroupedIndexLinesSurvive(t *testing.T) {
	s := testStore(t)
	for _, name := range []string{"ota-publish", "ota-verify", "ota-rollback", "solo"} {
		mustSave(t, s, SaveRequest{Name: name, Description: "About " + name, Type: "project", Body: "Details for " + name + ".", Distinct: true})
	}
	index := "- OTA gotchas: [Publish](ota-publish.md), [Verify](ota-verify.md), [Rollback](./ota-rollback.md)\n" +
		"- [Solo](solo.md): a short hook written by hand\n" +
		"- [Design doc](../outside.md): lives outside the folder\n"
	os.WriteFile(filepath.Join(s.Dir, IndexFile), []byte(index), 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(s.Dir), "outside.md"), []byte("doc"), 0o644)

	report, err := s.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Orphans)+len(report.Dead) != 0 {
		t.Errorf("grouped and outside links misread: %+v", report)
	}

	// Same description: the hand-written hook stays. New description: it is replaced.
	mustSave(t, s, SaveRequest{Name: "solo", Description: "About solo", Type: "project", Body: "New body text for solo.", Overwrite: true})
	mustSave(t, s, SaveRequest{Name: "ota-verify", Description: "Changed description", Type: "project", Body: "New body text for verify.", Overwrite: true})
	if got := readFile(t, filepath.Join(s.Dir, IndexFile)); got != index {
		t.Errorf("index changed:\n%s", got)
	}
	mustSave(t, s, SaveRequest{Name: "solo", Description: "Solo, now different", Type: "project", Body: "New body text for solo.", Overwrite: true})
	if got := readFile(t, filepath.Join(s.Dir, IndexFile)); !strings.Contains(got, "- [Solo](solo.md): Solo, now different\n") {
		t.Errorf("hook not updated:\n%s", got)
	}

	if _, err := s.Forget("ota-verify"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Forget("ota-rollback"); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, filepath.Join(s.Dir, IndexFile))
	if !strings.HasPrefix(got, "- OTA gotchas: [Publish](ota-publish.md)\n") || !strings.Contains(got, "../outside.md") {
		t.Errorf("after forget:\n%s", got)
	}
}

func TestFixDoesNotOverfillTheIndex(t *testing.T) {
	s := testStore(t)
	os.MkdirAll(s.Dir, 0o755)
	var index strings.Builder
	for i := 0; i < IndexMaxLines-1; i++ {
		index.WriteString("- note\n")
	}
	os.WriteFile(filepath.Join(s.Dir, IndexFile), []byte(index.String()), 0o644)
	for _, name := range []string{"aa", "bb", "cc"} {
		os.WriteFile(filepath.Join(s.Dir, name+".md"), []byte("---\ndescription: about "+name+"\n---\n\ntext\n"), 0o644)
	}
	added, _, full, err := s.FixIndex()
	if err != nil || added != 1 || !full {
		t.Fatalf("FixIndex: added %d, full %v, err %v", added, full, err)
	}
	if lines := strings.Count(readFile(t, filepath.Join(s.Dir, IndexFile)), "\n"); lines != IndexMaxLines {
		t.Errorf("index has %d lines", lines)
	}
}
