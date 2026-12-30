# agent-teams

Multi-agent software delivery for Claude Code. One session acts as the **DRI** (directly responsible individual) for an initiative: it plans the work as beads, runs a background team of role agents — planner, implementers, tester, reviewer, investigators — and drives the initiative to a reviewable pull request. A persistent **Steward** session watches every initiative on the machine and is your single conversational counterpart for gates and decisions; you review and merge.

New to agent-teams? Start with [GETTING-STARTED.md](GETTING-STARTED.md) for an end-to-end walkthrough.

## Requirements

- [beads](https://github.com/gastownhall/beads) (`bd`) — hard dependency, no fallback.
- Claude Code with plugins enabled.

## Install

```
/plugin marketplace add MGT-Insurance/agent-teams
/plugin install agent-teams@agent-teams
/setup-agent-teams        # one-time per machine: creates/clones the global workspace
```

(For local development: `/plugin marketplace add /path/to/agent-teams`.)

`$AGENT_TEAMS_HOME/config.toml` is the single source of truth for all agent-teams machine configuration, including which model a background DRI runs on and the auto-compact window it and the steward request — see [Machine-local runtime defaults](#machine-local-runtime-defaults).

## Enable a repo

A repo is agent-teams-enabled only when a `.agent-teams` file exists at its root — not to be confused with the global `~/.agent-teams` workspace, which is machine-wide and unrelated. Its contents are ignored except for one line: `disabled: true`, with `disabled` at the very start of the line. Everything else — empty file, comments, unrelated prose — leaves the repo enabled.

A missing file has the identical effect to `disabled: true`: not enabled. `disabled: true` is a live kill switch — no commit, no restart, read fresh on every call — and it doesn't close any initiative that's already open.

Commit the file. It's read straight off disk, so an untracked `.agent-teams` enables only the checkout it's sitting in, not the repo. Nothing creates it for you.

When a repo isn't enabled, `ateam dispatch` and `ateam resume` refuse loudly — `agent-teams is not enabled for ...`, non-zero exit. Everything hook-driven goes quiet instead: resolving a session to its initiative and PR-event routing skip without erroring. Codex mail delivery also skips because it requires the enabled session binding. So a repo switched off mid-flight reads less like a refusal than like agent-teams having quietly stopped.

## Machine-local instructions

A human can give a role standing custom direction by hand-writing a file at `$AGENT_TEAMS_HOME/instructions/<role>.md`, served to a spawning role agent by `ateam instructions <role>`. It's machine-local: the file lives outside the global workspace's beads DB, so it needs no check-in and doesn't sync to other machines the way `ateam learn` memories do.

If cross-machine sharing IS wanted, `git add`-ing the file into the `~/.agent-teams` workspace repo is an available choice — nothing about the mechanism forces machine-locality, it's just the default because nothing creates or commits the file for you.

Content over 4096 bytes is refused rather than truncated: the human sees a loud marker naming the file and its size instead of a silently cut-off instruction. The instructions extend a role's shipped definition — they can't override its hard guardrails.

Today only the reviewer role fetches this on spawn; the other roles don't yet self-fetch it.

## Use

- `/dri <problem statement>` — make the current session the DRI for an initiative and run it end-to-end in the current worktree. Interactive: you approve the plan and answer load-bearing questions.
- `/dri` in a worktree with an open initiative — resume it.
- `/dispatch-dri <problem statement>` — register a *new* initiative in its own worktree and hand it to a hands-off background DRI. Use it to split off separable work without derailing what you're on; the dispatched DRI drives its own initiative to a PR independently.
- `/resume-dri <description-or-id>` — one-command re-launch of a parked or interrupted background initiative. Resolves your description to the matching open initiative and relaunches its background DRI; accepts an explicit id too.
- `/initiatives` — machine-wide dashboard: what's running, what's parked waiting on you.
- `/bg-session [prompt] [dir]` — launch a bare background Claude session with no `ateam`, no beads, no worktree, no initiative registration. A deliberate escape hatch for work that isn't a tracked initiative (e.g. running a dev server); use `/dispatch-dri` for real feature work.
- `/dispatch-review-pr <PR>` — register a review initiative for a GitHub PR (URL, `owner/repo#123`, or a bare number) and launch a background review session.
- `/agent-teams:steward` — start or act as the machine's Steward (see [Steward](#steward)).
- `/condense` — curate hot/cold learnings, then drain what is left of the fresh tier; can be triggered manually or runs automatically at DRI wind-down. A role is skipped unless its fresh tier has accumulated enough NEW material to be worth a pass.

### Headless spawn

`/dispatch-dri` is the easiest way to launch a background initiative; `/resume-dri <description-or-id>` relaunches one. Both wrap CLI verbs you can also call directly:

```bash
ateam dispatch --problem "<problem statement>"    # new initiative: worktree + registration + background DRI
ateam resume <id>                                 # relaunch an existing initiative's background DRI
```

Both launch the background session with `--permission-mode bypassPermissions` for hands-off operation: the DRI runs without permission prompts and spawns teammates with `mode: bypassPermissions`. **Safety note:** bypass means agents run commands unprompted — the guardrails are worktree isolation (each teammate is confined to its own worktree) and role boundaries (teammates only commit to their own track; the DRI owns branch integration and opens the PR; merging stays a human decision). The DRI skill enforces these.

### Machine-local runtime defaults

`ateam dispatch` can select a machine-local runtime default from
`$AGENT_TEAMS_HOME/config.toml` (normally `~/.agent-teams/config.toml`). This
file is the single source of truth for agent-teams machine configuration. The
only exception is `dispatcher_actor`, which the `ATEAM_DISPATCHER_ACTOR`
environment variable overrides (see [Cloud dispatch](#cloud-dispatch)). No
plugin option feeds these settings. The initial recommended file is:

```toml
work_runtime = "codex"
review_runtime = "claude"
```

An exact `--topic reviews` dispatch selects `review_runtime`. Every other
dispatch selects `work_runtime`. Resolution is an explicit concrete
`--runtime`, then `ATEAM_RUNTIME`, then the selected config key, then the
legacy `claude` fallback. `--runtime auto` skips only the explicit tier. A
valid flag or environment value does not read the config for runtime selection.

The file is strict, flat TOML with eight optional keys. `work_runtime` and
`review_runtime` must each be exactly lowercase `claude` or `codex` when
present. A missing file or missing selected runtime key falls through. When
agent-teams reads this config, an invalid file stops the operation before a
side effect. Invalid files include unreadable files, malformed TOML, tables,
unknown keys, empty values, and invalid runtime values. The selected concrete
runtime is stored on the new initiative. This config never changes the runtime
of an existing initiative. Codex PR-review execution is not added by this
config.

`auto_compact_window` is an optional positive integer token count, applied to
the background sessions agent-teams launches (DRI and steward) on both
runtimes. For example:

```toml
auto_compact_window = 300000
```

There is no default, and `ateam setup codex` does not add the key. When it is
absent, agent-teams sends no compaction override on either runtime: Claude
Code picks the window from the model (today's behavior, unchanged), and Codex
gets no `model_auto_compact_token_limit`. A present value must be positive and
fit a signed 64-bit integer; an invalid value stops the attempted launch or
resume before a side effect, on either runtime. On Claude, a configured value
can only lower the window — it can never raise it above the model's real
context window. Note this sets the *window*, not the point where compaction
actually fires: compaction kicks in roughly 33,000 tokens below it, so
`300000` means compaction fires near `267000`.

For Codex, the resolved value applies to fresh dispatches, explicit resumes
and cold reloads, and managed app-server mail delivery. Agent-teams supplies
it on thread start and resume. A change does not retrofit a thread already
loaded by the managed app server.
Codex child role agents inherit the root thread config natively. The five role
TOMLs do not copy the key. This key never edits the user-owned Codex config,
changes ordinary Codex sessions, or sets the native Codex compaction scope.

`use_advisors` (boolean, default `false`) and `claude_dri_model` (string,
default `opus`) together pick which model a background DRI runs
on. Both are Claude-only: the Codex DRI's model comes from the user's own
Codex config, not from this file. `claude_dri_model` is the "strong model"
slot — with `use_advisors` left `false` (the default), it's the DRI session's
own model; with `use_advisors` set `true`, the DRI session worker runs on
`sonnet` instead, with `claude_dri_model` attached as its advisor
(`--model sonnet --advisor <claude_dri_model>`).

Open the native session view with `ateam runtime open claude`; attach to answer gates (`claude attach <id>` — the short id from that listing, not the session name, which does not resolve), or watch `/initiatives` for parked questions. Parked gates never stop work that doesn't depend on the answer.

### Cloud dispatch

Three more keys in the same file configure `ateam dispatch --cloud`, which
hands an initiative to the Dispatcher instead of creating a local worktree:

- `cloud_home` — the hosted global workspace where the initiative is registered.
- `dispatcher_beads` — a `bd` client directory bound to your main
  `beads_<user>` database, where `--cloud` files the run bead. The Dispatcher
  autostarts only run beads in that main database; a bead filed in an
  Additional Database never starts. Optional: `ateam live-test` also reads it,
  and it is off when the key is unset.
- `dispatcher_actor` — the account email that files the run bead. The
  `ATEAM_DISPATCHER_ACTOR` environment variable overrides it. Agent actors
  (`agent:...`) are rejected, because the Dispatcher never autostarts them.
  Optional unless `dispatcher_beads` is set.

`--cloud` needs all three, and a missing value stops the dispatch with a message
that names the key. It also requires an `origin` remote owned by the
`MGT-Insurance` organization; the match ignores case, and the run bead carries
the canonical `MGT-Insurance` spelling.

The Dispatcher discovers new run beads only through bd's events journal
(`bd_events_journal`), which bd writes only when the journal is on. `--cloud`
sets `BEADS_DOLT_SERVER_TLS=1` for its `cloud_home` calls, and both that and
`BD_EVENTS_JOURNAL=1` for its `dispatcher_beads` calls, then checks that the journal holds a create row
for the new run bead. If the row is missing, the dispatch fails and names the
bead. In that case, run `bd config set events-journal true` in the
`dispatcher_beads` directory and file the bead again.

`--cloud` and `ateam cloud-boot` also set up the hosted `cloud_home` itself, so
you don't need to run `ateam steward init` there. Whenever one opens it, it
turns on `events-journal`, installs `.beads/PRIME.md` and the prime caps, and
writes the prime-cap sentinel memory, skipping anything already set. A failure
prints a warning to stderr and doesn't stop the dispatch or the boot.

#### Register-only mode

A caller without a git checkout, such as the cloud steward, registers an
initiative and files the run bead itself:

```bash
ateam dispatch --cloud --register-only --repo-url https://github.com/MGT-Insurance/<repo> --problem "<one line>" [--slug <kebab>]
```

This writes one initiative bead and prints one JSON line,
`{"initiative","repo","branch","team","mode"}`. It needs no checkout, no
`dispatcher_beads`, and no `dispatcher_actor`, and it files no run bead, so it
runs as whatever `BEADS_ACTOR` is set. The destination is `cloud_home` when set,
otherwise `AGENT_TEAMS_HOME` when that workspace is bound to a hosted Dolt
server; with neither, the command exits 2. `--repo-url` must name a repository
owned by `MGT-Insurance` (case-insensitive; a trailing `.git` or `/` is
accepted). `--register-only` refuses `--repo`, `--base-branch`, `--body-file`,
and `--id-only`, plus every flag `--cloud` refuses.

### Optional: remote live testing with Dispatcher

`ateam live-test` lets a tester run a live test, UI or API, on the Dispatcher
instead of on your machine. `ateam ui-test` still works as an alias for the same
command. It is an add-on: it is off unless `dispatcher_beads` is set in
`config.toml`. Without that key, both subcommands print `Dispatcher not
configured; test locally` and exit 5, and the tester tests locally exactly as
before. If you set `dispatcher_beads`, also set `dispatcher_actor` (or
`ATEAM_DISPATCHER_ACTOR`); with the actor missing, the verbs exit 1 and name the
key.

- `ateam live-test file --worktree <abs> --scope <apps> --items-file <path>
  [--job ui-test|api-test] [--test-user <email>] [--title <text>] [--initiative <id>]`
  files a bead for the worktree's branch and prints the bead id. `--job` names
  the Dispatcher job to file and defaults to `ui-test`, which files the same
  bead as before. `--job api-test` files a bead with `type: api-test` and a
  `type:api-test` label, and the run proves its items with a request/response
  transcript instead of screenshots. Any other value is a usage error. In a
  cloud run, the command sends the job as `type` and requires the Dispatcher to
  echo it; if the echo is missing, it exits 5 with `Dispatcher does not support
  --job api-test yet; test locally`. A cloud run needs the grant for the job
  it files. On a laptop, the command then
  starts the stop watcher (see `watch` below) for the initiative named by
  `--initiative`, else the one that owns `--worktree`, and prints `watching
  <bead-id> for <initiative>` on stderr. The branch's HEAD must already be on
  `origin` (exit 6 otherwise), and `origin` must be a GitHub repository (exit 5
  otherwise).
- `ateam live-test wait <bead-id> --out <dir> [--timeout <duration>]` reads the
  bead's state. It polls every 30 seconds for up to `--timeout` (default 9
  minutes, maximum 9 minutes 30 seconds) and writes `verdict.md` under
  `--out`. It also downloads each artifact from the signed links in the
  Dispatcher's comment: screenshots into `<out>/screenshots/` and
  `transcript.json` into `<out>`. It prints the `verdict.md` path followed by
  one evidence path per line, and `verdict.md` lists them under `evidence:`. The requests send no credentials:
  the signature in the link is the credential, and `verdict.md` never copies a
  link. The tester never runs `wait`; the DRI runs it with a short `--timeout`
  after a stop event.
- `ateam live-test reply <bead-id> (--text <text> | --file <path>)` answers the
  tester's question. In a cloud run it goes through the run's tool. On a
  laptop it posts an `answer: <text>` comment through `bd` as
  `dispatcher_actor` and, if the bead is `blocked`, moves it to `in_progress`.
- `ateam live-test watch <bead-id> [--initiative <id>]` watches a filed bead on
  a laptop and mails `ui-test <id> <kind>` to the initiative each time the
  bead stops (`question`, `blocked`, `done`, or `failed`). `live-test file`
  starts it automatically. After 24 hours it mails `expired` and exits. To
  re-arm it after a reboot or a killed watcher, run `ateam live-test watch
  <bead-id>`; the command is idempotent. A cloud run gets these events from
  the Dispatcher instead.

The tester files the bead, reports its id, and stops. It never waits. The DRI
ends its turn, and the stop event (the Dispatcher's in a cloud run, the
watcher's mail on a laptop) wakes it to run `wait`, then `reply` for a
question or act on the verdict.

A repository needs a catalog for the job (ui-test or api-test) in the Dispatcher. Without one, the
Dispatcher rejects the bead and `wait` exits 5, which means "test locally".

Evidence rule, by the bead's `type:`. A `ui-test` run needs at least one PNG
and no missing PNG. An `api-test` run needs a `transcript.json` with at least
one call.

Exit codes: 0 verdict with the job type's evidence downloaded, 2 failed, 3 still
pending (run the same command again), 4 the tester asked a question, 5
ineligible or not configured, 6 not pushed, 7 NO-EVIDENCE: a verdict without
the job type's required evidence (a link expired or failed, or the run stored
none). On 7, `verdict.md` lists each missing artifact and the reason under
`missing:`.

### Optional: publish a page from a Dispatcher run

`ateam page publish <file> [--title <text>] [--url <page url or id>]` publishes
a self-contained HTML file as a Dispatcher page and prints its URL on stdout. It
is the cloud-run stand-in for the Artifact tool. It works only inside a
Dispatcher run whose job has the `pages` tool; elsewhere it prints `page
publish: not in a Dispatcher run; use the Artifact tool` and exits 5. Any
signed-in Dispatcher user can view the page. To update a page in place, pass its
URL or id with `--url`; stderr reports `created v1` or `updated v<N>`.

Before it posts, `publish` normalizes the file. A fragment (no `<html` or
`<!doctype`) gets a document skeleton. A page with a `class="mermaid"` diagram
and no Mermaid script gets a pinned Mermaid loader. A full document that already
loads Mermaid is posted unchanged. `--dry-run` prints the normalized HTML and
exits without a network call, and it works outside a run. A Dispatcher page
holds at most 900000 characters, so `publish` refuses a larger normalized page
before posting; `--dry-run` prints the page and warns on stderr instead.

`ateam page image <file> --alt <text> [--caption <text>]` prints a `<figure>`
snippet that embeds a png, jpeg, gif, webp, or svg file as a `data:` URI. It
requires `--alt`, refuses a file over 300000 bytes, and works anywhere. Paste the
snippet into the page.

`ateam page template [--out <file>] [--force]` prints the shared plan-page kit:
styled primitives plus the required parts of a plan page. It works anywhere,
inside or outside a run. With `--out`, it writes the kit to a file and refuses
to overwrite an existing file unless you pass `--force`.

### Inside a Dispatcher run

On a Dispatcher VM, the Dispatcher starts `ateam cloud-boot start` (first
boot) or `ateam cloud-boot resume` (after a park) in the run's environment. The
verb needs `DSP_BEAD`, `DSP_SUP`, `DSP_META_INITIATIVE`, and
`AGENT_TEAMS_HOST_FOLLOW=off`, and it refuses to run without them.

- `start` launches the DRI in a tmux session and records the run on the
  initiative.
- `resume` relaunches the DRI session that `start` recorded, with the wake
  event from `$DSP_SUP/wake.json` in its prompt. If the saved state belongs to a
  different `DSP_BEAD`, `resume` stops with an error instead of resuming
  another run's session.

Both verbs then poll the session. They exit 0 when the initiative closes, and
exit 75 after the DRI has been idle for three consecutive polls, which tells
the Dispatcher to park the run. A poll that fails (`bd show` or `claude agents`)
is retried; after six consecutive failures the verb exits with an error. On
any exit other than park or close, the verb kills the tmux session so no DRI
outlives the run.

When `config.toml` sets `cloud_home`, the learnings verbs (`learnings`, `learn`,
`recall`, `applied`, `forget`, `fresh-drain`, and `condense-lock`) read and write
the hosted workspace instead of the local one. If the hosted store is
unreachable, the verb reports `learnings store unreachable` and doesn't fall
back to local data. Write verbs add `may not be saved; retry later`, and `learnings`
and `prime` print a continue-without line and exit 0.

`ateam learnings-seed [--dry-run]` copies local learnings, including steward learnings in all tiers, to the hosted
workspace one time. Per-machine `steward:topics:<host>` records stay local. It copies only keys that the hosted store doesn't have, so
running it again doesn't overwrite hosted edits. With `--dry-run`, it prints the
per-namespace counts, the keys whose hosted value differs, and the number of
keys it would import, and writes nothing.

On each boot (`start` and `resume`), `ateam cloud-boot` copies the role
instruction files from `plugins/agent-teams/cloud/instructions/` into
`$AGENT_TEAMS_HOME/instructions/`, so `ateam instructions <role>` prints them
inside a Dispatcher run.

Inside a run, `ateam pr add` also appends a `label` operation to
`$DSP_SUP/outbox.jsonl`, so the Dispatcher routes that PR's check and review
events to the run. It prints `pr add: labeled Dispatcher run <DSP_BEAD>` after
the append. Outside a run, `pr add` writes no outbox entry.

## Eval suite

`eval/` is an A/B comparison harness for agent-teams configurations (model, advisor on/off) across cost, latency, tool calls, turns, and correctness. Run it via `scripts/eval` (never installed on agent PATHs by design). See [`eval/README.md`](eval/README.md) for the full lifecycle.

⚠️ **Costs real money:** `eval run` dispatches a real, autonomous agent team, and `eval collect`'s LLM judge call spends real API dollars too. Neither is part of the test suite — never run either casually or in CI.

## Concepts

- **Global workspace** (`${AGENT_TEAMS_HOME:-$HOME/.agent-teams}`): a git-backed beads workspace. Role learnings (`<role>:<slug>` memories — every planner learns from every planner) and the initiative registry (one issue per initiative; a `human` label = "waiting on a human" — enumerate with `bd human list` or `ateam human-list`). Syncs across machines via its git remote.
- **Roles:** planner (opus) plans as beads; implementers (sonnet, ephemeral) write code + unit tests in isolated worktrees; tester runs suites + live verification (including `@playwright/cli` browser automation for UI checks — it's plain Bash, so it works in any session, including `claude --bg`, with no MCP wiring); reviewer reviews independently and runs the CI gate; investigators (opus, ephemeral) each answer one bounded question and return an evidence-backed brief, fanned out in parallel on disjoint charges. All file `discovery` beads; the DRI triages them.
- **Prime directive:** deliver a PR that solves the problem — investigating beats asking; asking beats delivering wrong.
- **Lifecycle:** the DRI drives to an opened PR, then leaves the initiative open in an `awaiting-merge` state. Opening the PR is delivery — merging is yours. Nothing closes it on merge: a `merged` PR event has no handler, so close-out is either a DRI resume that finds the PR merged, or a human running `ateam close <id> --reason "merged: <url>"` directly. The DRI (or a human) can also declare an initiative done with `ateam handoff <id>`, moving it to an `awaiting-external-review` state for third-party reviewers (`ateam handoff <id> --clear` undoes it).
- **Role-memory model:** memories use a three-tier key convention — fresh (default write tier, accumulates between condense runs) and hot (curated) are both auto-injected into every role session via `ateam learnings <role>`; cold is searchable on demand via `ateam recall <role> <query>`, not auto-injected. `ateam learn <role> <slug>` writes fresh; `ateam condense <role>` emits a structured memory packet that curates fresh into hot; `ateam fresh-drain <role>` moves uncurated fresh into cold; `ateam applied <role> <slug>` records that a learning was actually used, feeding impact-driven curation. Full mechanics in `plugins/agent-teams/CLAUDE.md`.

## Steward

A persistent, machine-scoped session — not tied to any single initiative — watches every DRI, gates plan/scope/merge/design-fork/unblock decisions through you, and nudges stalled work. It's your single conversational counterpart across all initiatives, not a DRI itself: every `ateam gate` routes to it via the reserved mail handle `steward` (see [Cross-session messaging](#cross-session-messaging)).

With `ateam relay`, what you write in an initiative's Telegram topic can go straight to its DRI instead: see [direct topics](docs/direct-topics.md).

Start or act as it with `/agent-teams:steward`, or manage it directly with `ateam steward init|start|remove` and its decision ledger, `ateam steward ledger record|stats|recall`.

## Cross-session messaging

Sessions message each other through a durable, Dolt-synced mailbox — a message survives a crash and reaches a recipient on another machine after `bd dolt pull`.

- **Send** — `ateam mail send <recipient-id> --file <body>` writes the message and rings a doorbell. The recipient is an **initiative id**, or the reserved handle `steward`. For an active Codex thread, managed app-server delivery is the authoritative mail wake path. If a Codex initiative has no bound session thread, delivery cannot wake it and the mail remains queued for startup/resume catch-up. For Claude, no live session escalates to `ateam resume` — except `steward`, which has no resume path and just queues the mail.
- **Receive** — `ateam mail inbox` consumes unread messages for the current initiative; you do run it by hand. Codex `SessionStart` binds the session and peeks only during startup or resume to catch up queued mail; it only signals, never drains. Claude retains its existing hook behavior: it peeks on each prompt and at session start and, if mail is waiting, tells you to run `ateam mail inbox`.
- **List / close / purge** — `ateam mail list` is a read-only table of every initiative's recent mail, including closed (does not mark anything read); `ateam mail close <id>` closes a message bead; `ateam mail purge` deletes old closed ones.
- Bare `send` / `inbox` / `debug-mail` still work as deprecated aliases — older role learnings and installed hooks still call them. Each prints a deprecation note to stderr and delegates to the `ateam mail` equivalent.

## Dashboard

A local, single-user web UI for watching every initiative on the machine — an inbox of things needing you, a live constellation of all teams, and drill-in detail with logs and attach. Run it with `cd dashboard && pnpm install && pnpm dev` (backend on :4823, web on :5173). See [`dashboard/README.md`](dashboard/README.md) for its API surface and CLI dependencies.

## Worktree setup hooks

Manual usage and pre-existing or resumed worktrees remain on-demand. By contrast, every fresh delegated worktree gets a mandatory setup attempt before its agent runs Node tooling, and a failed attempt is reported and does not block the later managed lifecycle. The primary worktree's attempt runs in the background from dispatch, and the DRI waits on it with `ateam worktree-setup` before running Node tooling. Gitignored files (env files, creds, local config) are not present in a fresh worktree:

```bash
ateam worktree-setup [abs-worktree-path]   # defaults to cwd
```

The hook is registered once per repo by dropping a file at `$AGENT_TEAMS_HOME/worktree-hooks/<repo-slug>` whose contents are the absolute path to the setup script; the reference implementation is `scripts/midgard-worktree-setup.sh`. `ateam dispatch` and resume start the primary worktree's setup in the background. If a setup is already running for that worktree, `ateam worktree-setup` waits for it to finish before it runs the hook itself. No registered hook is an exit-0 no-op. A configured hook that is missing or fails is loud and makes standalone `ateam worktree-setup` exit 1; managed callers report that failure and continue their lifecycle.

## Development / Contributing

The repo ships two artifacts:

- **`ateam` Go CLI** (`cmd/ateam/`): the workspace CLI. Shipped as per-platform binaries on GitHub Releases (built by CI); `plugins/agent-teams/bin/ateam` is a POSIX wrapper that fetches the release matching `bin/ateam.version` and execs it (see `docs/release-binaries.md`).
- **Claude Code plugin** (`plugins/agent-teams/`): the `/dri` playbook, role agents, hooks, and skills.

Two separate beads databases — never confuse them: this repo's `.beads` holds all work beads (plain `bd create`); the global `~/.agent-teams` workspace holds only initiative-tracking beads and role memories, reached only via `ateam`. Agents read `CLAUDE.md` / `AGENTS.md` for the full workflow contract. Design docs and verification notes live in `docs/`.

### ateam command surface

The plugin's slash commands wrap these `ateam` verbs; agents and the DRI also call them directly. This is the subset a human or a DRI actually types by hand:

| verb | run by | purpose |
|------|--------|---------|
| `dispatch`, `resume`, `new-initiative` | human / DRI | launch or relaunch a background DRI session |
| `handoff` | DRI / human | hand an initiative off to external review (see [Lifecycle](#concepts)) |
| `list`, `show`, `human-list` | human / agent | inspect open initiatives and parked gates |
| `register`, `gate`, `clear-gate`, `note`, `close` | DRI | initiative lifecycle |
| `mail send`, `mail inbox`, `mail file`, `mail list`, `mail close`, `mail purge` | agent / human | cross-session mail (see [Cross-session messaging](#cross-session-messaging)) |
| `learn`, `learnings`, `recall`, `forget`, `applied` | role agents | role-memory read and write |
| `instructions` | role agents | read a role's machine-local instructions file (see [Machine-local instructions](#machine-local-instructions)) |
| `condense`, `fresh-drain`, `condense-check` | DRI / human | role-memory curation (`condense-check` is read-only: it reports the per-role fire/skip verdict) |
| `sync`, `pull` | DRI / hooks | sync the global workspace |
| `worktree-setup` | agent | hydrate a fresh track worktree |
| `steward init`, `steward start`, `steward remove` | human | start or stop the machine's Steward session |

The rest — `route-pr-event`, `hung-scan`, `watchers`, `reap-orphans`, `relay`, `tie-session`, `resume-match`, `condense-lock`, and more — are plumbing that hooks and agents call, not verbs you'll type by hand. Run `ateam --help` for the full list.

**Build and test:**

```bash
go build ./...
go vet ./...
go test ./...
go test -race ./...                # required for internal/verbs changes — see below
gofmt -l <files>                   # must produce no output
sh scripts/build-binaries.sh       # build the per-platform binaries locally (gitignored, not committed)
bash tests/<name>.test.sh          # run individual shell-level tests
```

`internal/verbs` runs a goroutine (the relay's tick loop) alongside shared mutable package state (the hung-config tunables) — run `go test -race` on any change there, since a plain `go test` pass doesn't rule out a data race. `tests/ateam.test.sh` case10 (bd dolt sync against an empty remote) is a known pre-existing failure unrelated to most changes.

**Dashboard** (Node/TS, `dashboard/`):

```bash
cd dashboard && pnpm install   # first time only
pnpm dev                       # server (:4823) + web (:5173) together
pnpm test                      # vitest across all workspaces (115 tests)
pnpm typecheck                 # strict tsc across packages
```

**Release protocol — required on ANY CLI or plugin change:**

1. Do not commit binaries. Bump the version (step 2); `ateam.version` must equal the Claude plugin version (CI enforces it) and CI publishes `v<V>` on merge. `sh scripts/build-binaries.sh` builds them locally, uncommitted, for verification.
2. Apply the coordinated [plugin versioning contract](docs/plugin-versioning.md). Claude and Codex always share `MAJOR.MINOR`; shared changes advance the minor and reset both patches, while runtime-only changes increment only that runtime's patch. Keep the two Claude version strings identical.
3. For a new verb, add the kong struct and wire it in `RegisterAllKong`. Help text is generated from kong struct tags — no separate `UsageText` entry required.

`claude plugin update` keys off the version: no bump means installed sessions silently keep the old copy. A source-only PR that changes `ateam` behavior or plugin content without bumping the version is incomplete.
