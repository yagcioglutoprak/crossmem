package memory

import (
	"fmt"
	"strings"
)

// SessionContext is the text an agent gets at the start of a session: where
// the shared memory is, how to use it, and the index Claude Code would load.
func (s *Store) SessionContext() (string, error) {
	index, truncated, err := s.Index()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Shared memory (crossmem)\n\n")
	b.WriteString("You share long-term memory with Claude Code. Both agents read and write the same files.\n")
	fmt.Fprintf(&b, "Memory folder for this project: %s\n\n", s.Dir)
	if strings.TrimSpace(index) == "" {
		b.WriteString("Nothing is saved for this project yet. ")
		b.WriteString("Save with the memory_save tool when the user asks you to remember something, corrects how you work, or makes a decision that later sessions need.\n")
		return b.String(), nil
	}
	b.WriteString("- The index below has one line per memory. Read a memory with the memory_read tool, or open its file, when its line matters for the task.\n")
	b.WriteString("- A memory records what was true when it was written. If it names a file, branch or flag, check that it still exists.\n")
	b.WriteString("- Save with the memory_save tool when the user asks you to remember something, corrects how you work, or makes a decision that later sessions need. One fact per memory. Update an existing memory instead of adding a second one about the same thing.\n")
	b.WriteString("- Do not save secrets, or what the repository already records.\n\n")
	b.WriteString("## " + IndexFile + "\n\n")
	b.WriteString(index)
	if !strings.HasSuffix(index, "\n") {
		b.WriteString("\n")
	}
	if truncated {
		fmt.Fprintf(&b, "\n(The index is longer than this. Claude Code also loads only the first %d lines or %d KB. Use memory_search to find the rest.)\n", IndexMaxLines, IndexMaxBytes/1000)
	}
	return b.String(), nil
}
