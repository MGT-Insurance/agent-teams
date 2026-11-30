---
name: dispatch-dri
description: Create a NEW agent-teams initiative and hand it to a background DRI. Use when asked to "start a new initiative in the background", "kick off / dispatch a background DRI", "spin off separable work as its own initiative", or when invoked as /dispatch-dri <problem statement>. Creates a dedicated worktree, registers the initiative, and launches a hands-off background DRI session that drives it to a PR. Does NOT make THIS session the DRI — use /dri for that.
---

You dispatch a new initiative; you do not become its DRI. This skill sets up a fresh, isolated checkout, registers the initiative in the global workspace, and launches a **background** `/dri` session that owns it end-to-end. The current session stays free.

For becoming the DRI in this Claude session, use `/agent-teams:dri` instead.

**The `ateam` tool.** `ateam` is on PATH in a configured plugin installation. Call it as bare `ateam`; the plugin's `bin/` directory supplies it and `/setup-agent-teams` installs and verifies it. One allowlist entry, `Bash(ateam:*)`, covers its subcommands.

## Dispatcher authority

Use this handoff when a human wants an initiative to proceed without occupying the current session, or when separable work deserves its own DRI, checkout, team, and PR instead of expanding another initiative. Do not absorb that separable work into the current initiative.

**THIS SESSION IS A HANDOFF, NOT AN INVESTIGATION.**

**ABSOLUTE CONSTRAINT — NEVER investigate.** Do not explore or read the codebase, grep files, research mechanisms, analyze architecture, design a solution, or answer open questions on the human's behalf. A vague statement stays vague. The background DRI must investigate independently; dispatcher analysis contaminates the handoff with assumptions.

**ABSOLUTE CONSTRAINT — ALWAYS launch a DRI.** Every invocation must end in a background DRI launch. Do not refuse, decide that the work is too small, judge that the scope is unclear, or ask whether the human wants to proceed. There are only two legitimate pre-dispatch stops:

1. `ateam` or the selected runtime is unavailable. Direct the human to the selected runtime's agent-teams setup skill and stop.
2. No problem statement was provided. Ask only for that statement, then dispatch immediately after receiving it.

Once the required inputs exist, launch unconditionally. Your complete job is preflight, capture the human's framing verbatim, dispatch, and hand off the output.

**CARDINAL Beads boundary.** The global agent-teams workspace holds only initiative-tracking beads and role memory. Initiative registration is the one global write, performed only by `ateam dispatch` through its sanctioned register path—never by raw `bd -C`. All contract, feature, task, test, and discovery beads belong to the PROJECT repository and are created later by the DRI and its team.

## 1. Preflight

- Run `ateam ws`. If it fails or `ateam` is not found, use the selected runtime's setup route and stop.
- Run `ateam audit`. It must report clean before dispatch.

- For a missing or failing `ateam`, direct the human to `/setup-agent-teams`.

## 2. Capture the human's framing

The only judgment here is whether the handoff inputs are present. Do not investigate or analyze the repository to fill perceived gaps.

- **Problem statement:** take the one-line statement verbatim from the invocation. If none exists, ask the human for it. Do not rephrase or embellish it.
- **Context:** copy the human's constraints, background, decisions, and unanswered questions verbatim into a temporary body file outside the repository. Do not add analysis, mechanism opinions, or design assumptions. Pass open questions through unanswered. Omit the file and `--body-file` only when the human supplied no additional context.
- **Target repository:** the initiative can target a different repository from the dispatcher's current directory. Default to the single unambiguous current Git repository. Pass `--repo <absolute-path>` only when the human named another target, cwd is not inside a repository, the problem clearly refers to a different project you cannot locate, or more than one repository plausibly fits. Do not explore code to choose.
- **Base branch:** let dispatch detect the repository's default branch. Pass `--base-branch <branch>` only when the human named or clearly implied a non-default base, or when there is genuine base ambiguity.
- **Standby:** pass `--standby` only when the invocation contains that token or an explicit request to park or wait. This is mechanical passthrough, not a judgment about whether standby is warranted. Standby never cancels the launch.

## 3. Dispatch through Claude

If the human did not say whether to run the DRI in the cloud or locally, ask "cloud or local?" and wait for the answer before dispatching.

Run exactly one creation call. For a local run:

```bash
ateam dispatch --problem "<one-line problem statement>" --title "<short name>" --body-file <tmpfile> [--repo <abs-path>] [--base-branch <branch>] [--standby]
```

For a cloud run, add `--cloud` and drop `--standby`:

```bash
ateam dispatch --cloud --problem "<one-line problem statement>" --title "<short name>" --body-file <tmpfile> [--repo <abs-path>] [--base-branch <branch>]
```

A cloud run registers the initiative in the hosted workspace and files a run bead with the Dispatcher, which starts the DRI in a VM from the base branch as pushed to `origin`. It creates no local worktree and no local session, so the controls below don't apply. Its prerequisites are the `cloud_home`, `dispatcher_beads`, and `dispatcher_actor` keys in `$AGENT_TEAMS_HOME/config.toml`, and a repository owned by `MGT-Insurance`. If dispatch reports a missing key, relay the error to the human instead of working around it. `--cloud` doesn't combine with `--no-launch`, `--launch-prompt`, `--standby`, `--topic`, `--model`, or `--advisor`, and supports the Claude runtime only.

`--problem` is the one-line problem statement. `--title` is the initiative name: a short noun phrase: plain words in normal case, at most 40 characters, no ids (e.g. "PO agents: Dispatcher side"). The name is the initiative title and the topic name; the full problem statement stays in the description. Without `--title` the title is the problem cut to 72 bytes, which reads badly as a topic name, so always pass it. `--body-file` carries the additional verbatim human context; dispatch writes schema lines first and appends that context. Omit it only when no additional human context exists. Do not use a no-launch mode. `ateam dispatch` handles slug creation, worktree creation, initiative registration, and the background `/dri` launch. It fails without prompting for an invalid repository, empty slug, worktree collision, or unreadable body file.

The Claude launch runs with `--permission-mode bypassPermissions` because no human is attached to answer prompts. Bypass mode requires one-time interactive acceptance on the machine. Dispatch only well-scoped work, and confirm with the human before dispatching sensitive tooling or infrastructure.

## 4. Report and hand off

Relay the successful dispatch output without replacing it with a summary. Report the initiative ID, absolute worktree path, slug, and base branch exactly as printed. Tell the human that decision gates are visible through `ateam human-list` and the initiatives dashboard, so they do not need to tail runtime logs continuously.

The dispatcher does not investigate after launch and does not take ownership of the new initiative. The background DRI recovers the verbatim framing from the initiative record, investigates, plans, and drives the work.

### Claude session controls

Relay the Claude session identifier when it is available. Give the human these runtime controls:

```bash
ateam runtime open claude
claude logs <session-id>
claude attach <session-id>
claude stop <session-id>
```

When the DRI ends its turn, the background Claude session remains idle rather than stopping itself. Use `claude stop <session-id>` to abort early or reap a finished idle session. Human gates also surface through `ateam human-list` and the initiatives dashboard.

Reference: https://code.claude.com/docs/en/agent-view
