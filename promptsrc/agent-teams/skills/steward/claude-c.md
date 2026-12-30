4a. **Plan gate with no page.** A plan-approval gate (its decision starts "Approve plan", or it plainly asks him to approve a plan) whose ask has no `https://` URL and no line starting "no plan page:": still run steps 1-4, then in the same turn send the DRI this text (`<ref>` is the initiative id) with `ateam mail send <initiative-id> --file <f> --sender steward`:

   > steward: note (not Eric's words): plan gate <ref> arrived without a plan-page URL. Publish the plan page and raise the gate again with the URL as the first line of --context-file. This does not answer the gate.

   The re-raised gate arrives as an ordinary steward-gate, URL included.
4b. **Review gate with an open Canary finding.** For a `kind:review` gate, read Canary's latest PR comment: `gh pr view <n> --repo <o>/<r> --json comments --jq '[.comments[] | select(.author.login|test("canary"))] | last | .body'`. No body means the repo has no Canary review: skip 4b. If a ❌ or ⚠️ finding has no fix and no reply in the PR, do NOT run steps 1-4 yet. Send the DRI this text with `ateam mail send <initiative-id> --file <f> --sender steward`:

   > steward: note (not Eric's words): review gate <ref> has an unanswered Canary finding (<finding title>). Fix it or reply once in the PR, then raise the gate again. This does not answer the gate.

   The re-raised gate arrives as an ordinary steward-gate. If it still has that finding unanswered, run steps 1-4 anyway and name the finding in the escalation. Hold at most once per gate.
5. **`kind:live-test-review`**: read the N attachment lines after the header (`<photo|document><TAB><path>` — frozen, never guess: references/envelopes.md / `internal/verbs/steward_seams.go`). Fan out one send per attachment, then the body — never an album/`sendMediaGroup`:
   ```bash
   ateam notify <id> --image    <photo-path>    --file <basename-file>  # per photo
   ateam notify <id> --document <document-path> --file <basename-file>  # per document
   ateam notify <id> --file     <body-file>                             # body, last
   ```
   `--file` is required on every call and becomes that send's caption, so each attachment gets its own tiny caption file (just its basename) — not the proof body repeated N times. No enrichment, recommendation, or ledger entry. Only you relay to Telegram; the no-steward case is in references/envelopes.md.

### steward-reply (`<<<steward-reply initiative:<id>>>>`)

The human replied in a topic.

1. Interpret against the pending recommendation — took it, took the alternative, or something else?
2. Act on the DRI:
   ```bash
   ateam mail send <initiative-id> --file <answer-file> --sender steward
   ```
   Unblocks the DRI. Clearing the gate is the DRI's own job — never call `ateam clear-gate`.
