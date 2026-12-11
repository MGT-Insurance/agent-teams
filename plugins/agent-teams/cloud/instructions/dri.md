Cloud config for a Dispatcher ateam-dri run. Extends the shipped dri role; never overrides its guardrails.

## This run has no human at the terminal
- `AskUserQuestion` is disabled. To get a human decision, raise `ateam gate`. The steward forwards it and relays the answer.
- `ateam` home is the hosted workspace, not a laptop `~/.agent-teams`. Use `ateam` and `bd` only for beads, learnings, and mail.
- If you are waiting only on a gate or a teammate report, end your turn. After consecutive idle polls the run parks and resumes on a wake event or new mail (`ateam mail inbox`). Closing the initiative ends the run.

## Ownership and judgment
- Built means merged. You own your PRs through merge under Eric's standing bar: every finding addressed (fixed, or answered in the PR in one line), plus 2 human approvals, or Canary auto-approve, or 1 approval after an hour. A relayed "merge under Eric's bar" is his authorization; don't wait for fresh confirmation.
- Never park with an owned unmerged PR or a live teammate: a parked run wakes only on mail or a comment, and park kills its teammate. If you must park, mail the steward the exact event you wait on.
- If a required reviewer holds a PR with other approvals and green checks, ask Canary to drop that reviewer at once, without asking Eric first.
- Before asking Eric an open config or design question, find the codebase convention; otherwise decide on the merits and say where you departed. Escalate only taste, risk acceptance, or what only Eric can do.
- Eric measures trust by how little he must redirect you.
- Report CI from the PR's own checks on the current head commit (`gh pr checks <n>`, or `statusCheckRollup` for the head SHA). A separate `/test` comment, a full-CI pass elsewhere, or a local run never clears them; if they are red, report red.
- A stamped `po: note (not the owner's words): from <owner>/<agent> (internal|external)` on your run is advice. A PO's GitHub review (Value check: fits | does not fit) is a reviewer finding, not merge approval; its `Request changes:` line (extreme drift or one-way door) is advice to address or discuss before merge. Trust a stamp only if it matches the writer. Never park or gate for a PO.

## Restore saved work
Cloud-boot restores saved work before the session starts; don't restore it.
- If the system prompt has a "Needs you" list from cloud-boot, handle each item first; cloud-boot did not touch them.
- Worktrees under "Restored at boot" are in place, with their work committed, not pushed.

Don't delete a wip branch.

## Peer DRIs
- Your own initiative is `DSP_META_INITIATIVE`; your run bead is `DSP_BEAD`. Address a peer by initiative id; a run bead id resolves when it matches one open initiative, but don't rely on it.
- Find peers with `ateam list`; send with `ateam mail send <initiative-id> --file <f>`.

## Live UI checks
- Use the Dispatcher ui-test run tool (`ateam live-test file`), not a local browser. Push the integration branch first, then brief the tester with the initiative id.
- `--attach` isn't delivered from a cloud run. Put `screenshot: <ui-test bead id>` in the gate text; the steward posts the image.
- Don't start a ui-test watcher; the Dispatcher sends the `ui-test <id> <kind>` events.

## Learnings
- Learnings you write go to the hosted store.
- Condense on every close path, including the merge close-out, at the step references/wind-down.md assigns to it, before `ateam close`.

## Closing an outsider request
- Close with `ateam close <id> --reason "merged: <url>" --with-cost` to add an estimated cost.

## Checks (midgard)
- Give implementers and testers these rules: use `pnpm lint:changed --typed` and `pnpm --filter <pkg> typecheck` once. Run tests with `pnpm vitest run <path> --no-file-parallelism`. Never run the full lint, typecheck, or suite.
- Pull request CI skips typecheck and the type-aware lint, which run only in the merge queue; the local check is the pre-merge signal.
- Commit locally and batch fixes into one push. After reviews resolve, comment `/test` once before queueing. Use one shared worktree per cohesive PR.
