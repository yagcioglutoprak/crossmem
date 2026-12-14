// Package memory reads and writes Claude Code's auto memory folders.
package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yagcioglutoprak/crossmem/internal/fsx"
)

const (
	IndexFile = "MEMORY.md"

	// Claude Code loads only this much of MEMORY.md at session start.
	IndexMaxLines = 200
	IndexMaxBytes = 25_000

	maxBodyBytes       = 20_000
	maxDescriptionSize = 300
)

var Types = []string{"user", "feedback", "project", "reference"}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,63}$`)

// Env says where Claude Code keeps its data and where crossmem keeps its own.
type Env struct {
	ClaudeDir string
	StateDir  string
	Now       func() time.Time
}

type stateConfig struct {
	ClaudeDir string `json:"claude_dir,omitempty"`
}

func DefaultEnv() (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Env{}, err
	}
	state := os.Getenv("CROSSMEM_HOME")
	if state == "" {
		state = filepath.Join(home, ".crossmem")
	}
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		// Codex starts hooks and MCP servers with a reduced environment, so a
		// custom Claude directory is remembered at init time.
		claude = readStateConfig(state).ClaudeDir
	}
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	return Env{ClaudeDir: claude, StateDir: state, Now: time.Now}, nil
}

func readStateConfig(state string) stateConfig {
	var c stateConfig
	data, err := os.ReadFile(filepath.Join(state, "config.json"))
	if err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

// RememberClaudeDir stores a non-default Claude directory for later runs.
func (e Env) RememberClaudeDir(dir string) error {
	if err := os.MkdirAll(e.StateDir, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(stateConfig{ClaudeDir: dir}, "", "  ")
	return os.WriteFile(filepath.Join(e.StateDir, "config.json"), append(data, '\n'), 0o600)
}

// Slug names a project directory the way Claude Code does: every character
// that is not an ASCII letter or digit becomes "-". Characters outside the
// basic plane count twice, because Claude Code replaces UTF-16 units.
func Slug(path string) string {
	var b strings.Builder
	for _, r := range path {
		switch {
		case r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ProjectRoot returns the directory whose memory Claude Code uses for cwd:
// the main checkout of the enclosing git repository, or cwd when there is none.
func ProjectRoot(cwd string) string {
	for dir := cwd; ; {
		if root, ok := gitRoot(dir); ok {
			return root
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}

func gitRoot(dir string) (string, bool) {
	dotgit := filepath.Join(dir, ".git")
	info, err := os.Lstat(dotgit)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		return dir, true
	}
	// A linked worktree has a .git file. Its commondir points at the main
	// checkout, which is where all worktrees share one memory folder.
	data, err := os.ReadFile(dotgit)
	if err != nil {
		return dir, true
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return dir, true
	}
	gitdir = strings.TrimSpace(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	common, err := os.ReadFile(filepath.Join(gitdir, "commondir"))
	if err != nil {
		return dir, true
	}
	c := strings.TrimSpace(string(common))
	if !filepath.IsAbs(c) {
		c = filepath.Join(gitdir, c)
	}
	c = filepath.Clean(c)
	if filepath.Base(c) == ".git" {
		return filepath.Dir(c), true
	}
	return dir, true
}

// Store is one memory folder.
type Store struct {
	Root string // project directory, empty when opened by folder
	Dir  string
	env  Env
}

// Open finds the memory folder Claude Code uses when started in cwd.
func (e Env) Open(cwd string) (*Store, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	resolved := abs
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		resolved = r
	}
	root := ProjectRoot(resolved)
	if dir := e.autoMemoryDir(); dir != "" {
		return &Store{Root: root, Dir: dir, env: e}, nil
	}
	dir := e.projectDir(root)
	if abs != resolved && !isDir(dir) {
		if altRoot := ProjectRoot(abs); isDir(e.projectDir(altRoot)) {
			root, dir = altRoot, e.projectDir(altRoot)
		}
	}
	return &Store{Root: root, Dir: dir, env: e}, nil
}

func (e Env) projectDir(root string) string {
	return filepath.Join(e.ClaudeDir, "projects", Slug(root), "memory")
}

func (e Env) autoMemoryDir() string {
	data, err := os.ReadFile(filepath.Join(e.ClaudeDir, "settings.json"))
	if err != nil {
		return ""
	}
	var s struct {
		Dir string `json:"autoMemoryDirectory"`
	}
	if json.Unmarshal(data, &s) != nil || s.Dir == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(s.Dir, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, rest)
	}
	if !filepath.IsAbs(s.Dir) {
		return ""
	}
	return s.Dir
}

// Stores lists every project memory folder that exists.
func (e Env) Stores() ([]*Store, error) {
	entries, err := os.ReadDir(filepath.Join(e.ClaudeDir, "projects"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stores []*Store
	for _, entry := range entries {
		dir := filepath.Join(e.ClaudeDir, "projects", entry.Name(), "memory")
		if isDir(dir) {
			stores = append(stores, &Store{Dir: dir, env: e})
		}
	}
	return stores, nil
}

// Label is a short name for the store in listings.
func (s *Store) Label() string {
	if s.Root != "" {
		return s.Root
	}
	return filepath.Base(filepath.Dir(s.Dir))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// List returns every memory in the folder, sorted by name.
func (s *Store) List() ([]*Memory, error) {
	var out []*Memory
	err := filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == s.Dir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != s.Dir && strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".md") {
			return nil
		}
		rel, _ := filepath.Rel(s.Dir, path)
		rel = filepath.ToSlash(rel)
		if rel == IndexFile {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out = append(out, parse(strings.TrimSuffix(rel, filepath.Ext(rel)), path, data))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Get finds a memory by file name, with or without ".md", or by the name in
// its frontmatter.
func (s *Store) Get(name string) (*Memory, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	want := strings.TrimSuffix(strings.TrimSpace(name), ".md")
	for _, m := range all {
		if m.Name == want {
			return m, nil
		}
	}
	for _, m := range all {
		if m.FrontName == want {
			return m, nil
		}
	}
	return nil, fmt.Errorf("no memory named %q in %s", want, s.Dir)
}

// Index returns the part of MEMORY.md that Claude Code loads, and whether
// the file was cut to fit the limits.
func (s *Store) Index() (text string, truncated bool, err error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, IndexFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	text = string(data)
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > IndexMaxLines {
		lines, truncated = lines[:IndexMaxLines], true
		text = strings.Join(lines, "")
	}
	if len(text) > IndexMaxBytes {
		text, truncated = text[:IndexMaxBytes], true
		if i := strings.LastIndexByte(text, '\n'); i >= 0 {
			text = text[:i+1]
		}
	}
	return text, truncated, nil
}

func writeAtomic(path string, data []byte, mode fs.FileMode) error {
	return fsx.WriteAtomic(path, data, mode)
}
