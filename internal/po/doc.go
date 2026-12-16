// Package po holds the FROZEN contract for agentic product owners (POs).
//
// Bead agent-teams-9yj.1 freezes the shapes below so the PO tracks
// (9yj.2 charter check, 9yj.3 state, 9yj.4 ledger, 9yj.5 startup, 9yj.6 skill,
// 9yj.10.x, 9yj.11 and the Dispatcher handoffs 9yj.8, .9, .12) can run in
// parallel and file-disjoint. Changing anything here needs the planner and
// team-lead, never a sibling track. This package declares types and constants
// only; it has no logic.
//
// With no PO defined, nothing in agent-teams changes: no extra gates, no new
// required fields, no new notifications, and every existing ateam verb prints
// what it printed before. The only additions are the "po" command group, the
// "po" skill and the types here.
//
// # 1. Charter format
//
// A charter is a markdown file with YAML front matter. The prose after the
// front matter is context only; nothing parses it. Location: a path given by
// --charter (ateam po startup <area> --charter <path>), not any one owner's
// folder. Front matter keys (see Charter in
// types.go):
//
//	area        kebab-case area name
//	mission     one-paragraph mission
//	repos[]     repos the area covers
//	features[]  {id, name, match{words[], repos[], paths[], services[]}}
//	goals[]     {id, title, done, signals[] (signal ids)}
//	signals[]   {id, title, source: warehouse|datadog|linear|langfuse|vercel,
//	            query, target?{op: >=|<=, value}}
//	fences[]    {what, reason}
//	reach       {topic_title, summary: bool (default false)}
//	watch[]     {repo: GitHub owner/name, paths[]: path globs, "**" = the
//	            whole repo}; optional. A PO lists a repo here to opt in to
//	            broad PR notices for it. Omit the key for no broad notices.
//
// Validation rules (checked by `ateam po charter check`, bead 9yj.2):
//
//   - at least one goal;
//   - every goal signal id resolves to a signals[] entry;
//   - no task backlog key (a charter is not a task list);
//   - ids are unique (features, goals and signals each);
//   - unknown-key: a top-level key outside the list above is reported, with a
//     "did you mean" hint when within edit distance 2 (a misspelled "watch"
//     would otherwise be silently ignored); backlog keys keep backlog-key;
//   - watch-repo: each watch repo is a non-empty owner/name (no spaces or
//     newlines);
//   - watch-paths: each watch entry has at least one path, none empty, none
//     absolute, none containing "..", none containing a newline ("**" is
//     allowed);
//   - watch-duplicate: a repo appears once in watch;
//     (a watch repo need not be listed in repos[]; a PO may watch other repos);
//
// Rulings (Eric): no separate area-scoping field beyond the match rules; judgment
// over timers.
//
// # 2. PO agent definition (consumed by the Dispatcher handoff bead 9yj.8)
//
// There is ONE PO agent definition, shared by every area, with one long-lived
// instance per area. The definition lives in the owner's own agent folder,
// never in Dispatcher's shared agents/, and is not duplicated per area:
//
//	model            anthropic/claude-opus (exact id per the Dispatcher catalog)
//	budget_usd_per_day  20 (advisory per instance; the anchor bead's budget:
//	                 header overrides it)
//	thread           continuous, keyed per instance
//	cli_allow        ateam po startup, ateam po state, ateam po charter check,
//	                 ateam list, ateam show, ateam learn po,
//	                 ateam learn po-{instance},
//	                 ateam steward ledger record/stats/recall
//	                 --persona po-{instance}
//	                 ({instance} is filled by Dispatcher with the area, so an
//	                 instance cannot touch another area's records)
//
// An instance is anchored on one long-lived bead of type po-area with headers:
//
//	area:     kebab-case area name (the instance key)
//	charter:  path to the area's charter file (see section 1)
//	budget:   optional USD per day, overriding the default
//
// Instance rules:
//
//   - Dispatcher derives the instance name po-<area> from the instance key,
//     for the stamp (from <owner>/po-<area>) and for command scoping.
//   - The instance's startup is "ateam po startup <area> --charter <path>";
//     both values are taken from the anchor bead. --charter is required.
//   - Fresh sessions follow Dispatcher's existing continuous-session rules (a
//     tripped cap, a config change, or a timed-out session restarting under
//     the same key). There is no custom schedule. Each fresh session runs
//     startup and reloads the records in section 3.
//   - Nothing important lives only in the transcript: the instance writes its
//     view, persona and commitments to the records in section 3 and reloads
//     them at startup.
//   - Closing the anchor bead retires the instance.
//
// One PO Telegram group with one topic per PO on the existing bot (topic
// title from the charter reach.topic_title).
//
// # 3. Per-PO state and ledger keys (hosted store)
//
//	po:<area>:claim:<initiative-id>  -> {fit: clear|possible, reason, at, lead: bool}
//	po:<area>:said:<initiative-id>   -> [{to: dri|steward|eric, at, gist}]
//	po:<area>:reading:<feature-id>:<signal-id>:<rfc3339> -> {value, source, note}
//	po:<area>:view                   -> markdown
//	po:<area>:persona                -> markdown (the instance's own voice,
//	                                    working style and the owner's standing
//	                                    preferences)
//	po:<area>:commitments            -> markdown (open promises and waits)
//
// Ledger key prefix: poledger.<area>. (the steward stays stewardledger.).
//
// New ledger categories: nudge, impact-call, new-work, bold-proposal,
// overlap-call, charter-change, claim, plan-feedback, pr-fit.
//
// Learnings roles: po (shared by every PO) and po-<area>.
//
// # 4. Frozen comment prefix
//
// Every PO-authored comment on an initiative or PR starts with exactly:
//
//	po: note (not the owner's words):
//
// Readers also accept the legacy "po: note (not Eric's words):" (CommentPrefix).
//
// # 5. Command group (internal/verbs/po_kong.go)
//
// Kong group "po": charter check, state get|set|list, startup. Each Run
// delegates to a function in its own file (po_charter_run.go, po_state_run.go,
// po_startup_run.go); until the owning bead lands the function returns
// "not implemented".
//
// # 6. Frozen skill layout
//
//	promptsrc/agent-teams/skills/po/SKILL.md          owned by 9yj.6; links
//	promptsrc/agent-teams/skills/po/references/vision.md      (9yj.10.2)
//	promptsrc/agent-teams/skills/po/references/proposals.md   (9yj.10.2)
//	promptsrc/agent-teams/skills/po/references/plans-and-prs.md (9yj.11)
//
// The manifest entry skill.po in promptsrc/agent-teams/manifests/skills.json
// is added by this bead; 9yj.6 owns the SKILL.md body (this bead ships a
// placeholder body so prompt-sync check passes).
//
// # 7. PO-to-steward proposal mail
//
// A mail bead assigned to agent:steward whose body starts with the header
// line "kind: po-proposal", followed by the fields repo:, problem:, goal:,
// evidence: and po: (one per line), then a line "---", then free text. The
// steward side is bead 9yj.10.3.//
// # 8. Stamp line
//
// The first line of every PO note, review body and relayed note names its
// writer (see stamp.go; FormatStamp and ParseStamp are the only writer and
// reader):
//
//	po: note (not the owner's words): from <owner>/<agent> (internal|external)
//
// It starts with NeutralCommentPrefix byte for byte; readers also accept the
// legacy CommentPrefix ("not Eric's words"). A note with no stamp (the bare prefix) is
// a legacy note whose source is unknown: ParseStamp returns ok=false, never an
// error. <owner> is the Dispatcher handle and <agent> the agent name; each is
// lowercase alphanumeric tokens joined by "." or "-". A relayed external note
// gets a LAST line "relayed-by: steward (writer peer:<owner>/<agent>)"
// (RelayedByPrefix). A review body has line 2 "Value check: fits" or
// "Value check: does not fit", and a request-changes review may add line 3
// "Request changes: extreme drift" or "Request changes: one-way door".
//
// # 9. Local host (frozen; changing any item needs planner + DRI)
//
// A local PO is one long-running Claude session on the laptop, woken by
// ateam mail. The ten frozen items:
//
//  1. Field lines. A local PO is a registered initiative (global workspace)
//     whose description carries two field lines under the internal/initiative
//     frozen item 1 rule: "po-area: <area>" and "charter: <absolute path>".
//     "charter:" is always written at registration. With no --charter it is
//     $ATH/po-charters/<area>.md (initiative.POChartersDir). A missing file
//     means drafting mode (startup already prints "DRAFTING MODE: charter
//     <path> is not readable"). initiative.PO stays the one predicate.
//     Home dir (the "worktree:" line) is $ATH/po/po-<area>. Title is
//     "PO: <area>". No "repo:", no "branch:", no epic.
//
//  2. Accessor. initiative.PO(iss bd.Issue) (area, charter string, ok bool)
//     in internal/initiative/po.go; ok only when both lines are present and
//     area passes ValidateArea. It is the one PO-shaped predicate, like
//     initiative.ReviewPRURL. Every consumer uses it; nobody re-scans lines.
//     Shared names: initiative.POHandlePrefix ("po-"), initiative.POHomeDir
//     ("po"), initiative.POSessionsDir ("po-sessions").
//
//  3. Mail handle. "po-<area>" resolves to the id of the ONE open initiative
//     with "po-area: <area>" (zero: error "no PO for area <area>; start one
//     with ateam po start"; two: error naming both ids). A PO always sends
//     with --sender po-<area>.
//
//  4. Mail kinds (first body line): "kind: po-tick" (timer), "kind:
//     po-message" (free text, anyone), "kind: po-launched" plus "initiative:
//     <id>" (steward after dispatch), "kind: po-proposal" (existing, section
//     7). "kind: po-pr" and "kind: po-plan" are reserved for enhancement.
//     Also "kind: po-charter" (PO to steward, format in section 10). The
//     relay's message to a PO is "kind: po-message" / "from: telegram" /
//     "---" / Eric's text, sent with --sender telegram. The steward's
//     "charter written" reply is "kind: po-message" / "from: steward" /
//     "---" / one line.
//
//  5. Launch. Prompt "/agent-teams:po <area> --charter <path>", role po
//     (ATEAM_ROLE is an open enum), model default (driDefaultModel).
//
//  6. Verb. ateam po start <area> [--charter <path>] [--idea <text>]
//     [--supersede]. Find or register by area, then launch through
//     resumeKong. --idea writes <home>/idea.md (initiative.POIdeaFile) only
//     when the file is absent. New verb ateam po charter write
//     (--mail-id <id> | --mail <file>), exactly one: the only writer of a
//     local charter, run by the steward; it refuses when ATEAM_ROLE=po.
//     --mail-id reads the message bead's body from the workspace (no retyped
//     copy) and refuses unless the message's recorded sender is the mail's po
//     and its recorded recipient (the bead assignee) is steward.
//     --mail is the same parse from a file, for tests and manual use.
//
//     CHARTER STORAGE (ruled 2026-12-16, Eric: "I would want charters to be
//     saved in a repo"; "Not DB, repo"). A local charter is a PLAIN FILE
//     tracked by git in the workspace repo ($ATH = ~/.agent-teams, remote
//     git@github.com:erlloyd/agent-teams-memory.git) under po-charters/. It
//     is never stored in beads/Dolt, bd remember or ateam learn storage, and
//     the save never runs bd or ateam sync. The verb saves in three steps,
//     in this order:
//     (a) WRITE $ATH/po-charters/<area>.md atomically.
//     (b) COMMIT only that path in $ATH: git add -- po-charters/<area>.md,
//     then git -c commit.gpgsign=false commit --no-verify -m <msg> --
//     po-charters/<area>.md. The pathspec commit never takes any other
//     staged, modified or untracked file; --no-verify skips the beads
//     pre-commit hook (precedent internal/verbs/cloud_boot_wip.go:178).
//     (c) PUBLISH the commit.
//     SYNC BEFORE WRITE: before step (a) the verb runs git fetch origin main
//     (no hooks). If local main is behind origin/main it fast-forwards with
//     merge --ff-only (a note "synced: origin/main <short>" goes to stderr;
//     stdout is unchanged). If main has diverged or the ff fails it refuses
//     "workspace main has diverged from origin/main; sync ~/.agent-teams
//     first". A fetch failure (offline) does not refuse. An edit whose bytes
//     equal the existing charter refuses "charter unchanged".
//     The verb refuses (non-zero, nothing written) when the registered
//     charter path is not exactly $ATH/po-charters/<area>.md, when $ATH is
//     not the top of a git work tree, or when $ATH's HEAD is not main. If
//     (b) fails the file is restored to its prior bytes (edit) or removed
//     (new) and the verb refuses. Commit message: "po-charter: <area>
//     <new|edit> <sha8>", a blank line, then the mail's summary. Output
//     lines, in order: "charter: <path>", "sha256: <sha8>", "written:
//     new|edit", "commit: <short sha>", then "published: origin/main" or
//     "published: failed: <one line>". A publish failure exits 0 (the
//     charter is saved and committed locally); the steward relays that line
//     to Eric. There is no <charter>.prev file (git history holds the prior
//     version).
//
//     OPEN SEAM (the only one): PUBLISH. Default (steward-recommended,
//     pending Eric): push straight to main, git -C $ATH push --no-verify
//     origin HEAD:refs/heads/main (precedent cloud_boot_wip.go:195), no
//     retry; a non-fast-forward or a missing origin gives "published:
//     failed: <git stderr line>". The alternative (a PR Eric merges) swaps
//     that ONE function in internal/verbs/po_charter_publish.go: commit on a
//     branch po-charter/<area>-<sha8>, push it, gh pr create; the output
//     line becomes "published: pr <url>". No other file changes for the
//     swap.
//
//  7. Claims. Unchanged: key po:<area>:claim:<initiative-id> via ateam po
//     state (state.go). No new store.
//
//  8. Session marker for the fence: $ATH/po-sessions/<CLAUDE_CODE_SESSION_ID>,
//     content "charter: <path>\narea: <area>\n", written by ateam po startup.
//     The fence also denies ateam po charter write in a PO session.
//
//  9. Open-initiative reader sweep (who sees a PO initiative):
//     - hung_scan.go scanHung: SKIP (track B). The relay hung tick goes
//     through scanHung, covered by that skip.
//     - dispatch.go resume default prompt: PO branch (track A).
//     - compact-recovery.sh: PO branch (track D).
//     - messaging.go send: handle plus unchanged liveness/resume (track B).
//     - route_match.go matchInitiativeFromIssues: SKIP (track B), because
//     tier-1 ResolvedPRs falls back to a PR URL in Notes/Description, so a
//     PO note could otherwise capture a PR event.
//     - relay claimsInitiativeLocally gets a PO branch: true when
//     initiative.PO ok and the "worktree:" home exists here. A PO's topic is
//     opened by its own first ateam notify <own id> (existing
//     sendAndLabelThread). Every other row is unchanged.
//     - steward prose and the po skill claim pass: skip po-area initiatives;
//     the steward never nudges or briefs one (track E).
//     - Unchanged: session-start-tie, wake-watcher, inbox resolution,
//     reap.go (review-only), reap-orphans (cwd exists), execution-status
//     (IN-PROGRESS, harmless), audit (has "worktree:"), resume-match and
//     resolve-initiative (match only cwd inside the PO home), watchers (PO
//     runs wake-watcher, healthy), eval (own dispatch id only), session tie,
//     hook-scan and codex hook (cwd match, only the PO's own session),
//     wind-down and close helpers (own-initiative or review-only),
//     relay topics (opened only by dispatch createInitialTopic, never in the
//     loop), dashboard and ateam list (shows it; no idle=stuck rule, the
//     launch button runs ateam resume, which takes the PO branch), Dispatcher
//     (never reads laptop state).
//
//  10. OPT-IN INVARIANT. A local PO exists only if a human explicitly runs
//     ateam po start on the laptop; with no PO started, the behavior AND
//     output of dispatch, resume, mail, gate, hung-scan, route-pr-event,
//     compaction, the DRI and dispatch-dri skills and the steward are
//     unchanged from main, and nothing in Dispatcher can start, mail or wait
//     on one. Cloud DRIs and local DRIs do not start a PO or expect one to
//     be local by default. The sole opt-in is a human running ateam po
//     start; it is the only writer of the "po-area:" line (item 1) and, via
//     ateam po startup, of the marker (item 8). Every new code path keys on
//     initiative.PO(iss) or the marker, so with no PO initiative every
//     branch is inert. Default is off; there is no config flag. ateam po
//     start refuses when dispatcherRun() (internal/verbs/dsp_env.go). The
//     po-<area> handle resolves only outside a Dispatcher run, placed after
//     messaging.go's non-steward-to-run-outbox branch. The DRI and
//     dispatch-dri skills (and their promptsrc sources) are NOT edited. The
//     steward acts only on inbound "kind: po-proposal" whose sender is
//     po-<area> with an open local PO initiative for that area (otherwise
//     today's handling) and replies only to its sender; block-po-never.sh
//     exits 0 before any ateam/bd call when the session has no marker; it
//     never starts, mails first, or waits on a PO. In the loop a PO mails
//     only the steward (never a DRI initiative), and claims only
//     initiatives whose "repo:" is in its charter repos and that have no
//     hosted "where:" line. Any later bead that runs in a DRI's path (for
//     example push notices) must no-op when dispatcherRun() or when no open
//     PO initiative exists, and must never fail the DRI's verb; with no
//     claiming PO it produces zero output change (stdout, stderr, exit
//     code, mail, bd writes).
//
//     A PO posts only into its own topic. The relay mails po-<area>
//     only for a tied reply on a PO initiative. The steward acts on "kind:
//     po-charter" only with the po-proposal guard (sender po-<area> and an
//     open PO initiative for that area). Nothing in ateam po startup output
//     changes.
//
// # 10. po-charter mail (frozen, shared with Dispatcher)
//
// The mail a PO sends the steward to propose a charter (see ParseCharterMail
// in chartermail.go). The block below is byte-identical to the "Charter
// changes" block of Dispatcher's users/eric.lloyd/docs/po-system.md (commit
// 1113a5f6), except that the charter: value is the path registered on the PO
// (cloud: the anchor's charter: header; local: the initiative's charter:
// field):
//
//	kind: po-charter
//	po: po-<area>
//	area: <area>
//	charter: users/eric.lloyd/po-charters/<area>.md
//	change: new|edit
//	summary: <one line: what changes and why>
//
//	--------
//
//	<the whole proposed charter file, verbatim>
//
// Rules: change new means there is no charter file yet; edit means the file
// exists (valid or invalid). Header keys appear exactly once, in this order.
// The file is everything after the first line that is exactly eight dashes,
// with the one blank line after it dropped.
package po
