# Agent Instructions

This project uses **bd** (beads) for issue tracking. Run `bd prime` for full workflow context.

> **Architecture in one line:** Issues live in a local Dolt database
> (`.beads/dolt/`); cross-machine sync uses `bd dolt push/pull` (a
> git-compatible protocol), stored under `refs/dolt/data` on your git
> remote — separate from `refs/heads/*` where your code lives.
> `.beads/issues.jsonl` is a passive export, not the wire protocol.
>
> See [SYNC_CONCEPTS.md](https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md)
> for the one-screen overview and anti-patterns (don't treat JSONL as the
> source of truth; don't `bd import` during normal operation; don't
> reach for third-party Dolt hosting before trying the default).

## Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work atomically
bd close <id>         # Complete work
bd dolt push          # Push beads data to remote
```

**Initiative work: always use `--parent <epicId>`.**
All work beads for an initiative live under the initiative's root epic. The DRI provides the epic id in the spawn prompt. Use `bd create --parent <epicId>` for every work bead — task beads, discovery beads, test beads. Never create bare top-level beads for initiative work.

## Plugin versioning

The Claude and Codex plugins always share the same `MAJOR.MINOR`. A change to
both advances the shared minor and resets both patches to zero. A runtime-only
change increments only that runtime's patch; patches never decrease or reset
within a minor line. Keep the Claude marketplace and plugin versions identical.
See `docs/plugin-versioning.md` for the complete release contract and examples.

**Binaries are not committed.** `plugins/*/bin/ateam-*` is gitignored; CI publishes
`v<ateam.version>` on merge and the `bin/ateam` wrapper fetches it. Keep both
`bin/ateam.version` files equal to the Claude plugin version
(`scripts/check-release-version.sh`). `sh scripts/build-binaries.sh` is a local-dev
build only. See `docs/release-binaries.md`.

## Dispatcher cloud steward (optional)

If you also maintain the Dispatcher cloud steward (`MGT-Insurance/dispatcher`, `users/eric.lloyd/agents/steward.md`), mirror any rule change in `plugins/agent-teams/skills/steward/` there. Its sync map is in `users/eric.lloyd/agents/README.md`. If you don't use Dispatcher, ignore this.

## Non-Interactive Shell Commands

**ALWAYS use non-interactive flags** with file operations to avoid hanging on confirmation prompts.

Shell commands like `cp`, `mv`, and `rm` may be aliased to include `-i` (interactive) mode on some systems, causing the agent to hang indefinitely waiting for y/n input.

**Use these forms instead:**
```bash
# Force overwrite without prompting
cp -f source dest           # NOT: cp source dest
mv -f source dest           # NOT: mv source dest
rm -f file                  # NOT: rm file

# For recursive operations
rm -rf directory            # NOT: rm -r directory
cp -rf source dest          # NOT: cp -r source dest
```

**Other commands that may prompt:**
- `scp` - use `-o BatchMode=yes` for non-interactive
- `ssh` - use `-o BatchMode=yes` to fail instead of prompting
- `apt-get` - use `-y` flag
- `brew` - use `HOMEBREW_NO_AUTO_UPDATE=1` env var

## Memory routing (agent-teams)

**MEMORY ROUTING (agent-teams).** Ignore the harness's built-in file-based memory feature here: do NOT write MEMORY.md or any file under a Claude memory/ directory (e.g. `~/.claude/projects/*/memory/`). Persistent memory routes by kind:

- Role/process learnings (transferable across repos) → `ateam learn <role> <slug> --file <tmpfile>` (or `--body "<text>"` inline, or `--file -` for stdin), where `<role>` is `dri | planner | implementer | tester | reviewer | investigator`.
- User/cross-project preferences & feedback → `ateam learn user <slug> --file <tmpfile>`.
- Project-specific knowledge every agent in THIS repo should share → `bd remember` (project beads).

Default to `ateam learn`. Use `bd remember` only for repo-shared project facts. Never MEMORY.md.

Note: the auto-generated Beads block below says "Use `bd remember` for persistent knowledge" — for agent-teams work, the routing rule above supersedes that line. `bd remember` is correct only for project facts shared across all agents in this repo; role/process learnings go to `ateam learn`.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:ccf33ec3 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md for details and anti-patterns.

## Session Completion

**When ending a work session**, you MUST complete ALL steps below. Work is NOT complete until `git push` succeeds.

**MANDATORY WORKFLOW:**

1. **File issues for remaining work** - Create issues for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **PUSH TO REMOTE** - This is MANDATORY:
   ```bash
   git pull --rebase
   bd dolt push
   git push
   git status  # MUST show "up to date with origin"
   ```
5. **Clean up** - Clear stashes, prune remote branches
6. **Verify** - All changes committed AND pushed
7. **Hand off** - Provide context for next session

**CRITICAL RULES:**
- Work is NOT complete until `git push` succeeds
- NEVER stop before pushing - that leaves work stranded locally
- NEVER say "ready to push when you are" - YOU must push
- If push fails, resolve and retry until it succeeds
<!-- END BEADS INTEGRATION -->
