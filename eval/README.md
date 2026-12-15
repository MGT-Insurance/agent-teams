# agent-teams eval suite

## ⚠️ This costs real money — read before running anything

`eval run` dispatches a **real, autonomous agent-teams DRI session** against
a fixture repo, and `eval collect` calls a **real `claude -p` LLM judge**.
Both spend real API tokens/dollars and real wall-clock time — observed: one
`opus-noadvisor` bugfix run cost **$8.86 and took 13 minutes**; runs can take
hours.

**Never run `eval run` or `eval collect`:**
- as part of building, testing, or verifying a code change ("just to check")
- from CI
- in a loop or script that retries automatically

This is not a unit test suite or an e2e suite. It is a human-operated,
serial harness for comparing agent-teams configurations against each other.
See [What is safe to run](#what-is-safe-to-run) below for the actual free path.

## What this is

`eval` (package `internal/eval`, CLI entry `cmd/eval`) is an A/B comparison
harness: it runs the same fixture task under two or more agent-teams
configurations (currently `opus-noadvisor` and `sonnet-advisor`, the frozen
v1 registry in `cmd/eval/main.go`) and compares them on cost, latency, tool
calls, turns, and correctness. It is **not** a pass/fail gate — `eval collect`
always produces descriptive metrics plus a correctness score, never a
binary "the build passed." Every eval dispatch explicitly pins the Claude
runtime because its model/advisor axes and local session metrics are
Claude-only; machine runtime defaults cannot redirect these runs.

## Lifecycle

Run all commands below via `scripts/eval` — a thin wrapper that execs
`go run ./cmd/eval` from the repo root, so the CLI is always current with
the source tree (no `go build -o eval-bin` step to remember, and no stale
binary to trip over) and resolves `eval/runs` / `eval/tasks` correctly
regardless of your cwd.

1. **`scripts/eval run --task <path> --config <name>`** (or, for an ad hoc
   pair not in the frozen registry, **`scripts/eval run --task <path>
   --model <m> [--advisor <a>]`** — see [CLI reference](#cli-reference) for
   how the two forms interact) — loads a `TaskSpec` (see below), resolves its
   fixture repo to a local clone, and shells `ateam dispatch --runtime claude
   --repo <clone> --base-branch <FixtureRef> --problem <Problem> --slug
   <RunID> --model <cfg.DRIModel> [--advisor <cfg.Advisor>] --launch-prompt
   "/dri {id}"`.
   This launches a real DRI agent team that works autonomously — minutes to
   hours — against the fixture. `eval run` itself returns quickly once
   dispatch has started; it prints the `RunID` and writes
   `eval/runs/<RunID>/manifest.json`.
2. **Wait.** The dispatched team drives the task to a pushed branch on its
   own; there is nothing to poll from this CLI. This is why the harness is
   human-operated and serial by design — `eval run` refuses to reuse a
   `RunID` that already exists rather than trying to coordinate concurrent
   dispatches.
3. **`scripts/eval collect <RunID>`** — once the dispatched run has
   finished, this extracts cost/token/wall-clock/tool-call/turn metrics from
   the local Claude Code session data for the run's initiative (the same
   accounting `ateam cost` uses), runs the task's `buildCheck` in the run's
   worktree for an objective pass/fail floor, and calls a real LLM judge
   (`claude -p`, fixed to the `opus` model regardless of the run's own
   config) to score the produced diff against the task's
   `acceptanceCriteria`. This also spends money — a second real LLM call per
   `eval collect` invocation. Results are written to
   `eval/runs/<RunID>/result.json`. If Langfuse credentials are set (see
   below), the result is also pushed; otherwise `eval collect` prints
   `push skipped (no LANGFUSE_HOST set)` and exits successfully.
4. **`scripts/eval push <RunID>`** — backfills a Langfuse push for a run
   that was collected before credentials existed, reading the persisted
   `result.json`. Not idempotent: Langfuse does not deduplicate re-sent
   spans ([Langfuse FAQ on tracing data updates](https://langfuse.com/faq/all/tracing-data-updates)),
   so a second push of the same `RunID` adds a duplicate observation
   to the same trace. A push sends the span before the scores, so if the
   scores call fails, retrying re-sends the span. Scores still overwrite on a same-day re-push (their ids
   are deterministic), and the dataset item is upserted on `TaskID`.
5. **`scripts/eval clean <RunID>`** — removes the per-run git worktree and
   branch that `ateam dispatch` left behind under the fixture clone.
   Best-effort, not idempotent: re-running `clean` on an already-cleaned run
   is an error, not a no-op.

## Where results land

Every run gets a directory `eval/runs/<RunID>/`:

- `manifest.json` — written by `eval run`: `RunID`, `TaskID`, `Config`, the
  `ateam dispatch` initiative id, branch, worktree path, start time.
- `result.json` — written by `eval collect`: `RunID`, `TaskID`, `Config`,
  `Metrics` (cost/tokens/wall-clock/tool calls/turns), `Judge`
  (objective-floor pass + correctness score + per-criterion results +
  rationale).

`RunID` has the form `eval-<TaskID>-<ConfigHash>-<unixTimestamp>` — the
`eval-` prefix is deliberate and flows through `--slug` into the dispatched
session's worktree, branch, and `claude agents` identity, so every
eval-owned artifact on the machine (worktrees, branches, background
sessions) is identifiable at a glance as belonging to this harness.

`eval/runs/` is empty in a fresh checkout; run directories are created by
`eval run`/`eval collect`, not checked in.

## Task specs & fixtures

Task specs live in `eval/tasks/*.json` (one file, e.g.
`eval/tasks/webapp-bugfix-1.json`). Each `TaskSpec` has: `id`, `archetype`,
`runShape`, `fixtureRepo`, `fixtureRef` (the pinned tag/branch/commit the run
starts from), `problem` (handed to `/dri` verbatim), `acceptanceCriteria`
(consumed by the LLM judge), and `buildCheck` (a shell command run against
the produced diff — exit 0 is the objective-floor pass).

`fixtureRepo` is resolved to a local clone via `EVAL_FIXTURES_DIR` (defaults
to `~/.agent-teams-eval-fixtures/`), and may be:
- an existing local directory, used in place;
- a bare name (e.g. `webapp-medium`), resolved directly to
  `EVAL_FIXTURES_DIR/<name>`;
- a git URL, cloned once into `EVAL_FIXTURES_DIR/clones/<name>` and reused
  on every later run.

Fixture repos themselves live **outside** this repo — `fixtureRepo` must
never point inside `agent-teams`.

`webapp-bugfix-1`'s fixture baseline originally carried an undetected
frontend refetch-loop defect (grft.17) that made it a two-defect task,
contaminating seeded-bug isolation. That's fixed: `fixtureRef` now points to
`v1-bug-1` (the loop-fixed `v1-baseline` plus the same seeded project-filter
bug). No real runs had been pushed to Langfuse under this id yet, so it was
repointed in place rather than versioned.

## Langfuse push is optional

`eval collect` only pushes to Langfuse if `LANGFUSE_HOST`,
`LANGFUSE_PUBLIC_KEY`, and `LANGFUSE_SECRET_KEY` are all set. With none set,
collection still succeeds and `result.json` is written — **`result.json` is
the source of truth**, Langfuse is a convenience for cross-run comparison.
If credentials are present, a push failure is a hard error even though
`result.json` was already durably written by that point.

A push sends, in order: the dataset (upsert by name), the dataset item
(upsert by `TaskID`), one OTLP span to `/api/public/otel/v1/traces`, and the
seven scores to `/api/public/ingestion`. The span carries the Langfuse
experiment attributes (`langfuse.experiment.*`), which link the trace to its
dataset item; one experiment exists per config, named
`<config name>-<config hash>`. This replaces the trace-create ingestion event
and `/api/public/dataset-run-items`, which Langfuse Cloud retires on
November 16, 2026.

The Langfuse trace id is `sha256(RunID)[:16]` in hex, not the `RunID`
itself. To find a run in Langfuse, search for the trace metadata `runId`.
Self-hosted Langfuse must serve the OTLP endpoint (added in v3.22.0) and
support the `langfuse.experiment.*` span attributes. Check your version's
release notes. The push sends the header `x-langfuse-ingestion-version: 4`.

## What is safe to run

`go test ./...` against `internal/eval` (and `cmd/eval`) is free. The test
suite fakes every seam that touches something real — `runGitClone`,
`runDispatch` (the `ateam dispatch` shell-out), `runExtractMetrics`,
`runJudge` (the `claude -p` call), and `runPush` (the Langfuse HTTP client,
exercised against `httptest`) are all package-level vars swapped for fakes in
tests. No test in this repo clones a real fixture, dispatches a real DRI
session, calls a real LLM, or hits a real Langfuse instance.

**Only `eval run` and `eval collect` spend money.** `eval push` and
`eval clean` operate on already-persisted local data / local git state and
don't dispatch anything new, but still assume a run that itself cost money
already happened.

## Free commands

`task-check` and `grade` make no dispatch, judge, or model call and cost no
API money. `grade` reads only local data. `task-check` can use the network: it
runs `git fetch --quiet origin` in the fixture clone when `fixtureRef` or
`fixCommit` does not resolve, and the fixture clone itself is cloned over ssh
when it is absent. Run them through `scripts/eval` like the other commands.

### `scripts/eval task-check <task.json>`

Proves a task's pass check before anyone spends money on it: the check must
fail at the start commit and pass at the fix commit.

1. Check out `fixtureRef` and `fixCommit` into two temporary detached
   worktrees of the resolved fixture clone.
2. Copy each `passCheck.hiddenTests` entry (`from` under
   `eval/tasks/<id>/hidden/`, `to` a repo-relative path) into both worktrees.
3. Run `passCheck.command` at the root of each worktree. Exit 0 is a pass.
   Each run has a 10-minute limit; on timeout the command's whole process
   group is killed and `task-check` fails without a result. Each run's last 40
   lines of combined stdout and stderr go in the `output` field, and print on
   stderr when `ok` is false.
4. If `passCheck.report` is set, every `required` regular expression must
   match the file at `referencePath`, and the patterns must not all match an
   empty report.

The pass check holds when the command fails at `fixtureRef`, passes at
`fixCommit`, and the report check holds when set. The command removes both
worktrees on every path except a signal (Ctrl-C), which can leave a temporary
directory and a registered worktree in the fixture clone; run
`git worktree prune` there to clear it.

It writes one JSON object to stdout and exits 0 if and only if `ok` is true:

```json
{"task":"at-triage-relay-1","start":{"commit":"1c76942...","exit":1,"output":"--- FAIL: ..."},"fix":{"commit":"b2b1df8...","exit":0,"output":"ok ..."},"report":{"checked":true,"ok":true},"ok":true}
```

`report.checked` is false when the task sets no `passCheck.report`.

Task files for this command add optional fields to the `TaskSpec`: `taskType`
(`research`, `greenfield`, `ux-bug`, `backend-bug`, `test-series`, `triage`,
or `pr-review`), `source` (`initiative`, `pr` as `<owner/repo>#<n>`),
`fixCommit`, and `passCheck` (`command`, `hiddenTests`, `report`).
`fixtureRef` stays the start commit. `task-check` requires `fixtureRepo`,
`fixtureRef`, `fixCommit`, `problem`, `taskType`, and `passCheck.command`.
Task files live at `eval/tasks/<id>.json`; hidden files live under
`eval/tasks/<id>/hidden/` and never appear in a run's worktree.

### `scripts/eval grade <initiative-id>...`

Replays a finished initiative from transcripts and local git. Sessions come
from the initiative's `session:` lines, not from `~/.claude/jobs` discovery.

It writes one JSON object per initiative, one per line:

```json
{"initiative":"at-xckzm","sessions":["75fd92b1-c98f-4707-9f25-a963e0917583"],"missingTranscripts":[],"costUSD":12.34,"unpricedModels":[],"inputTokens":1000,"outputTokens":500,"turns":40,"toolCalls":120,"elapsedSeconds":3600,"activeSeconds":3000,"leadEdits":{"count":1,"events":[{"ts":"2026-12-01T10:00:00Z","session":"75fd92b1-c98f-4707-9f25-a963e0917583","tool":"Edit","ref":"internal/foo.go"}]},"laterCorrections":{"checked":true,"commits":[{"sha":"20e561fdc68","subject":"Fix x (#20467)","date":"2026-12-05","files":["apps/foo/bar.ts"]}],"unmatchedPRs":[]}}
```

- `elapsedSeconds` is a span: for each session, the time from its first to its
  last transcript record, summed over sessions. Idle time inside a session
  counts, so do not compare it across runs of different lifetimes.
  `activeSeconds` is the working time: all record timestamps from every listed
  session and its subagents, sorted, with the gaps of at most 15 minutes
  between consecutive records summed. Prefer it for timing comparisons.
- `leadEdits` counts only top-level (lead) transcripts, not `subagents/`:
  Edit, Write, and NotebookEdit calls, plus Bash calls that write repo files
  (`sed -i`, `perl -pi` or `-0pi`, `>` or `>>` redirects into the worktree,
  `tee`, `git commit`). `ref` is the file or command, at most 200 characters.
- `laterCorrections`: for each PR in the initiative, find its merge commit on
  the repo's default branch by `(#<n>)` in the subject, using local git only.
  A correction is a later commit within 30 days that changes a line the merge
  commit added. Edits to the release version files
  (`.claude-plugin/marketplace.json`, `.claude-plugin/plugin.json`,
  `.codex-plugin/plugin.json`, `bin/ateam.version`) are not tracked, so a later
  version bump is not a correction. `checked` is false when the repo is not on
  this machine, a PR's merge commit is not found, or a git command fails.
  Corrections found for the other PRs are still listed. `unmatchedPRs` lists
  PR URLs whose merge commit was not found, and `error` (present only on
  failure) holds the first git error.
- `missingTranscripts` lists sessions with no transcript on this machine.

Exit status is 0 when every id was graded. Otherwise the exit status is
nonzero and stderr has one line per failed id.

### Setup stamp

The agent-teams setup hook writes this line to the hook log so a run records
which plugin it used:

```
plugin-root <path> version=<ateam.version> head=<git sha of the plugin root's checkout|unknown>
```

## CLI reference

```
scripts/eval run --task <path> --config <name>             dispatch a DRI run under a frozen preset, print its RunID
scripts/eval run --task <path> --model <m> [--advisor <a>]  dispatch a DRI run under an ad hoc model/advisor pair
scripts/eval collect <RunID>                                assemble metrics+judge, push to Langfuse if configured
scripts/eval push <RunID>                                   push a previously collected result to Langfuse
scripts/eval clean <RunID>                                  remove the run's leftover fixture worktree/branch
scripts/eval task-check <task.json>                         free: prove the pass check fails at start and passes at fix
scripts/eval grade <initiative-id>...                       free: cost, lead edits, later corrections from transcripts and git
```

`eval run` takes exactly one of two mutually exclusive forms for selecting a
config — using both is an error:

- **`--config <name>`** — one of the frozen v1 registry in
  `cmd/eval/main.go`: `opus-noadvisor`, `sonnet-advisor`.
- **`--model <m> [--advisor <a>]`** — sets the DRI model and advisor axes
  independently, for any pair not in the frozen registry. `--model` alone
  turns the advisor off; `--advisor` without `--model` is an error (explicit
  beats a hidden default). `<m>`/`<a>` are passed through to `ateam dispatch`
  unvalidated — dispatch owns rejecting an unknown model. The resulting
  `ConfigFingerprint.Name` is derived as `<model>-noadvisor` or
  `<model>-advisor:<advisor>`.
