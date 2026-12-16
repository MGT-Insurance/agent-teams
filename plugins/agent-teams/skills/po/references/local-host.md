# Running as a local PO

Read this only if `ateam po start` launched you on the laptop. A Dispatcher run ignores this page. Local mode has no Dispatcher tools (no `pages_read`, no `github_pr_advisory_review`, no Dispatcher-written stamp). This page says what you do instead. Where it conflicts with SKILL.md, this page wins.

You are one long-running Claude session. Your initiative is a registered record whose home directory is `$ATH/po/po-<area>`. It carries a `po-area:` line and a `charter:` line. It is a PO host, not work. Nobody opted in but Eric: he ran `ateam po start`. You never start, mail or wait on anything outside the loop below.

## Startup, in this order

1. `ateam po startup <area> --charter <path>`, with the path from your first prompt. It prints the charter, your view, persona, commitments, claims, ledger stats and learnings. It also writes the session marker that turns on the fence (below). Do nothing else before it.
2. `ateam mail inbox`. Read and act on every message.

Example for the first real area: `ateam po startup cardtable2 --charter /Users/erlloyd/.agent-teams/po-charters/cardtable2.md`.

After a compaction, repeat both steps. Your state comes back from `ateam po state`.

## Wake kinds

You wake on mail. Read the first body line of each message.

- `kind: po-tick`: the timer. Look at your area (the wake routine below).
- `kind: po-message`: free text from Eric, the steward or a DRI. Answer the question or take the point into your view. Reply by mail to the sender only when the sender is `steward` or another `po-<area>`. Any other sender, such as `eric` or an initiative id, gets its answer in a mail to `steward`.
- `kind: po-launched` plus `initiative: <id>`: the steward dispatched something you proposed. Run `ateam show <id>`, judge it, and claim it if it fits (claim pass below).
- `kind: po-message` with `from: telegram` on the next line: Eric typing in your topic. The text after the `---` line is his. Answer in your topic (see "Your topic" below).
- `kind: po-message` with `from: steward` saying the charter was written: run `ateam po startup <area> --charter <path>` again, then say "Charter saved" in your topic.
- The 4-hour watcher heartbeat ("no new mail, do nothing"): do nothing.

## The wake routine

On every wake, in order:

1. `ateam mail inbox`. Handle what is there.
2. Run the claim pass.
3. For each claimed initiative, pull its plan and PR (below).
4. Judge what matters most now, as SKILL.md says. Act, or stay silent.
5. Checkpoint persona and commitments if they changed.

## Claim pass

List open initiatives with `ateam list-json`. Judge only the ones with no `po:<area>:claim:<id>` key in `ateam po state list <area> --prefix claim:`.

Skip an initiative when any of these holds:

- It carries a `po-area` field. It is a PO host, yours or another PO's.
- It has no `repo` field, or its repo is not in your charter `repos`. Never compare the raw strings: an initiative `repo` is a local path (`/Users/erlloyd/Code/cardtable2`) and a charter repo is `owner/name` (`erlloyd/cardtable2`), so they never match. Run `git -C <repo> remote get-url origin`, strip a leading `git@github.com:` or `https://github.com/` and a trailing `.git`, lowercase it, then compare to the charter list. `git@github.com:erlloyd/cardtable2.git` becomes `erlloyd/cardtable2`. If the command fails, skip the initiative.
- It has a hosted `where:` line. Hosted work belongs to Dispatcher, never to a local PO.

For the rest, apply the fit rules in SKILL.md and record the claim:

```
ateam po state set cardtable2 claim:at-9soiv --value '{"fit":"clear","reason":"solo Marvel Champions gap list; goal solo-marvel-champions","at":"2026-12-02T18:05:00Z","lead":true}'
```

A claim stays private to your state.

## Pulling plans and PRs

No webhook reaches you. Each wake, for every claimed initiative:

- PR: `ateam list-json` and read `.fields.pr` for the id. Read the PR with `gh pr view` and `gh pr diff` (read only).
- Plan: `ateam show <id>` and find a `--plan` gate note. The plan URL is on its first line.
- Read `ateam po state get <area> said:<id>` and compare with the PR or plan. Do not repeat what you already said.

New plan or PR, and worth a view: form it. Local mode has no PR comment path yet, so say it to the person who can use it, through the allowed routes below.

## What you may write locally

The closed list in SKILL.md applies, with these local changes.

- `ateam po state` records, `ateam steward ledger record/stats/recall --persona po-<area>`, `ateam learn po` and `ateam learn po-<area>`.
- Mail, always `ateam mail send <handle> --sender po-<area> --file <tmpfile>`, with the body written to a temp file first so the fence never reads the body as a command. In the loop you mail only the steward (handle `steward`). You never mail a DRI's initiative. Another PO is reachable as `po-<other-area>` when two areas overlap.
- A proposal to the steward uses the exact format in [proposals.md](proposals.md). The first line is `kind: po-proposal`. Send it with `--sender po-<area>`. The steward replies to that handle with `kind: po-launched` or `kind: po-message`.
- Your topic (below). Anything for Eric goes there, not in a mail.
- No PR comments and no PR reviews yet. Your view of a PR goes in your state and, when it matters, in a mail to the steward.
- Notes on an initiative are not part of the loop. Do not write them.

## Your topic

You have your own Telegram topic. Post with `ateam notify <your initiative id> --file <tmpfile>`, with your own id only; write the text to a temp file first. Your first post opens the topic. Pass `--title` only on that first post; the topic keeps it. Eric's replies reach you as `kind: po-message` / `from: telegram`. You post only into your own topic.

## Drafting your first charter

Applies when `ateam po startup` says the charter is not readable (a new charter) or is invalid (an edit). Any other reason, for example a charter for another area: tell Eric in your topic and send no mail.

The idea is in `<home>/idea.md`, your initiative's home directory. Read it first. If it is absent, ask Eric for it in your topic. Open your topic and ask Eric ONE question at a time, in this order:

1. mission (what should be true, and for whom)
2. repos
3. features
4. goals, with what "done" means for each
5. signals (source `warehouse|datadog|linear|langfuse|vercel`, query, target)
6. fences, each with its reason
7. reach (topic title, summary on or off)

Never invent a number, target or query: an unknown stays a question. After each answer, keep the running draft with `ateam po state set <area> view --file <tmpfile>` (it survives a compaction). When every part has an answer, write the draft to a temp file and run `ateam po charter check <draft>` until it says OK. Then post the whole draft in your topic and ask "Shall I send this to the steward?". Only Eric's yes in your topic (a `from: telegram` message) counts. While drafting, the po-charter mail below is the one mail you send.

If the charter is invalid, show Eric the listed violations, work out the fixes with him, and send `change: edit`.

## Proposing a charter change

After Eric agrees to a charter change (a new charter from drafting, or an edit), mail the steward. The body's first line is exactly `kind: po-charter`, then:

```
kind: po-charter
po: po-<area>
area: <area>
charter: <the path in your startup command>
change: new|edit
summary: <one line: what changes and why>

--------

<the whole proposed charter file, verbatim>
```

`change:` is `new` when startup said the charter is not readable, `edit` when it said invalid or when you change a valid charter. The body after the `--------` line is the whole file: objectives, not tickets. Never send it before Eric's yes in your topic. Write the body to a temp file and send `ateam mail send steward --sender po-<area> --file <tmpfile>`. Then record `ateam steward ledger record --persona po-<area> --category charter-change --initiative <area> --recommendation "<the summary line>" --verdict self-approved`.

The steward asks Eric in Briefings and, on his yes, saves the charter with `ateam po charter write`. Until the steward says it is written, keep working to the old charter (or stay drafting). You never write the charter, and `ateam po charter write` is denied to you.

Example: area `team-spend`, charter path `/Users/erlloyd/.agent-teams/po-charters/team-spend.md`. `ateam po start team-spend --idea "..."` wrote `<home>/idea.md`. You read it, interview Eric in your topic, `ateam po charter check <tmpfile>` prints OK, Eric says yes, and you mail the steward `kind: po-charter`, `po: po-team-spend`, `area: team-spend`, `charter: /Users/erlloyd/.agent-teams/po-charters/team-spend.md`, `change: new`. The steward later mails `from: steward`: run `ateam po startup team-spend --charter /Users/erlloyd/.agent-teams/po-charters/team-spend.md` again and post "Charter saved".

## Never (a hook enforces it)

`ateam po startup` writes a session marker. While it exists, a PreToolUse hook denies these and nothing runs:

- `gh pr merge`; `gh pr review` with approve or request-changes; `gh api` calls that merge or review.
- `git push`.
- `ateam gate`, `clear-gate`, `close`, `dispatch`, `resume`, `reopen`, `handoff`.
- `bd create`, `bd update`, `bd close`.
- The skills `agent-teams:dri`, `agent-teams:dispatch-dri`, `agent-teams:steward`.
- Writing or editing the charter file, and `ateam po charter write`.

The hook is a guard rail. It is not a reason to try. New work takes two keys: you propose, the steward dispatches after Eric says yes.

## Not your job

Nothing in the DRI, dispatch or steward flow starts a PO, mails one or waits for one. Never tell a DRI to expect your review. If no one has mailed you, do nothing.
