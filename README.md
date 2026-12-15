# crossmem

One memory for Claude Code and Codex.

[![Indexed on TensorBlock MCP Index](https://mcp-index.tensorblock.co/v1/servers/github-yagcioglutoprak-crossmem-dc3ee148/badge.svg)](https://www.tensorblock.co/mcp/servers/github-yagcioglutoprak-crossmem-dc3ee148)

[![ci](https://github.com/yagcioglutoprak/crossmem/actions/workflows/ci.yml/badge.svg)](https://github.com/yagcioglutoprak/crossmem/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/yagcioglutoprak/crossmem)](https://github.com/yagcioglutoprak/crossmem/releases)
[![license](https://img.shields.io/github/license/yagcioglutoprak/crossmem)](LICENSE)

![Claude Code saves a memory, Codex answers from it and saves its own, then Claude Code recalls the one Codex saved](docs/demo.gif)

Install and set up in one line:

```sh
curl -fsSL https://raw.githubusercontent.com/yagcioglutoprak/crossmem/main/install.sh | sh
```

Or with Homebrew:

```sh
brew install yagcioglutoprak/tap/crossmem && crossmem init
```

Claude Code keeps notes about you and your projects: how you want commits written, which server not to touch, what was decided last week. Codex knows none of it, so the same person gets a different assistant in each tool.

crossmem connects Codex to the memory files Claude Code already has. Codex reads them at the start of every session and saves into the same folder. Nothing is copied.

```
              ~/.claude/projects/<project>/memory/
              ├── MEMORY.md      index, one line per memory
              └── *.md           one fact per file
                   ▲                        ▲
                   │                        │
        reads and writes them      session hook loads the index
        natively                   MCP tools read, search, save, forget
                   │                        │
              Claude Code                 Codex
```

## Real sessions

The recording above is one take of Claude Code 2.1 and Codex 0.177 in the same project folder, played at 1.6x speed. Both tools were told to answer in one line. These are frames from it.

**Claude Code saves a memory.**

![Claude Code: "Remember: this project uses pnpm, never npm." It writes the memory and answers "Saved".](docs/claude-saves.png)

**Codex already knows it, and saves a memory of its own through crossmem.**

![Codex answers "We use pnpm for all package commands", then calls crossmem.memory_save for the deploy rule.](docs/codex-reads-and-saves.png)

**Claude Code recalls the memory Codex saved.**

![Claude Code: "When do we deploy?" It recalls one memory and answers "Thursdays only".](docs/claude-recalls.png)

## Why it does not sync

The usual answer to "two tools, two memories" is a sync job that copies files both ways. A sync job has to decide what to do when both sides changed, and it creates duplicates when the same fact was written twice.

crossmem has one store, so those cases do not exist:

- A memory saved in Claude Code is visible in the next Codex session, and the other way round. There is no delay and no background process.
- There is no second copy that can go out of date.
- If you remove crossmem, your memories stay where Claude Code keeps them.

## Install

One line. It downloads the binary, checks its checksum and connects Codex:

```sh
curl -fsSL https://raw.githubusercontent.com/yagcioglutoprak/crossmem/main/install.sh | sh
```

```
Downloading crossmem_darwin_arm64.tar.gz
Installed crossmem 0.1.0 in ~/.local/bin

  ~/.codex/hooks.json   updated            session hook
  ~/.codex/config.toml  updated            MCP server
  ~/.codex/AGENTS.md    updated            memory rules

The old files are in ~/.crossmem/backups

Done. Codex can use the shared memory from its next session.
```

That is the whole setup. Start Codex in a project where Claude Code has memory and ask it something Claude Code knows.

With Homebrew or Go, the same in two commands:

```sh
brew install yagcioglutoprak/tap/crossmem
crossmem init
```

```sh
go install github.com/yagcioglutoprak/crossmem@latest
crossmem init
```

`crossmem init --dry-run` shows the plan and changes nothing. `crossmem uninstall` removes every line that `init` added.

### One optional step

Codex runs a new hook only after you have reviewed it. Until then Codex gets the memory by calling a tool at the start of a task, which the rules in `AGENTS.md` tell it to do. To have the index in the context from the first message instead, run `/hooks` in Codex once and trust the crossmem hook.

## What Codex gets

**At session start**, a hook puts the project's `MEMORY.md` index into the context, cut at the same 200 lines or 25 KB that Claude Code loads. Codex sees what Claude Code sees.

**During the session**, five MCP tools:

| Tool | What it does |
| --- | --- |
| `memory_index` | Show the index of this project |
| `memory_read` | Read one memory in full |
| `memory_search` | Search by words, in this project or in all projects |
| `memory_save` | Save one fact, in the file format Claude Code uses |
| `memory_forget` | Move a memory to `~/.crossmem/trash` |

Saving goes through a tool and not through a plain file write for two reasons. The Codex sandbox does not allow writes outside the workspace. And the tool keeps the frontmatter and the index correct, so Claude Code can read what Codex wrote.

## Duplicates

Two agents saving into one folder will sooner or later write the same fact twice. `memory_save` checks before it writes:

```
Not saved. These memories look like the same fact:
- oss-commit-email (71% the same words): Personal open-source commits use the private address
Read them with memory_read. Then update one of them (its name, overwrite=true),
or call memory_save again with distinct=true if yours is a different fact.
```

The agent then updates the existing memory instead of adding a second one. The check compares words, with no model and no network call. The threshold is 0.45. It was set on 40 real memory folders with 858 memories: across 81,722 pairs, the two most similar different memories scored 0.42, and a copy reworded by an agent scored 0.50. A wrong refusal costs one more tool call with `distinct=true`.

For memories that are already there:

```sh
crossmem doctor          # this project
crossmem doctor --all    # every project
crossmem doctor --fix    # repair MEMORY.md
```

```
~/.claude/projects/-Users-me-shop/memory
  61 memories, MEMORY.md has 58 lines (7.9 KB)
  not in MEMORY.md, found by search only (3): old-deploy-notes, redis-quirk, staging-url
  MEMORY.md links to missing files (1): removed-long-ago.md
  possible duplicates (1):
    commit-style ~ how-to-write-commits (64%)
```

`--fix` adds index lines for memories that have none and removes links to files that are gone. It does not merge duplicates. Which of two memories is right is your decision, or your agent's.

## Commands

```
crossmem init [--dry-run] [--approve] [--no-agents-md]   connect Codex to Claude Code's memory
crossmem uninstall [--dry-run]                           remove everything init added
crossmem status                                          show what is connected

crossmem list [--all]                                    list memories of this project
crossmem show NAME                                       print one memory
crossmem search [--all] WORDS...                         search memories
crossmem save --name N --type T --description D          save a memory, body from stdin
crossmem forget NAME                                     move a memory to the trash
crossmem doctor [--fix] [--all]                          check the index, look for duplicates
```

Every project command takes `-C DIR`. `init --approve` lets Codex call the memory tools without asking each time.

## What it changes on your machine

`crossmem init` edits three files in `~/.codex` (or `$CODEX_HOME`) and copies the old versions to `~/.crossmem/backups` first.

- `hooks.json`: one `SessionStart` hook, added after the hooks you already have. Their order and text stay as they are.
- `config.toml`: one `[mcp_servers.crossmem]` table between two marker comments, at the end of the file.
- `AGENTS.md`: one short section between two marker comments that tells Codex when to read and save memory.

It changes nothing in `~/.claude`. Memory files are written only when an agent or you save or forget a memory.

## Privacy

The memory index, and every memory Codex reads, becomes part of the Codex context. That means it is sent to the provider behind Codex, the same way your code is. If a project's memory must stay with one vendor, do not start Codex there.

`memory_save` refuses text that looks like a private key or an access token, because memory files are plain text and are read by two tools.

## Limits

- Codex also has its own built-in memories in `~/.codex/memories`. crossmem does not read or change them.
- Instruction files (`CLAUDE.md`, `AGENTS.md`) are not managed. Both tools already cover this: Claude Code reads a project's `AGENTS.md` when there is no `CLAUDE.md`, and Codex reads `CLAUDE.md` with `project_doc_fallback_filenames = ["CLAUDE.md"]`.
- The duplicate check compares words. It finds copies and reworded copies. It does not find the same fact told with different words.
- How Claude Code names a project folder is not a documented interface. If it changes, `crossmem status` shows which folder crossmem uses, so you can compare.
- Tested in live sessions with Codex 0.177 and Claude Code 2.1 on macOS: each tool read what the other one saved. Linux runs in CI. Windows builds but is not tested.
- After you move the binary, run `crossmem init` again and trust the hook again. Codex ties its trust to the exact command.

## Other agents

`crossmem mcp` is a normal MCP server over stdio, so any MCP client can use the five tools. Only Codex has an installer today.

## Development

```sh
go test ./...
```

No dependencies outside the Go standard library. The tests never touch a real `~/.claude` or `~/.codex`: `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `CROSSMEM_HOME` point everything at temporary folders.

## License

MIT
