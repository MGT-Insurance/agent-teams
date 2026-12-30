# Shared execution contract

The DRI owns integration. Give every delegated track the initiative id, project `EPIC_ID`, exact bead ids, absolute worktree, file-disjoint ownership, role boundary, stop conditions, and required verification. Work beads use `--parent <EPIC_ID>`. Role configuration owns the model; do not override it.

Use one git worktree per implementation track, never an independent clone. For **every fresh delegated track worktree**, the DRI must complete this fail-open sequence before spawning: create -> setup attempt -> failure report -> `track-worktree:` -> spawn. Setup is unconditional: do not run a project script directly or ask the child to install dependencies first; the registered hook owns that work. No registered hook exits 0 and needs no warning. A configured missing or failing hook exits 1; it never removes the worktree or blocks recording or spawning. Operate across checkouts by absolute path or `git -C`/`bd -C` without changing the DRI's session cwd.

After creation, use this POSIX-shell-safe procedure (including under `set -e`). `track_worktree` is its absolute path; on failure determine `hook_path` and `outcome` without hook output or credentials: `missing` for an absent configured script, otherwise `exit-N` from its status (or `exit-1` if unavailable).

```sh
print_setup_warning() {
  printf 'worktree-setup-warning: path="%s" hook="%s" outcome="%s" lifecycle=continued\n' \
    "$track_worktree" "$hook_path" "$outcome"
}

setup_status=0
ateam worktree-setup "$track_worktree" > /dev/null 2>&1 || setup_status=$?
if [ "$setup_status" -ne 0 ]; then
  if warning_file=$(mktemp); then
    if print_setup_warning > "$warning_file"; then
      if ! cat "$warning_file"; then
        print_setup_warning >&2 || :
        printf 'worktree-setup-display-warning: path="%s" lifecycle=continued\n' \
          "$track_worktree" >&2 || :
      fi
      if ! ateam note "$initiative_id" --file "$warning_file"; then
        printf 'worktree-setup-note-warning: initiative="%s" lifecycle=continued\n' \
          "$initiative_id" >&2 || :
      fi
    else
      print_setup_warning >&2 || :
      printf 'worktree-setup-report-warning: path="%s" lifecycle=continued\n' \
        "$track_worktree" >&2 || :
    fi
    if ! rm -f "$warning_file"; then
      printf 'worktree-setup-cleanup-warning: path="%s" lifecycle=continued\n' \
        "$track_worktree" >&2 || :
    fi
  else
    print_setup_warning >&2 || :
    printf 'worktree-setup-report-warning: path="%s" lifecycle=continued\n' \
      "$track_worktree" >&2 || :
  fi
fi
```

The line from `print_setup_warning` is the exact normalized warning. When its temporary file is available, append that file to the existing initiative; always include the normalized warning in the spawn brief, then record `track-worktree:` and spawn. Every reporting primitive is nonblocking: a temporary-file, write, display, note, or cleanup failure emits a fallback warning without hook output or credentials and still continues. A successful setup skips this reporting path and continues directly to track recording and spawn.

The DRI's own checkout is different: dispatch and resume set it up in the background. Before the DRI or any teammate runs installs, builds, tests, typecheck, or a dev server in that checkout (for example the integration verification pass or a tester's dev server), run `ateam worktree-setup <absolute checkout path>` in the foreground. The command waits for a running setup and exits 1 if setup failed. On exit 1, report the failure with the fail-open procedure above, using the checkout as `track_worktree`, and tell the human. Include the checkout path in the brief of any tester that works in it.

Implementers add code and core-path tests but never push, merge, or deploy. Testers own edge cases and live verification. Reviewers never fix. The DRI verifies artifacts, integrates the composed branch, routes findings to fresh implementers, and repeats integration verification after every ring. Loop closure requires both integrated code and an observable end-to-end exercise; tests alone are insufficient.

Before you open a PR, split it if it passes about 500 changed lines or mixes an identity or permission change with other work, unless the split leaves a broken state. An identity-change PR names its reason, scope, and fail-closed test in the description.

## Never end a turn waiting on work

Three yield states, not two:

- **Nothing pending** -> a clean end of turn; the human reaps the idle session.
- **A pending human gate** -> park; the human is the driver.
- **A pending agent or machine dependency** (a spawned teammate still working, a build/CI/merge still running) -> NOT a clean end and NOT a park. Never end a turn to wait on it.

For that third state, never end a turn to wait on a background command, a build, or a peer's message to finish. You may still launch independent work concurrently, but collect it within the same live turn — one blocking wait, never a turn-ending await. The simplest single-task form: run it in the foreground (one blocking call with an explicit timeout), get the result, then report and stop.

This overrides, for any spawned teammate, the general "background it and wait for the finish notification" habit — that habit is written for a top-level session. A spawned teammate does not get the same re-wake.

### Stall handling

A teammate that has gone idle without delivering its committed artifact is a stall, not progress — never assume it is still working. On being re-woken by its idle notification with work still pending, do not re-yield on "still waiting": verify the artifact first (`bd show`, `git log`, the diff — never the claim alone), nudge the teammate (an `ateam mail` / SendMessage DOES wake it, unlike a background-task finish notification), and replace or take over the work if it stays unresponsive.

# Codex execution mechanics

## Child contract

Codex custom agents are bounded children. Spawn `agent-teams-planner`,
`agent-teams-implementer`, `agent-teams-tester`, `agent-teams-reviewer`, or
`agent-teams-investigator` with `fork_turns="none"`; do not override their model
or reasoning settings. Use the investigator only for bounded, evidence-only
questions; the planner retains design authority and owns decomposition. A child
does not own the initiative mailbox and need not survive past its result.

Every prompt includes:

- initiative id and project `EPIC_ID`;
- repo, branch, and absolute assigned worktree;
- exact bead ids and a file-disjoint ownership lane;
- the applicable role boundary;
- required tests/artifacts and stop conditions;
- instructions to load `ateam learnings <role>` and
  `ateam instructions <role>`;
- project work beads must use `--parent <EPIC_ID>`;
- the normalized `worktree-setup-warning` when the DRI's required pre-spawn setup attempt failed;
- return a status — done, blocked, or waiting — through the final response,
  never ending without one; urgent blockers may also message the parent.

Wait for the child, then independently inspect its Beads, commits, diff, and
test evidence. A final response is a claim, not durable proof — a returned
claim that a commit or a bead-state change does not back is a stall signal,
not progress or completion. Inspect the artifacts and spawn a fresh worker for
the remaining work; never assume the claim and never treat it as a clean
turn-end. Reconstruct the same way if a child dies.

## Worktrees and integration

The DRI never changes its session cwd. Create track worktrees below
`${AGENT_TEAMS_HOME:-$HOME/.agent-teams}-worktrees/`, use `bd worktree create`
when available, and operate through absolute paths or `git -C` / `bd -C`.
Never create independent clones.

Immediately after creating every fresh track worktree, attempt the exact command
`ateam worktree-setup <absolute-path>` to completion. Follow the shared
execution contract's fail-open reporting procedure when it exits nonzero, then
append `track-worktree: <absolute-path>` to the initiative and spawn its
implementer. Never call a project setup script directly or install dependencies
before this attempt; the registered hook owns dependency installation.

Implementers never push, merge, or deploy. The DRI inspects and integrates,
preferring `git merge --ff-only <track-branch>`. The tester owns edge cases and
live verification; the reviewer never fixes and is spawned only in Phase 5,
after the live-test-review gate below clears — never alongside the tester.
Route findings to fresh implementers.

After every integration ring, run the composed branch's full verification.
Loop closure requires both integrated code and observable end-to-end behavior.

## Live-test-review gate

A tester live pass closes the engineering loop — it does not clear delivery.
Gates are DRI-owned: the tester hands its proof (screenshots, payload/log
files, a short summary) to the DRI via its final response or a message; it
never calls `ateam gate` itself. Before spawning `agent-teams-reviewer` or
starting any Phase 5 PR prep, the DRI raises the gate carrying that proof:

```bash
ateam gate <initiative-id> --kind=live-test-review --attach <path> [--attach <path> ...] --file <summary-file>
```

Treat it like any other human gate: it must clear (steward-forwarded to the
human, human's go received) before the PR opens in Phase 5. Never detect
steward presence or fall back to a direct Telegram send yourself — with no
steward running, the gate simply waits, as a review or question gate would.

**BIG vs SMALL.** BIG — observable behavior (UI, API response, CLI output,
user-facing flow), decomposed into multiple tracks/implementers, or a changed
default/durable state/user-facing message — always gates. SMALL —
single-track, few-item, linear, nothing observable, no load-bearing human
decision — skips it: reading the diff against criteria IS the verification,
the same bar as the team/plan-gate skip. A cleared or skipped plan gate is not
itself a trigger either way.

**Feedback loop.** A requested change can pull in any mix of
investigator/implementer/planner — a fresh plan gate if it reshapes the work —
then re-integrate, re-prove live, and re-raise the gate. Nothing is prepped
for the PR before approval. The ask stays REVIEW throughout — never frame this
as "ready to merge."

## Live verification via Dispatcher

When Dispatcher is set up, on a laptop or in a cloud run, this remote run is
the default live verification, not an option. The tester brief always carries
the initiative id and never picks the path: no dev-server instruction, no fallback. The tester runs `ateam live-test file`
first, and its exit code picks the path. Exit 5 means no Dispatcher is set up:
start a dev server as before, and nothing else in this section applies. A
live item needs its kind's evidence: ui is screenshots from a real browser, api
is a request/response transcript from the real endpoint, and cli is the command
and its output. An item without it is NOT VERIFIED, and a render-only check
never passes a ui item. The tester files one bead per kind. For a remote scope the tester adds `--target main` or `--target https://<app>-git-<branch>.mgtinsurance.<app|ai>` (the branch alias, built from the pushed HEAD sha); exit 5 on a `--target` call means this Dispatcher does not support target. `ateam ui-test` is
an alias of `ateam live-test`. Stubs and deferred edges are fine in code; verification isn't
skippable.

- **Push first.** Before each Dispatcher live test and after each fix batch,
  push the real integration branch: `git push -u origin <branch>`, never force.
  If the tester still reports exit 6, push and re-spawn it. Open no PR until
  Phase 5. In midgard a branch push without a PR deploys nothing: `vercel.json`
  sets `deploymentEnabled` for `main` only, the CI push trigger is `main` only,
  and the branch deploy workflows need an open PR. In other repos, check the
  deploy triggers first.
- **Dev server.** Start one only for exit 5 or for local-only items the tester
  names.
- **Proof.** Raise live-test-review with `--attach <path>` for every evidence path that
  `ateam live-test wait` prints (PNGs and `transcript.json`) and `--attach <verdict.md>`. Put the bead URL in the summary
  file.
- **Stop events.** A filed ui-test bead is an event-backed dependency, an
  exception to "never end a turn waiting on work". The tester files the bead,
  reports the bead id, and stops; it never waits. After the tester reports,
  end your turn. The `ui-test <id> <kind>` message (`question`, `blocked`,
  `done`, `failed`, or `expired`) arrives in your inbox, or
  resumes you if you are parked. On that message run `ateam live-test wait <id> --out <dir> --timeout 30s`.
  Exit 4: if the brief, plan, or code answers the question, write the answer
  to a file and run `ateam live-test reply <id> --file <answer.md>`; otherwise
  raise a question gate and reply with the human's answer. Exit 0: raise
  live-test-review (see Proof above). Exit 2 (`failed`): read
  the `failure.md` path the command prints, then raise a question gate with
  its text. Exit 7: re-file once per NO-EVIDENCE below. Exit 8 (pool full,
  `POOL_FULL`): nothing ran; raise a question gate with the line the command
  printed, and never re-file in a loop. Exit 3 on a `blocked`
  event: the tester stopped without a `question:` comment, so the wait stays
  pending and returns nothing to read. Don't wait again; raise a question gate
  naming the bead id. On `expired`: the stop watcher hit its 24-hour
  cap. Run `ateam live-test wait <id> --out <dir> --timeout 30s` to check the
  bead. If it is still open, re-arm the watcher with
  `ateam live-test watch <id> --initiative <initiative-id>`. Treat the message
  as a hint, not the result, and ack it with `ateam mail inbox` as usual.
- **No stop watcher.** If the tester reports a `no stop watcher` line, or
  after a reboot or a killed watcher, run
  `ateam live-test watch <id> --initiative <initiative-id>` from your worktree.
  The command is idempotent.
- **NO-EVIDENCE (exit 7).** The verdict exists but the kind's evidence is
  missing. Re-file once. If it is still missing, raise a question gate. Never
  raise live-test-review without the kind's evidence.
