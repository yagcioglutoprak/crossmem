package memory

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

type SaveRequest struct {
	Name        string
	Title       string
	Description string
	Type        string
	Body        string
	Source      string
	Overwrite   bool
	Distinct    bool
}

type SaveResult struct {
	Path    string
	Created bool
}

// ExistsError says a memory with this name is already saved.
type ExistsError struct{ Memory *Memory }

func (e *ExistsError) Error() string {
	return fmt.Sprintf("a memory named %q already exists", e.Memory.Name)
}

// SimilarError says other memories already cover much of the same text.
type SimilarError struct{ Matches []Match }

func (e *SimilarError) Error() string {
	names := make([]string, len(e.Matches))
	for i, m := range e.Matches {
		names[i] = fmt.Sprintf("%s (%d%%)", m.Name, int(m.Score*100+0.5))
	}
	return "similar memories already exist: " + strings.Join(names, ", ")
}

var secretPatterns = []struct {
	what string
	re   *regexp.Regexp
}{
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"an AWS access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"a GitHub token", regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}\b|\bgithub_pat_[A-Za-z0-9_]{30,}\b`)},
	{"an API key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{24,}\b`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`)},
	{"a JSON Web Token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
}

func findSecret(text string) string {
	for _, p := range secretPatterns {
		if p.re.MatchString(text) {
			return p.what
		}
	}
	return ""
}

func (r *SaveRequest) validate() error {
	r.Name = strings.TrimSuffix(strings.TrimSpace(r.Name), ".md")
	r.Description = strings.Join(strings.Fields(r.Description), " ")
	r.Body = strings.TrimSpace(r.Body)
	r.Type = strings.ToLower(strings.TrimSpace(r.Type))
	switch {
	case !nameRE.MatchString(r.Name):
		return fmt.Errorf("name %q is not valid: use 2 to 64 characters, lowercase letters, digits and hyphens", r.Name)
	case strings.EqualFold(r.Name, "memory"):
		return errors.New("the name \"memory\" is taken by the index file")
	case r.Description == "":
		return errors.New("description is empty: give one line that says what the memory is about")
	case len(r.Description) > maxDescriptionSize:
		return fmt.Errorf("description is %d characters, the limit is %d", len(r.Description), maxDescriptionSize)
	case r.Body == "":
		return errors.New("body is empty")
	case len(r.Body) > maxBodyBytes:
		return fmt.Errorf("body is %d bytes, the limit is %d: a memory holds one fact", len(r.Body), maxBodyBytes)
	}
	valid := false
	for _, t := range Types {
		valid = valid || t == r.Type
	}
	if !valid {
		return fmt.Errorf("type %q is not valid: use one of %s", r.Type, strings.Join(Types, ", "))
	}
	if what := findSecret(r.Description + "\n" + r.Body); what != "" {
		return fmt.Errorf("the text looks like it contains %s: memory files are plain text, so secrets are not saved", what)
	}
	return nil
}

// Save writes one memory file and its line in MEMORY.md.
func (s *Store) Save(req SaveRequest) (*SaveResult, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var existing *Memory
	for _, m := range all {
		if m.Name == req.Name {
			existing = m
		}
	}
	if existing != nil && !req.Overwrite {
		return nil, &ExistsError{Memory: existing}
	}
	if existing == nil && !req.Distinct {
		if matches := similarTo(all, req.Description, req.Body, ""); len(matches) > 0 {
			return nil, &SimilarError{Matches: matches}
		}
	}

	modified := s.env.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	var front []string
	if existing != nil && existing.HasFront {
		front = setFront(existing.front, "", "description", yamlScalar(req.Description))
		if hasTopKey(front, "type") {
			front = setFront(front, "", "type", req.Type)
		} else {
			front = setFront(front, "metadata", "type", req.Type)
		}
		front = setFront(front, "metadata", "modified", modified)
	} else {
		front = []string{
			"name: " + req.Name,
			"description: " + yamlScalar(req.Description),
			"metadata:",
			"  type: " + req.Type,
		}
		if req.Source != "" {
			front = append(front, "  source: "+yamlScalar(req.Source))
		}
		front = append(front, "  modified: "+modified)
	}

	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(s.Dir, req.Name+".md")
	if err := writeAtomic(path, render(front, req.Body), 0o600); err != nil {
		return nil, err
	}
	oldDescription := ""
	if existing != nil {
		oldDescription = existing.Description
	}
	if err := s.upsertIndex(req.Name+".md", req.Title, req.Description, oldDescription); err != nil {
		return nil, fmt.Errorf("saved %s but could not update %s: %w", path, IndexFile, err)
	}
	return &SaveResult{Path: path, Created: existing == nil}, nil
}

// Forget moves a memory to the trash folder and removes its index line.
func (s *Store) Forget(name string) (trashPath string, err error) {
	m, err := s.Get(name)
	if err != nil {
		return "", err
	}
	trashDir := filepath.Join(s.env.StateDir, "trash", filepath.Base(filepath.Dir(s.Dir)))
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return "", err
	}
	stamp := s.env.Now().UTC().Format("20060102T150405Z")
	trashPath = filepath.Join(trashDir, strings.ReplaceAll(m.Name, "/", "__")+"."+stamp+".md")
	if err := moveFile(m.Path, trashPath); err != nil {
		return "", err
	}
	if _, err := s.editIndex(func(target string) bool { return target == m.Name+".md" }); err != nil {
		return trashPath, err
	}
	return trashPath, nil
}

func moveFile(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	// The trash can be on another volume, where rename does not work.
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return os.Remove(from)
}

var indexLinkRE = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+\.md)\)`)

func indexLine(file, title, hook string) string {
	if len([]rune(hook)) > 150 {
		hook = strings.TrimSpace(string([]rune(hook)[:147])) + "..."
	}
	return fmt.Sprintf("- [%s](%s): %s", title, file, hook)
}

// titleFromName turns "no-gui-launches" into "No gui launches".
func titleFromName(name string) string {
	words := strings.FieldsFunc(filepath.Base(name), func(r rune) bool { return r == '-' || r == '_' })
	title := []rune(strings.Join(words, " "))
	if len(title) > 0 {
		title[0] = unicode.ToUpper(title[0])
	}
	return string(title)
}

func (s *Store) readIndexLines() ([]string, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, IndexFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	text := strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

func (s *Store) writeIndexLines(lines []string) error {
	return writeAtomic(filepath.Join(s.Dir, IndexFile), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// upsertIndex makes sure MEMORY.md lists file. An index is partly written by
// hand: Claude Code groups several links on one line and writes hooks that
// are shorter than the description. So an existing line is rewritten only
// when it holds this one link and the description really changed.
func (s *Store) upsertIndex(file, title, description, oldDescription string) error {
	lines, err := s.readIndexLines()
	if err != nil {
		return err
	}
	for i, line := range lines {
		matches := indexLinkRE.FindAllStringSubmatch(line, -1)
		for _, match := range matches {
			if linkTarget(match[2]) != file {
				continue
			}
			if len(matches) > 1 || (description == oldDescription && title == "") {
				return nil
			}
			if title == "" {
				title = match[1]
			}
			lines[i] = indexLine(file, title, description)
			return s.writeIndexLines(lines)
		}
	}
	if title == "" {
		title = titleFromName(strings.TrimSuffix(file, ".md"))
	}
	return s.writeIndexLines(append(lines, indexLine(file, title, description)))
}

func linkTarget(target string) string {
	return strings.TrimPrefix(target, "./")
}

// editIndex removes the links whose target drop() accepts. A line with one
// link goes away; a line that groups several links only loses that link.
func (s *Store) editIndex(drop func(target string) bool) (removed int, err error) {
	lines, err := s.readIndexLines()
	if err != nil || lines == nil {
		return 0, err
	}
	var out []string
	for _, line := range lines {
		spans := indexLinkRE.FindAllStringSubmatchIndex(line, -1)
		kept := 0
		for _, span := range spans {
			if !drop(linkTarget(line[span[4]:span[5]])) {
				kept++
			}
		}
		if kept == len(spans) {
			out = append(out, line)
			continue
		}
		removed += len(spans) - kept
		if kept == 0 {
			continue
		}
		for i := len(spans) - 1; i >= 0; i-- {
			span := spans[i]
			if !drop(linkTarget(line[span[4]:span[5]])) {
				continue
			}
			head, tail := line[:span[0]], line[span[1]:]
			switch {
			case strings.HasSuffix(head, ", "):
				head = strings.TrimSuffix(head, ", ")
			case strings.HasPrefix(tail, ", "):
				tail = strings.TrimPrefix(tail, ", ")
			}
			line = head + tail
		}
		out = append(out, line)
	}
	if removed == 0 {
		return 0, nil
	}
	return removed, s.writeIndexLines(out)
}
