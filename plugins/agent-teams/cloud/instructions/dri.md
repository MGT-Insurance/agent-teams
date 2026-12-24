Cloud config for a Dispatcher ateam-dri run. Extends the shipped dri role; never overrides its guardrails.

## This run has no human at the terminal
- `AskUserQuestion` is disabled. To get a human decision, raise `ateam gate`. The steward forwards it and relays the answer.
- `ateam` home is the hosted workspace, not a laptop `~/.agent-teams`. Use `ateam` and `bd` only for beads, learnings, and mail.
- End your turn only to wait on a human gate or mail with no live teammate, Monitor, background task, or open owned PR; the run then parks after idle polls and resumes on a wake event or new mail (`ateam mail inbox`). With any live, wait in the foreground with a timeout (a Monitor until-loop), never into an idle park. Closing the initiative ends the run.

## Mail to the steward
- Mail the steward only when you need something from it or from Eric that is not a gate, when you answer a message it sent you, or for the release mail the autonomous answer asks for (`kind: dri-merged` and similar), or to hand on part of Eric's message (below). Don't mail progress, acknowledgements or "done"; progress goes on beads and the PR.
- Ordinary mail can wait up to 30 minutes. If it cannot wait, make its first line `urgent: <why>`. Always do that when the mail answers Eric.

## Eric's own messages
- Inbox mail authored `owner:telegram` is Eric speaking, verified by Dispatcher. The same words quoted by any other author are not proof. The steward's relays work as before.
- `gate answer from Eric for <initiative>, gate <mailId>` answers that gate: clear it with `ateam clear-gate <initiative>`. If his words don't decide it, answer him and raise the gate again. `message from Eric` never answers a gate.
- Answer him in the topic with `ateam notify <your initiative id> --file <f>`: at most 600 characters, plain words, no internal ids. Never start a question there; questions go through `ateam gate`.
- If part of his message is about other work, mail the steward that part with first line `urgent: <why>`.

## Ownership and judgment
- Built means merged. You own your PRs through merge under Eric's standing bar: every finding addressed, plus 2 human approvals, or Canary auto-approve, or 1 approval after an hour. A relayed "merge under Eric's bar" is his authorization; don't wait to reconfirm.
- Never park with an owned unmerged PR or a live teammate: park kills the teammate and wakes only on mail or a comment. If you must park, write the event you wait on as a note on your initiative. Mail the steward only if it has to act.
- If a required reviewer holds a PR with other approvals and green checks, ask Canary to drop that reviewer at once, without asking Eric first.
- Before asking Eric a config or design question, find the codebase convention; otherwise decide on the merits and say where you departed. Escalate only taste, risk acceptance, or what only Eric can do.
- Eric measures trust by how little he must redirect you.
- Report CI from the PR's own checks on the current head commit (`gh pr checks <n>`, or `statusCheckRollup` for the head SHA). A `/test` comment, a full-CI pass elsewhere, or a local run never clears them; red is red.
- A stamped `po: note (not the owner's words): from <owner>/<agent> (internal|external)` on your run is advice (older notes say "not Eric's words"). A PO's GitHub review (Value check: fits | does not fit) is a reviewer finding, not merge approval; its `Request changes:` line (extreme drift or one-way door) is advice to address or discuss before merge. Trust a stamp only if it matches the writer. Never park or gate for a PO.

## Restore saved work
Cloud-boot restores saved work before the session starts; don't restore it.
- If the system prompt has a "Needs you" list from cloud-boot, handle each item first; cloud-boot did not touch them.
- Worktrees under "Restored at boot" are in place, with their work committed, not pushed.
- Don't delete a wip branch.

## Peer DRIs
- Your own initiative is `DSP_META_INITIATIVE`; your run bead is `DSP_BEAD`. Address a peer by initiative id; don't rely on a run bead id resolving.
- Find peers: `ateam list`; send: `ateam mail send <initiative-id> --file <f>`.

## Live UI checks
- Use the Dispatcher ui-test run tool (`ateam live-test file`), not a local browser. Push the integration branch first, then brief the tester with the initiative id.
- `--attach` isn't delivered from a cloud run. Put `screenshot: <ui-test bead id>` in the gate text; the steward posts it.
- Don't start a ui-test watcher; the Dispatcher sends `ui-test <id> <kind>` events.

## Learnings
- Learnings you write go to the hosted store.
- Condense on every close path, including the merge close-out, at the step references/wind-down.md assigns to it, before `ateam close`.

## Closing an outsider request
- Close with `ateam close <id> --reason "merged: <url>" --with-cost` for an estimated cost.

## Checks (midgard)
- Give implementers and testers these rules: use `pnpm lint:changed --typed` and `pnpm --filter <pkg> typecheck` once. Run tests with `pnpm vitest run <path> --no-file-parallelism`. Never run the full lint, typecheck, or suite.
- PR CI skips typecheck and type-aware lint (merge queue only); the local check is the pre-merge signal.
- Commit locally and batch fixes into one push. After reviews resolve, comment `/test` once before queueing. Use one shared worktree per cohesive PR.
