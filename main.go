// crossmem gives Claude Code and Codex one shared memory.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/yagcioglutoprak/crossmem/internal/codex"
	"github.com/yagcioglutoprak/crossmem/internal/mcp"
	"github.com/yagcioglutoprak/crossmem/internal/memory"
)

// version is set by the release build. A plain "go install" has no such flag,
// so the module version recorded in the binary is used instead.
var version = func() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}()

const usage = `crossmem gives Claude Code and Codex one shared memory.

Usage:
  crossmem init [--dry-run] [--approve] [--no-agents-md]   connect Codex to Claude Code's memory
  crossmem uninstall [--dry-run]                           remove everything init added
  crossmem status                                          show what is connected

  crossmem list [--all]                                    list memories of this project
  crossmem show NAME                                       print one memory
  crossmem search [--all] WORDS...                         search memories
  crossmem save --name N --type T --description D [--body TEXT]
                                                          save a memory (body from stdin when not given)
  crossmem forget NAME                                     move a memory to the trash
  crossmem doctor [--fix] [--all]                          check the index and look for duplicates

  crossmem hook codex                                      session hook, called by Codex
  crossmem mcp                                             MCP server, started by Codex

Every project command takes -C DIR to act on another directory.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type app struct {
	env    memory.Env
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}
	env, err := memory.DefaultEnv()
	if err != nil {
		fmt.Fprintln(stderr, "crossmem:", err)
		return 1
	}
	a := &app{env: env, stdin: stdin, stdout: stdout, stderr: stderr}
	commands := map[string]func([]string) error{
		"init":      a.cmdInit,
		"uninstall": a.cmdUninstall,
		"status":    a.cmdStatus,
		"list":      a.cmdList,
		"show":      a.cmdShow,
		"search":    a.cmdSearch,
		"save":      a.cmdSave,
		"forget":    a.cmdForget,
		"doctor":    a.cmdDoctor,
		"hook":      a.cmdHook,
		"mcp":       a.cmdMCP,
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, "crossmem", version)
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "crossmem: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err := cmd(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, "crossmem:", err)
		return 1
	}
	return 0
}

func (a *app) flags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("crossmem "+name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	dir := fs.String("C", "", "project directory (default: the current directory)")
	return fs, dir
}

func (a *app) store(dir string) (*memory.Store, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		dir = wd
	}
	return a.env.Open(dir)
}

func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return filepath.Join("~", rest)
	}
	return path
}

func codexHome(flagValue string) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex"), nil
}

// binaryPath is the path written into the Codex config. A package manager
// keeps a stable link on PATH and moves the real file on every upgrade, so the
// link is the one to store.
func binaryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if onPath, err := exec.LookPath("crossmem"); err == nil {
		if abs, err := filepath.Abs(onPath); err == nil && sameFile(abs, exe) {
			return abs, nil
		}
	}
	return exe, nil
}

func sameFile(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func (a *app) printChanges(res *codex.Result, dryRun bool) {
	width := 0
	for _, c := range res.Changes {
		width = max(width, len(tilde(c.Path)))
	}
	for _, c := range res.Changes {
		action := c.Action
		if dryRun && action != "unchanged" {
			action = "would be " + action
		}
		fmt.Fprintf(a.stdout, "  %-*s  %-18s %s\n", width, tilde(c.Path), action, c.What)
	}
}

func (a *app) cmdInit(args []string) error {
	fs, _ := a.flags("init")
	dryRun := fs.Bool("dry-run", false, "show what would change and change nothing")
	approve := fs.Bool("approve", false, "let Codex use the memory tools without asking each time")
	noAgents := fs.Bool("no-agents-md", false, "do not add the memory rules to AGENTS.md")
	bin := fs.String("bin", "", "path of the crossmem binary to put in the Codex config")
	homeFlag := fs.String("codex-home", "", "Codex home (default: $CODEX_HOME or ~/.codex)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, err := codexHome(*homeFlag)
	if err != nil {
		return err
	}
	if *bin == "" {
		if *bin, err = binaryPath(); err != nil {
			return err
		}
	}
	if strings.HasPrefix(*bin, os.TempDir()) {
		fmt.Fprintf(a.stderr, "warning: %s is in a temporary folder. Install crossmem first, or pass --bin.\n", *bin)
	}
	res, err := codex.Install(codex.Options{
		Home:      home,
		Bin:       *bin,
		Approve:   *approve,
		AgentsMD:  !*noAgents,
		DryRun:    *dryRun,
		BackupDir: filepath.Join(a.env.StateDir, "backups", a.env.Now().Format("20060102-150405")),
	})
	if err != nil {
		return err
	}
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" && !*dryRun {
		if err := a.env.RememberClaudeDir(dir); err != nil {
			return err
		}
	}
	a.printChanges(res, *dryRun)
	if res.BackedUp {
		fmt.Fprintf(a.stdout, "\nThe old files are in %s\n", tilde(filepath.Join(a.env.StateDir, "backups")))
	}
	for _, other := range res.OtherMemoryHooks {
		fmt.Fprintf(a.stdout, "\nAnother session hook also seems to load memory:\n  %s\nRemove it, or the index is loaded twice.\n", other)
	}
	if *dryRun {
		return nil
	}
	if st := codex.Inspect(home); !st.HookTrusted {
		fmt.Fprint(a.stdout, "\nDone. Codex can use the shared memory from its next session.\n\nOptional: run /hooks in Codex once and trust the crossmem hook. Then the memory\nindex is in the context from the first message, without a tool call.\n")
	} else {
		fmt.Fprint(a.stdout, "\nDone. Codex loads the shared memory at the start of every session.\n")
	}
	return nil
}

func (a *app) cmdUninstall(args []string) error {
	fs, _ := a.flags("uninstall")
	dryRun := fs.Bool("dry-run", false, "show what would change and change nothing")
	homeFlag := fs.String("codex-home", "", "Codex home (default: $CODEX_HOME or ~/.codex)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, err := codexHome(*homeFlag)
	if err != nil {
		return err
	}
	res, err := codex.Uninstall(codex.Options{
		Home:      home,
		DryRun:    *dryRun,
		BackupDir: filepath.Join(a.env.StateDir, "backups", a.env.Now().Format("20060102-150405")),
	})
	if err != nil {
		return err
	}
	a.printChanges(res, *dryRun)
	fmt.Fprintln(a.stdout, "\nYour memories are not touched. They stay in Claude Code's memory folders.")
	return nil
}

func (a *app) cmdStatus(args []string) error {
	fs, dir := a.flags("status")
	homeFlag := fs.String("codex-home", "", "Codex home (default: $CODEX_HOME or ~/.codex)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := a.store(*dir)
	if err != nil {
		return err
	}
	all, err := store.List()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "crossmem %s\n\n", version)
	fmt.Fprintf(a.stdout, "Project  %s\n", tilde(store.Root))
	fmt.Fprintf(a.stdout, "Memory   %s (%d memories)\n\n", tilde(store.Dir), len(all))

	home, err := codexHome(*homeFlag)
	if err != nil {
		return err
	}
	st := codex.Inspect(home)
	if !st.Exists {
		fmt.Fprintf(a.stdout, "Codex    not found at %s\n", tilde(home))
		return nil
	}
	fmt.Fprintf(a.stdout, "Codex    %s\n", tilde(home))
	mark := func(ok bool, yes, no string) string {
		if ok {
			return yes
		}
		return no
	}
	hook := "missing, run: crossmem init"
	switch {
	case st.HookFile != "" && st.HookTrusted:
		hook = "installed and trusted"
	case st.HookFile != "":
		hook = "installed, not trusted yet: run /hooks in Codex"
	}
	fmt.Fprintf(a.stdout, "  session hook   %s\n", hook)
	fmt.Fprintf(a.stdout, "  MCP server     %s\n", mark(st.MCP, "installed", "missing, run: crossmem init"))
	fmt.Fprintf(a.stdout, "  AGENTS.md      %s\n", mark(st.AgentsMD, "memory rules installed", "no memory rules"))
	for _, command := range []string{st.HookCommand, st.MCPCommand} {
		if program := strings.Trim(strings.TrimSuffix(command, " hook codex"), `'"`); program != "" {
			if _, err := os.Stat(program); err != nil {
				fmt.Fprintf(a.stdout, "\nThe Codex config points at %s, which does not exist. Run crossmem init again.\n", program)
				break
			}
		}
	}
	for _, other := range st.OtherMemoryHooks {
		fmt.Fprintf(a.stdout, "\nAnother session hook also seems to load memory:\n  %s\n", other)
	}
	return nil
}

func (a *app) stores(dir string, all bool) ([]*memory.Store, error) {
	if all {
		return a.env.Stores()
	}
	store, err := a.store(dir)
	if err != nil {
		return nil, err
	}
	return []*memory.Store{store}, nil
}

func (a *app) cmdList(args []string) error {
	fs, dir := a.flags("list")
	all := fs.Bool("all", false, "list the memories of every project")
	if err := fs.Parse(args); err != nil {
		return err
	}
	stores, err := a.stores(*dir, *all)
	if err != nil {
		return err
	}
	for _, store := range stores {
		memories, err := store.List()
		if err != nil {
			return err
		}
		if *all {
			if len(memories) == 0 {
				continue
			}
			fmt.Fprintf(a.stdout, "%s\n", store.Label())
		}
		if len(memories) == 0 {
			fmt.Fprintf(a.stdout, "No memories in %s\n", tilde(store.Dir))
		}
		for _, m := range memories {
			fmt.Fprintf(a.stdout, "  %-34s %-10s %s\n", m.Name, m.Type, clip(m.Description, 90))
		}
	}
	return nil
}

func clip(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	return text
}

func (a *app) cmdShow(args []string) error {
	fs, dir := a.flags("show")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: crossmem show NAME")
	}
	store, err := a.store(*dir)
	if err != nil {
		return err
	}
	m, err := store.Get(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Fprint(a.stdout, mcp.FormatMemory(m))
	return nil
}

func (a *app) cmdSearch(args []string) error {
	fs, dir := a.flags("search")
	all := fs.Bool("all", false, "search the memories of every project")
	if err := fs.Parse(args); err != nil {
		return err
	}
	query := strings.Join(fs.Args(), " ")
	if query == "" {
		return errors.New("usage: crossmem search [--all] WORDS...")
	}
	stores, err := a.stores(*dir, *all)
	if err != nil {
		return err
	}
	var hits []memory.Hit
	for _, store := range stores {
		found, err := store.Search(query, 0)
		if err != nil {
			return err
		}
		hits = append(hits, found...)
	}
	memory.SortHits(hits)
	if len(hits) > 20 {
		hits = hits[:20]
	}
	if len(hits) == 0 {
		fmt.Fprintf(a.stdout, "No memory matches %q.\n", query)
		return nil
	}
	fmt.Fprint(a.stdout, mcp.FormatHits(hits, *all))
	return nil
}

func (a *app) cmdSave(args []string) error {
	fs, dir := a.flags("save")
	var req memory.SaveRequest
	fs.StringVar(&req.Name, "name", "", "short kebab-case name")
	fs.StringVar(&req.Type, "type", "", "user, feedback, project or reference")
	fs.StringVar(&req.Description, "description", "", "one line that says what the memory is about")
	fs.StringVar(&req.Title, "title", "", "title in the index (default: made from the name)")
	fs.StringVar(&req.Body, "body", "", "the fact (default: read from stdin)")
	fs.StringVar(&req.Source, "source", "cli", "who saves it")
	fs.BoolVar(&req.Overwrite, "overwrite", false, "replace the memory that has this name")
	fs.BoolVar(&req.Distinct, "distinct", false, "save even though similar memories exist")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if req.Body == "" {
		data, err := io.ReadAll(a.stdin)
		if err != nil {
			return err
		}
		req.Body = string(data)
	}
	store, err := a.store(*dir)
	if err != nil {
		return err
	}
	res, err := store.Save(req)
	var exists *memory.ExistsError
	var similar *memory.SimilarError
	switch {
	case errors.As(err, &exists):
		return fmt.Errorf("%w. Pass --overwrite to replace it", err)
	case errors.As(err, &similar):
		return fmt.Errorf("%w. Update one of them, or pass --distinct if this is a different fact", err)
	case err != nil:
		return err
	}
	fmt.Fprintf(a.stdout, "Saved %s\n", tilde(res.Path))
	return nil
}

func (a *app) cmdForget(args []string) error {
	fs, dir := a.flags("forget")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: crossmem forget NAME")
	}
	store, err := a.store(*dir)
	if err != nil {
		return err
	}
	trash, err := store.Forget(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Moved to %s\n", tilde(trash))
	return nil
}

func (a *app) cmdDoctor(args []string) error {
	fs, dir := a.flags("doctor")
	fix := fs.Bool("fix", false, "repair MEMORY.md: add missing lines, remove dead ones")
	all := fs.Bool("all", false, "check every project")
	if err := fs.Parse(args); err != nil {
		return err
	}
	stores, err := a.stores(*dir, *all)
	if err != nil {
		return err
	}
	for _, store := range stores {
		if *fix {
			added, removed, full, err := store.FixIndex()
			if err != nil {
				return err
			}
			if added+removed > 0 {
				fmt.Fprintf(a.stdout, "%s\n  fixed MEMORY.md: %d lines added, %d links removed\n", tilde(store.Dir), added, removed)
			}
			if full {
				fmt.Fprintf(a.stdout, "%s\n  MEMORY.md is full, the other memories are found by search only\n", tilde(store.Dir))
			}
		}
		report, err := store.Check()
		if err != nil {
			return err
		}
		if *all && report.Memories == 0 && report.IndexLines == 0 {
			continue
		}
		a.printReport(report)
	}
	return nil
}

func (a *app) printReport(r *memory.Report) {
	fmt.Fprintf(a.stdout, "%s\n  %d memories, MEMORY.md has %d lines (%.1f KB)\n", tilde(r.Dir), r.Memories, r.IndexLines, float64(r.IndexBytes)/1000)
	if r.Healthy() {
		fmt.Fprintln(a.stdout, "  ok")
		return
	}
	list := func(label string, names []string) {
		if len(names) == 0 {
			return
		}
		shown, more := names, ""
		if len(names) > 8 {
			shown, more = names[:8], fmt.Sprintf(" and %d more", len(names)-8)
		}
		fmt.Fprintf(a.stdout, "  %s (%d): %s%s\n", label, len(names), strings.Join(shown, ", "), more)
	}
	list("not in MEMORY.md, found by search only", r.Orphans)
	list("MEMORY.md links to missing files", r.Dead)
	list("no frontmatter", r.NoFrontmatter)
	if r.OverLimit() {
		fmt.Fprintf(a.stdout, "  MEMORY.md is over what Claude Code loads (%d lines or %d KB): the end is cut off\n", memory.IndexMaxLines, memory.IndexMaxBytes/1000)
	}
	if len(r.Duplicates) > 0 {
		fmt.Fprintf(a.stdout, "  possible duplicates (%d):\n", len(r.Duplicates))
		for _, pair := range r.Duplicates {
			fmt.Fprintf(a.stdout, "    %s ~ %s (%d%%)\n", pair.A, pair.B, int(pair.Score*100+0.5))
		}
	}
}

// cmdHook answers Codex's SessionStart hook. It never fails the session: on
// any problem it prints nothing and Codex starts without memory.
func (a *app) cmdHook(args []string) error {
	if len(args) != 1 || args[0] != "codex" {
		return errors.New("usage: crossmem hook codex")
	}
	var payload struct {
		CWD string `json:"cwd"`
	}
	if data, err := io.ReadAll(a.stdin); err == nil {
		_ = json.Unmarshal(data, &payload)
	}
	store, err := a.store(payload.CWD)
	if err != nil {
		fmt.Fprintln(a.stderr, "crossmem:", err)
		return nil
	}
	context, err := store.SessionContext()
	if err != nil {
		fmt.Fprintln(a.stderr, "crossmem:", err)
		return nil
	}
	enc := json.NewEncoder(a.stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": context,
		},
	})
}

func (a *app) cmdMCP(args []string) error {
	server := &mcp.Server{Env: a.env, Version: version}
	return server.Serve(a.stdin, a.stdout)
}
