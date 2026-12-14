// Package mcp serves the memory tools over the Model Context Protocol, on
// stdin and stdout. It speaks only the part of the protocol the tools need.
package mcp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yagcioglutoprak/crossmem/internal/memory"
)

const latestProtocol = "2025-06-18"

var knownProtocols = map[string]bool{"2024-11-05": true, "2025-03-26": true, "2025-06-18": true}

type Server struct {
	Env     memory.Env
	Version string

	source string
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers requests until the input closes. Messages are one JSON
// object per line.
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for {
		line, err := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			var req request
			if jsonErr := json.Unmarshal(line, &req); jsonErr != nil {
				if encErr := enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}); encErr != nil {
					return encErr
				}
			} else if resp := s.handle(req); resp != nil {
				if encErr := enc.Encode(resp); encErr != nil {
					return encErr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (s *Server) handle(req request) *response {
	if len(req.ID) == 0 {
		return nil // a notification gets no answer
	}
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
			ClientInfo      struct {
				Name string `json:"name"`
			} `json:"clientInfo"`
		}
		_ = json.Unmarshal(req.Params, &params)
		s.source = sourceFromClient(params.ClientInfo.Name)
		version := latestProtocol
		if knownProtocols[params.ProtocolVersion] {
			version = params.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "crossmem", "version": s.Version},
			"instructions":    "Long-term memory shared with Claude Code. Call memory_index at the start of a task if no memory index is in your context yet.",
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": toolList()}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{-32602, "invalid params"}
			return resp
		}
		text, err := s.call(params.Name, params.Arguments)
		if err != nil {
			text = err.Error()
		}
		resp.Result = map[string]any{
			"content": []any{map[string]any{"type": "text", "text": text}},
			"isError": err != nil,
		}
	default:
		resp.Error = &rpcError{-32601, "method not found: " + req.Method}
	}
	return resp
}

func sourceFromClient(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "codex"):
		return "codex"
	case strings.Contains(lower, "claude"):
		return "claude-code"
	case lower == "":
		return "mcp"
	}
	return lower
}

func cwdProperty() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "Absolute path of your current working directory. It selects the project whose memory is used.",
	}
}

func toolList() []any {
	tool := func(name, description string, readOnly bool, required []string, props map[string]any) map[string]any {
		props["cwd"] = cwdProperty()
		return map[string]any{
			"name":        name,
			"description": description,
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": props,
				"required":   append([]string{"cwd"}, required...),
			},
			"annotations": map[string]any{
				"readOnlyHint":    readOnly,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		}
	}
	str := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	flag := func(description string) map[string]any {
		return map[string]any{"type": "boolean", "description": description}
	}
	return []any{
		tool("memory_index",
			"Show this project's memory index: one line for each thing remembered about the user, the project and how to work here. The memory is shared with Claude Code. Call it at the start of a task when the index is not in your context yet.",
			true, nil, map[string]any{}),
		tool("memory_read",
			"Read one memory in full. Use the file name from the index, with or without .md.",
			true, []string{"name"}, map[string]any{
				"name": str("Name of the memory, for example no-gui-launches."),
			}),
		tool("memory_search",
			"Search memories by words. Searches this project, or every project when all_projects is true.",
			true, []string{"query"}, map[string]any{
				"query":        str("Words to look for."),
				"all_projects": flag("Search the memory of every project on this machine."),
			}),
		tool("memory_save",
			"Save one fact to the memory shared with Claude Code. Use it when the user asks you to remember something, corrects how you work, or makes a decision that later sessions need. One fact per memory. Do not save secrets, or what the repository already records. If a memory with this name or with similar text exists, nothing is saved and you are told which one: update that memory with overwrite=true instead of adding a second one.",
			false, []string{"name", "description", "type", "body"}, map[string]any{
				"name":        str("Short kebab-case name, for example prefers-pnpm. It becomes the file name."),
				"description": str("One line that says what the memory is about. It is shown in the index and decides whether the memory is read later."),
				"type": map[string]any{
					"type":        "string",
					"enum":        memory.Types,
					"description": "user: who the user is. feedback: how the user wants you to work. project: ongoing work, goals, decisions. reference: where to find something outside the project.",
				},
				"body":      str("The fact in Markdown. For feedback and project memories add a line starting with **Why:** and one starting with **How to apply:**. Write absolute dates."),
				"overwrite": flag("Replace the memory that already has this name."),
				"distinct":  flag("Save even though similar memories exist, because this is a different fact."),
			}),
		tool("memory_forget",
			"Remove a memory that is wrong or no longer true. The file is moved to a trash folder, not deleted.",
			false, []string{"name"}, map[string]any{
				"name": str("Name of the memory to remove."),
			}),
	}
}

type arguments struct {
	CWD         string `json:"cwd"`
	Name        string `json:"name"`
	Query       string `json:"query"`
	AllProjects bool   `json:"all_projects"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Body        string `json:"body"`
	Overwrite   bool   `json:"overwrite"`
	Distinct    bool   `json:"distinct"`
}

func (s *Server) open(cwd string) (*memory.Store, error) {
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, errors.New("cwd is missing: pass the absolute path of your working directory")
		}
		cwd = wd
	}
	if !filepath.IsAbs(cwd) {
		return nil, fmt.Errorf("cwd %q is not an absolute path", cwd)
	}
	return s.Env.Open(cwd)
}

func (s *Server) call(name string, raw json.RawMessage) (string, error) {
	var args arguments
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("invalid arguments: %w", err)
		}
	}
	store, err := s.open(args.CWD)
	if err != nil {
		return "", err
	}
	switch name {
	case "memory_index":
		return store.SessionContext()
	case "memory_read":
		m, err := store.Get(args.Name)
		if err != nil {
			return "", err
		}
		return FormatMemory(m), nil
	case "memory_search":
		return s.search(store, args)
	case "memory_save":
		return s.save(store, args)
	case "memory_forget":
		trash, err := store.Forget(args.Name)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Removed %s from memory. The file is kept at %s.", args.Name, trash), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// FormatMemory renders one memory for reading.
func FormatMemory(m *memory.Memory) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", m.Name)
	var meta []string
	if m.Type != "" {
		meta = append(meta, "type: "+m.Type)
	}
	if m.Modified != "" {
		meta = append(meta, "modified: "+m.Modified)
	}
	if m.Source != "" {
		meta = append(meta, "saved by: "+m.Source)
	}
	if len(meta) > 0 {
		b.WriteString(strings.Join(meta, ", ") + "\n")
	}
	if m.Description != "" {
		b.WriteString(m.Description + "\n")
	}
	b.WriteString("\n" + m.Body + "\n\nFile: " + m.Path + "\n")
	return b.String()
}

func (s *Server) search(store *memory.Store, args arguments) (string, error) {
	stores := []*memory.Store{store}
	if args.AllProjects {
		all, err := s.Env.Stores()
		if err != nil {
			return "", err
		}
		stores = all
	}
	var hits []memory.Hit
	for _, st := range stores {
		found, err := st.Search(args.Query, 0)
		if err != nil {
			return "", err
		}
		hits = append(hits, found...)
	}
	memory.SortHits(hits)
	if len(hits) > 10 {
		hits = hits[:10]
	}
	if len(hits) == 0 {
		return fmt.Sprintf("No memory matches %q.", args.Query), nil
	}
	return FormatHits(hits, args.AllProjects), nil
}

// FormatHits renders search results, with the file path when they come from
// more than one project.
func FormatHits(hits []memory.Hit, showPath bool) string {
	var b strings.Builder
	for _, hit := range hits {
		fmt.Fprintf(&b, "%s", hit.Memory.Name)
		if hit.Memory.Type != "" {
			fmt.Fprintf(&b, " [%s]", hit.Memory.Type)
		}
		b.WriteString("\n")
		if hit.Memory.Description != "" {
			fmt.Fprintf(&b, "  %s\n", hit.Memory.Description)
		}
		if hit.Snippet != "" {
			fmt.Fprintf(&b, "  > %s\n", hit.Snippet)
		}
		if showPath {
			fmt.Fprintf(&b, "  %s\n", hit.Memory.Path)
		}
	}
	return b.String()
}

func (s *Server) save(store *memory.Store, args arguments) (string, error) {
	res, err := store.Save(memory.SaveRequest{
		Name:        args.Name,
		Description: args.Description,
		Type:        args.Type,
		Body:        args.Body,
		Source:      s.source,
		Overwrite:   args.Overwrite,
		Distinct:    args.Distinct,
	})
	var exists *memory.ExistsError
	var similar *memory.SimilarError
	switch {
	case errors.As(err, &exists):
		return "", fmt.Errorf("Not saved. A memory named %q already exists:\n\n%s\nIf the new text replaces it, merge the two and call memory_save again with overwrite=true. If it is a different fact, choose another name.", exists.Memory.Name, FormatMemory(exists.Memory))
	case errors.As(err, &similar):
		var b strings.Builder
		b.WriteString("Not saved. These memories look like the same fact:\n")
		for _, match := range similar.Matches {
			fmt.Fprintf(&b, "- %s (%d%% the same words): %s\n", match.Name, int(match.Score*100+0.5), match.Description)
		}
		b.WriteString("Read them with memory_read. Then update one of them (its name, overwrite=true), or call memory_save again with distinct=true if yours is a different fact.")
		return "", errors.New(b.String())
	case err != nil:
		return "", err
	}
	verb := "Updated"
	if res.Created {
		verb = "Saved"
	}
	return fmt.Sprintf("%s %s. Claude Code reads the same file in its next session.", verb, res.Path), nil
}
