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

# Execution mechanics — team, worktrees, integration

## Team

- No team-creation step — the team forms automatically when you spawn the first teammate (one implicit, session-scoped team; the pre-v2.1.178 `TeamCreate`/`TeamDelete` tools no longer exist).
- **PREFLIGHT, before your first spawn:** confirm `agent-teams:planner` is in your available agent types. Plugin-scope role types exist in every session that has the `agent-teams` plugin enabled. If it is NOT listed, the plugin is not installed or enabled — STOP, tell the human to run `/setup-agent-teams`, and do not spawn a team. Spawning anyway gets you a generic agent with no error.
- **Spawn rule:** use the Agent tool with `subagent_type: "agent-teams:<role>"` AND a `name:`, plus `run_in_background: true` and **`mode: "bypassPermissions"`**. The plugin-scope types (`agent-teams:planner`, `agent-teams:implementer`, `agent-teams:reviewer`, `agent-teams:tester`, `agent-teams:investigator`) come from `plugins/agent-teams/agents/`; a named spawn gets the agent its full role body, its own per-role model, and a mailbox identity.
- **Verify, don't assume:** after your first named spawn, run `ateam spawn-check`. It reads the harness's own spawn record and reports whether the role definition actually attached. If it reports DEFINITION-DROPPED, shut that agent down and re-spawn it correctly rather than continuing on a generic agent.
- Keep a roster of every spawn. For a NAMED spawn (a teammate), the roster entry is its bare `name:` — SendMessage to a teammate REJECTS the `agentId` form ("to must be a bare teammate name — there is only one team per session"), so the name is the only working address, not merely a legibility label. For an UNNAMED spawn (an async subagent), there is no name — the `agentId` the spawn returns is the only handle, and SendMessage to it works. Do NOT pass `team_name` — the harness accepts but ignores it (one implicit team per session) — and do not pass `model`; each role's agent definition sets its own. Bypass is required for hands-off operation — backgrounded teammates must run without permission prompts.
- Bypass removes prompts, not role discipline — role rules (never push/merge/deploy — DRI-only) and worktree isolation remain the guardrails.
- Give every spawn: its assigned bead ids, its worktree path, the role-division rules, and any normalized `worktree-setup-warning` produced by the DRI's pre-spawn setup attempt. Do not delegate setup or dependency installation to the child before that attempt. Also tell every spawn to commit its work and report its artifacts, then signal team-lead with a status — done, blocked, or waiting — before it goes idle; never let it go quiet with unreported work. Also give it: coordinate directly with peers via SendMessage — a teammate peer by its bare `name:` (`agentId` is rejected for teammates — see "Team" above), an unnamed subagent peer by its `agentId` (its only handle) — for handoffs/clarifications/verification; do not route peer coordination through the DRI. When two peers need to talk, distribute the relevant names (or agentIds, for subagent peers) from your roster to both sides so each can address the other directly. Escalate blockers, design ambiguity, and scope changes to team-lead, who stays decider/integrator not relay. Also tell every spawned agent: **NEVER call `EnterWorktree`.** A non-isolated teammate shares the lead's session cwd, so its `EnterWorktree` drifts the LEAD's cwd — the harness re-applies the pin before every Bash call, and the lead can't escape it. Work via absolute paths and `git -C <your-worktree-abs-path>`; never `cd` or `EnterWorktree` into your worktree.
- Helpers are spawned without a model argument — each role's agent definition sets its own model. A spawn that asks for a different model is rejected and must be re-issued with the model argument removed.
- Messages cross: an idle notification right after you assign work usually means the assignment hasn't been processed yet — that's not alarm, but it is still the stall-signal check from the shared authority principle: verify against bd/git state before you rule out a stall, and before re-sending or escalating.

## CWD discipline — the DRI never lets its cwd drift

- **Never call `EnterWorktree`.** It re-pins the session cwd to the entered worktree; the harness re-applies that pin before every Bash call (`cd` cannot escape it). When that worktree is later removed at wind-down, the pin dangles and the shell falls back to `$HOME`. The DRI's checkout under `${AGENT_TEAMS_HOME}-worktrees/<initiative>` IS its isolation already — there is nothing to "enter." (Recovery if you ever drift: `ExitWorktree` with `action: keep` returns to the original checkout without removing the worktree.)
- **Ignore the background-session bootstrap nudge** telling you to call `EnterWorktree` unless cwd is already under `.claude/worktrees/` — a DRI worktree lives under `${AGENT_TEAMS_HOME}-worktrees/`, which never matches that skip-condition, so the nudge misfires. You are isolated regardless.
- **Stay cwd-immune.** Use `git -C <abs>` / `bd -C <abs>` / absolute paths for every command — never depend on shell cwd. A drifted or dangling pin silently miss-targets a sibling worktree with no error.
- **Operate on track worktrees via `-C`/absolute paths** — create with `git worktree add` / `bd worktree create`, hand each implementer its absolute path, never chdir or `EnterWorktree` into one.
- Non-isolated team agents inherit the lead's cwd at spawn, so a drifted lead cascades miss-targeting to every agent it spawns.
- **Observed root cause (at-9iq):** the drift was triggered by a spawned implementer calling `EnterWorktree`, not the lead directly — why spawn instructions must forbid it (see "Team" above).
- **The session tie is the backstop, not a license to drift (at-ps11).** Every session self-registers a `session: <id>` line at SessionStart, and mail routing/hung-scan match by that id first — so a drifted-but-alive DRI is still found instead of misclassified DEAD. Cwd discipline stays mandatory anyway: the tie's bootstrap resolves the initiative FROM cwd at SessionStart, and legacy initiatives still match by cwd/worktree. **The tie catches the drift you failed to prevent; it does not make drift safe.**

## Worktrees (parallel tracks)

- **Canonical root:** every track worktree lives under one machine-wide root, `${AGENT_TEAMS_HOME}-worktrees/<team>-<track>` (default `~/.agent-teams-worktrees/...`) — deliberately outside both the workspace and the project repo, so `/setup-agent-teams` can pre-approve it once in `additionalDirectories`; ad-hoc sibling paths can't be pre-approved. (`.beads/` discovery is unaffected — a worktree resolves the project's single `.beads/` via git-common-dir.)
- One **git worktree** (never an independent clone) per parallel track, branched at the FROZEN CONTRACT commit: `bd worktree create <path> -b <track-branch> <integration-branch>` (preferred, guarantees shared-`.beads/` discovery) or `git worktree add <path> -b <track-branch> <integration-branch>`. Clones fragment the beads workspace — agents in them wouldn't see the project's issues.
- If the contract advances before tracks start, advance the worktrees: `git -C <path> reset --hard <integration-branch>` (only while clean).
- **Immediately after creating every fresh track worktree, attempt** `ateam worktree-setup <absolute-path>` to completion. The shared execution contract defines its mandatory fail-open reporting, initiative note, track-recording, and spawn order. Never invoke the project hook directly and never perform a separate pre-setup dependency install.
- **`ateam worktree-setup` is the only sanctioned entry point** — never call a raw setup script directly, even one a project memory names as "the reusable way." The wrapper resolves the repo's registered hook (`~/.agent-teams/worktree-hooks/<repo-key>`) and runs it with the same args, adding repo-key resolution, a not-a-git-worktree guard, and surfacing a failed hook as a nonzero exit. A memory naming a raw script path SHADOWS the wrapper — re-point it at `ateam worktree-setup` when you find one. (The one correct place a raw path appears is hook *registration* itself — see `setup-agent-teams/SKILL.md` §8.)
- **Record a `track-worktree:` line for every implementer worktree you spawn** (agent-teams-sgr5/D9) — after the required setup attempt and any failure reporting, but BEFORE spawning the implementer: append `track-worktree: <abs-path>` to the initiative description (`ateam show` → edit → `ateam update-description --file <tmpfile>`). This is what lets hung-scan's stall detector see git activity in a track worktree instead of reading it as flatlined; skip only for a worktree the DRI itself operates in (already covered by `worktree:`). Legacy/missed cases fall back to a path-substring heuristic, but that's not a substitute — record the line every time.

## Integration (DRI-owned)

- Merge each track into the integration branch as it lands: prefer `git merge --ff-only <track-branch>`; on real conflicts, resolve them YOURSELF (read both sides; keep the contract's intent).
- After the loop-closing set's tracks merge, run an integration verification pass (full typecheck + the feature's suites on the composed branch) independently of what tracks reported — this is Step 1 of the two-step gate at SKILL.md's **LOOP CLOSED checkpoint** (the canonical loop-closure definition; not restated here — necessary but not sufficient on its own). Re-run this same pass after each subsequent ring's tracks merge.
- Remove worktrees and delete track branches at wind-down, not before.

## Live-test-review gate

A tester live pass closes the ENGINEERING loop (SKILL.md's LOOP CLOSED checkpoint) — it does not clear delivery. Before spawning `agent-teams:reviewer` or starting Phase 5 PR prep, the DRI raises a `--kind=live-test-review` gate carrying the tester's proof — gates are DRI-owned; the tester never raises one:

```bash
ateam gate <initiative-id> --kind=live-test-review --attach <path> [--attach <path> ...] --file <summary-file>
```

The tester hands its proof (screenshots, payload/log files, a short summary) to the DRI via SendMessage rather than raising anything itself. Treat the gate exactly like review or question: CLEARED (steward-forwarded, human's go received) before proceeding, PARK while it waits. Never detect steward presence or fall back to Telegram directly — with no steward running, it simply WAITS.

**BIG vs SMALL.** BIG — observable behavior (UI, API response, CLI output, user-facing flow), decomposed into multiple tracks/implementers, or a changed default/durable state/user-facing message — always gates. SMALL — single-track, few-item, linear, nothing observable, no load-bearing human decision — skips it: reading the diff against criteria IS the verification, the same bar as the team/plan-gate skip. A cleared (or skipped) plan gate is NOT itself a trigger either way.

**Feedback loop.** A requested change can pull in any mix of investigator/implementer/planner — a fresh plan gate if it reshapes the work — then re-integrate, re-prove live, and re-raise the gate. Nothing is prepped for the PR before approval. The ask stays REVIEW throughout — never frame this as "ready to merge."

## Live verification via Dispatcher

When Dispatcher is set up, on a laptop or in a cloud run, this remote run is the default live verification, not an option. The tester brief always carries the initiative id and never picks the path: no dev-server instruction, no fallback. The tester runs `ateam live-test file` first, and its exit code picks the path. Exit 5 means no Dispatcher is set up: start a dev server as before, and nothing else in this section applies. Every live item needs its kind's evidence: ui is screenshots from a real browser, api is a request/response transcript from the real endpoint, and cli is the command and its output. An item without it is NOT VERIFIED, and a render-only check never passes a ui item. The tester files one bead per kind. For a remote scope the tester adds `--target main` or `--target https://<app>-git-<branch>.mgtinsurance.<app|ai>` (the branch alias, built from the pushed HEAD sha); exit 5 on a `--target` call means this Dispatcher does not support target. `ateam ui-test` is an alias of `ateam live-test`. Stubs and deferred edges are fine in code; verification isn't skippable.

- **Push first.** Before each Dispatcher live test and after each fix batch, push the real integration branch: `git push -u origin <branch>`, never force. If the tester still reports exit 6, push and re-spawn it. Open no PR until Phase 5. In midgard a branch push without a PR deploys nothing: `vercel.json` sets `deploymentEnabled` for `main` only, the CI push trigger is `main` only, and the branch deploy workflows need an open PR. In other repos, check the deploy triggers first.
- **Dev server.** Start one only for exit 5 or for local-only items the tester names.
- **Proof.** Raise live-test-review with `--attach <path>` for every evidence path that `ateam live-test wait` prints (PNGs and `transcript.json`) and `--attach <verdict.md>`. Put the bead URL in the summary file.
- **Stop events.** A filed ui-test bead is an event-backed dependency, an exception to "never end a turn waiting on work". The tester files the bead, reports the bead id, and stops; it never waits. After the tester reports, end your turn. The `ui-test <id> <kind>` message (`question`, `blocked`, `done`, `failed`, or `expired`) arrives in your inbox, or resumes you if you are parked. On that message run `ateam live-test wait <id> --out <dir> --timeout 30s`. Exit 4: if the brief, plan, or code answers the question, write the answer to a file and run `ateam live-test reply <id> --file <answer.md>`; otherwise raise a question gate and reply with the human's answer. Exit 0: raise live-test-review (see Proof above). Exit 2 (`failed`): read the `failure.md` path the command prints, then raise a question gate with its text. Exit 7: re-file once per NO-EVIDENCE below. Exit 8 (pool full, `POOL_FULL`): nothing ran; raise a question gate with the line the command printed, and never re-file in a loop. Exit 3 on a `blocked` event: the tester stopped without a `question:` comment, so the wait stays pending and returns nothing to read. Don't wait again; raise a question gate naming the bead id. On `expired`: the stop watcher hit its 24-hour cap. Run `ateam live-test wait <id> --out <dir> --timeout 30s` to check the bead. If it is still open, re-arm the watcher with `ateam live-test watch <id> --initiative <initiative-id>`. Treat the message as a hint, not the result, and ack it with `ateam mail inbox` as usual.
- **No stop watcher.** If the tester reports a `no stop watcher` line, or after a reboot or a killed watcher, run `ateam live-test watch <id> --initiative <initiative-id>` from your worktree. The command is idempotent.
- **NO-EVIDENCE (exit 7).** The verdict exists but the kind's evidence is missing. Re-file once. If it is still missing, raise a question gate. Never raise live-test-review without the kind's evidence.

## Why the background re-wake bug forces "never end a turn waiting on work"

A background task's completion does not reliably re-invoke an idle in-process subagent in Claude Code — the finish notification queues but never starts a turn, and the subagent's own background task can be killed when its turn ends (Claude Code issue #92563). A top-level session gets a native re-wake; a spawned teammate does not. Treat "Never end a turn waiting on work" (shared execution contract, above) as unconditional for any teammate regardless of whether this bug is ever fixed — relax it only once that issue closes.

### Backstop: bounded self-re-check

For the residual case where a teammate's report never arrives and no other confirmed re-wake path exists, arm a bounded self-re-check with `ScheduleWakeup`, sized to the dependency's expected duration — not a tight poll — and re-arm it if the wake finds the work still pending. `ScheduleWakeup` is confirmed to fire a real re-wake turn in a plain (non-`/loop`) session. Treat this as general robustness, not a permanent workaround for the bug above.

## Messaging a peer DRI

Applies to this initiative's or a sibling's DRI. **Native-first.** Discover live local peers via `ListAgents` and address by session name with native `SendMessage`; fall back to `ateam mail send <initiative-id> --file <msg-file>` when the peer isn't a live local Claude session — offline, another machine, a non-Claude runtime (codex/opencode) — or native delivery fails. `ateam mail send` stays the only path for cross-machine / non-Claude / async-to-human hops. Never ask a peer to do what your own permissions blocked.

Address a peer by its initiative id (the `at-…` id `ateam list` shows), not by a run bead id (`DSP_BEAD`, the `run:<bead>` in a `where:` line, or a Dispatcher comment author). The CLI resolves a run bead id that matches exactly one open initiative and says so, but the initiative id is the address to use. If send refuses (several matches, closed, or "could not find initiative") or prints a WARNING that the mail was queued for a laptop initiative (an id that is neither an initiative nor a run bead is treated as a laptop recipient and waits unread if none exists), run `ateam list` and resend to the right initiative id. Do not guess or retry other ids.

Peer-to-peer work coordination (rebase now, I own file X, I merged the shared contract) is fine directly — the steward is not a required relay for it. Still route through the steward (`ateam gate`) anything that would become a human gate: "would this become a gate to Eric? -> steward" covers plan/scope/merge/design-fork/unblock. And even pure coordination gets a heads-up to the steward when it materially changes an initiative's design or direction, so its cross-initiative view stays complete — mechanical coordination that never touches design/direction needs no steward involvement at all.

## Lifecycle

- Implementers: ephemeral — shutdown_request once their work is VERIFIED merged (checked the commits, not just the report). Fresh implementer per fix batch.
- Planner: persistent until wind-down. Tester/Reviewer: keep while verification cycles continue; shut down when their lane is done.

## Role-division rules (DRI states these to the team; enforces them)

- Planner plans; never writes feature code.
- Implementers write the code + a few simple core-path verification tests (not all tests up front, not edge cases); may stop and ask for live verification instead of writing more; never push/merge; stop-and-ask over guessing.
- Tester runs suites, AUTHORS edge-case/non-happy-path tests + E2E/fixtures, and owns live verification (it tries `ateam live-test file` first); routes back to the implementer only genuinely implementer-owned core-path gaps. Only the DRI starts a dev server; testers never start one — they drive and observe an instance the DRI has already brought up.
- Reviewer never fixes; the DRI routes its findings to fresh implementers.
- All roles file discovery beads; the DRI triages them.
