package memory

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Report lists what is wrong in one memory folder.
type Report struct {
	Dir           string
	Memories      int
	IndexLines    int
	IndexBytes    int
	Orphans       []string // memory files with no line in MEMORY.md
	Dead          []string // MEMORY.md links to files that do not exist
	IndexFull     bool     // FixIndex could not add every orphan
	NoFrontmatter []string
	Duplicates    []Pair
}

func (r *Report) OverLimit() bool {
	return r.IndexLines > IndexMaxLines || r.IndexBytes > IndexMaxBytes
}

func (r *Report) Healthy() bool {
	return len(r.Orphans)+len(r.Dead)+len(r.NoFrontmatter)+len(r.Duplicates) == 0 && !r.OverLimit()
}

func (s *Store) Check() (*Report, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	lines, err := s.readIndexLines()
	if err != nil {
		return nil, err
	}
	r := &Report{Dir: s.Dir, Memories: len(all), IndexLines: len(lines)}
	if info, err := os.Stat(filepath.Join(s.Dir, IndexFile)); err == nil {
		r.IndexBytes = int(info.Size())
	}

	for _, m := range all {
		if !m.HasFront {
			r.NoFrontmatter = append(r.NoFrontmatter, m.Name)
		}
	}
	linked := map[string]bool{}
	for _, line := range lines {
		for _, match := range indexLinkRE.FindAllStringSubmatch(line, -1) {
			target := linkTarget(match[2])
			if strings.Contains(target, "://") {
				continue
			}
			linked[target] = true
			// A link may point at a document outside the memory folder.
			if _, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(target))); err != nil {
				r.Dead = append(r.Dead, target)
			}
		}
	}
	for _, m := range all {
		if !linked[m.Name+".md"] {
			r.Orphans = append(r.Orphans, m.Name)
		}
	}
	sort.Strings(r.Dead)
	r.Duplicates = duplicatePairs(all)
	return r, nil
}

// FixIndex removes links to files that are gone and adds a line for every
// memory the index does not list, as long as the index stays inside what
// Claude Code loads. On a big folder the index is kept short on purpose, and
// the rest is found by search. It never touches memory files themselves.
func (s *Store) FixIndex() (added, removed int, full bool, err error) {
	report, err := s.Check()
	if err != nil {
		return 0, 0, false, err
	}
	if len(report.Dead) > 0 {
		dead := map[string]bool{}
		for _, target := range report.Dead {
			dead[target] = true
		}
		if removed, err = s.editIndex(func(target string) bool { return dead[target] }); err != nil {
			return 0, 0, false, err
		}
	}
	lines, err := s.readIndexLines()
	if err != nil {
		return 0, removed, false, err
	}
	size := len(strings.Join(lines, "\n")) + 1
	for _, name := range report.Orphans {
		m, err := s.Get(name)
		if err != nil {
			return added, removed, full, err
		}
		hook := m.Description
		if hook == "" {
			hook = firstLine(m.Body)
		}
		line := indexLine(m.Name+".md", titleFromName(m.Name), hook)
		if len(lines)+1 > IndexMaxLines || size+len(line)+1 > IndexMaxBytes {
			full = true
			break
		}
		lines = append(lines, line)
		size += len(line) + 1
		added++
	}
	if added > 0 {
		err = s.writeIndexLines(lines)
	}
	return added, removed, full, err
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(line, "#")); line != "" {
			return line
		}
	}
	return ""
}
