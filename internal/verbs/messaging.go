// This file is owned by Track M (messaging verbs).
package verbs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
	"github.com/mgt-insurance/agent-teams/internal/po"
	"github.com/mgt-insurance/agent-teams/internal/repoconfig"
	"github.com/mgt-insurance/agent-teams/internal/sessionruntime"
	"github.com/mgt-insurance/agent-teams/internal/workspace"
)

// whereHostPrefix is the ring-1 grammar of the where: line (docs/hosted-beads.md F6).
const whereHostPrefix = "host:"

// whereRunPrefix is the where: grammar of a cloud initiative: "run:<bead>".
const whereRunPrefix = "run:"

// toHostLabelPrefix is the label a hosted sender stamps on a message at create
// with the recipient's host; the follower reads it from the journal row
// (docs/hosted-beads.md F7).
const toHostLabelPrefix = "to-host:"

// askPORecipient is the reserved recipient a cloud run uses to ask its product
// owner. The Dispatcher, not ateam, finds which PO that is.
const askPORecipient = "po"

// deafProbeWait is the MAXIMUM time send waits for an idle recipient's watcher
// to consume the doorbell before treating the recipient as deaf and respawning
// it. send returns as soon as the doorbell is gone, polling every deafProbePoll.
const deafProbeWait = 30 * time.Second

// deafProbePoll is how often send re-checks the doorbell during the deaf probe.
const deafProbePoll = 500 * time.Millisecond

// remoteInitiative reports whether f runs on a host other than this one: the
// workspace at home is hosted, f.Where starts with "host:", this host's
// identity is known, and the rest differs from it (docs/hosted-beads.md F6).
// On a non-hosted home nothing is remote. Empty, "run:", and anything else
// are not remote.
func remoteInitiative(home string, f initiative.Fields) bool {
	if _, hosted := bd.HostedServer(home); !hosted {
		return false
	}
	host, ok := strings.CutPrefix(f.Where, whereHostPrefix)
	if !ok {
		return false
	}
	h := workspace.Host(home)
	return h != "" && host != h
}

// ── sendKong ──────────────────────────────────────────────────────────────────

// sendKong is the kong-native form of sendCmd.
// DI fields are tagged kong:"-" so kong ignores them; tests substitute fakes
// without touching the struct registration.
type sendKong struct {
	RecipientID        string `arg:"" name:"recipient-initiative-id" help:"Initiative ID of the recipient, or \"po\" to ask this run's product owner (cloud runs only)."`
	File               string `name:"file"   help:"Path to the message body file. Exactly one of --file and --body."`
	Body               string `name:"body"   help:"Message text inline, instead of --file. Exactly one of --file and --body."`
	Sender             string `name:"sender" help:"Sender identifier (default: steward when sent from the steward session, else git user.name)."`
	Thread             string `name:"thread" help:"Optional thread identifier label."`
	DedupKey           string `name:"dedup-key" help:"Skip creating a new message if an open one assigned to the recipient already carries this key (label dedup:<key>); delivery still runs."`
	ResumeLaunchPrompt string `name:"resume-launch-prompt" help:"Launch prompt used if the recipient session is gone and must be resumed (default: resolved by ateam resume from the initiative type)."`
	ResumeModel        string `name:"resume-model" help:"Model for a resumed session (only meaningful with --resume-launch-prompt)."`

	agentsFunc     agentsJSONFunc       `kong:"-"`
	resumeFunc     resumeInitiativeFunc `kong:"-"`
	codexWake      codexWakeFunc        `kong:"-"`
	sleeper        sleeperFunc          `kong:"-"`
	doorbellExists doorbellExistsFunc   `kong:"-"`
	respawnFunc    respawnFunc          `kong:"-"`

	// Set by Run for an in-process caller: storedID once the message is
	// stored, notWoken when the recipient could not be started or woken.
	storedID string `kong:"-"`
	notWoken string `kong:"-"`
	// existingID, when set, is a message already stored: nothing is looked up
	// or created, only delivery runs.
	existingID string `kong:"-"`
}

// Validate enforces the resume-flag pairing (mirrors resumeKong.Validate).
func (c *sendKong) Validate() error {
	if (c.File == "") == (c.Body == "") {
		return cli.Usagef("ateam mail send: exactly one of --file and --body is required")
	}
	if c.ResumeModel != "" && c.ResumeLaunchPrompt == "" {
		return cli.Usagef("ateam mail send: --resume-model requires --resume-launch-prompt")
	}
	return nil
}

// Run satisfies the kong runner interface; ctx is injected via kong.Bind.
func (c *sendKong) Run(ctx *cli.Context) error {
	if ctx == nil {
		return fmt.Errorf("ateam send: nil context")
	}

	// --body is written to a temp file so every path below keeps reading c.File.
	if c.Body != "" {
		f, err := os.CreateTemp("", "ateam-send-body-*")
		if err != nil {
			return fmt.Errorf("ateam send: create body file: %w", err)
		}
		defer os.Remove(f.Name())
		if _, err := f.WriteString(c.Body); err != nil {
			f.Close()
			return fmt.Errorf("ateam send: write body file: %w", err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("ateam send: write body file: %w", err)
		}
		c.File = f.Name()
	}

	// File must exist.
	if _, err := os.Stat(c.File); err != nil {
		return cli.Usagef("ateam send: file not found: %s", c.File)
	}

	// "po" goes through the run outbox. po-<area> names a PO on a laptop, so
	// from a run it would only queue there unread.
	_, _, inDispatcherRun := dispatcherRun()
	if c.RecipientID == askPORecipient {
		if !inDispatcherRun {
			return cli.Usagef("ateam send: %q works only in a cloud run; for a local PO use %s<area>; nothing sent", askPORecipient, initiative.POHandlePrefix)
		}
		return c.sendAskPOThroughOutbox(ctx)
	}
	if _, ok := poHandleArea(c.RecipientID); ok && inDispatcherRun {
		return fmt.Errorf("ateam send: from a Dispatcher run, address your product owner as %q, not %q; nothing sent", askPORecipient, c.RecipientID)
	}

	// Inside a Dispatcher run, mail to the steward goes through the run outbox:
	// nothing is written to at and no doorbell is touched.
	if _, _, inRun := dispatcherRun(); inRun && c.RecipientID == StewardHandle {
		return c.sendStewardThroughOutbox(ctx)
	}

	// From a run, the cloud steward is addressed as "steward". "cloud-steward" is
	// the laptop's handle for it and would misroute through the peer outbox.
	if _, _, inRun := dispatcherRun(); inRun && c.RecipientID == CloudStewardHandle {
		return fmt.Errorf("ateam send: from a Dispatcher run the cloud steward is addressed as %q, not %q; nothing sent", StewardHandle, CloudStewardHandle)
	}

	// Inside a run, mail to the laptop steward goes to the bridge.
	if _, _, inRun := dispatcherRun(); inRun && c.RecipientID == LocalStewardHandle {
		return c.sendBridgeFromRun(ctx, nil)
	}

	// Inside a run, mail to any other initiative goes through the run outbox
	// when the recipient is a cloud initiative; the run cannot write to the
	// laptop workspace (db "at"), only to its hosted home.
	if _, _, inRun := dispatcherRun(); inRun && c.RecipientID != StewardHandle {
		return c.sendPeerThroughOutbox(ctx)
	}

	// Outside a run, the hosted cloud steward mails the laptop steward over the bridge.
	if _, _, inRun := dispatcherRun(); !inRun && c.RecipientID == LocalStewardHandle {
		if _, hosted := bd.HostedServer(ctx.Home); hosted {
			return c.sendBridgeFromCloudSteward(ctx)
		}
	}

	// A local PO is addressed by the stable handle po-<area>. This sits after
	// every Dispatcher-run branch so inside a run nothing local is looked up,
	// and only a handle that names a valid area is touched: at-ids, "steward"
	// and the other reserved handles pass through unchanged.
	if area, ok := poHandleArea(c.RecipientID); ok {
		id, err := resolvePOHandle(ctx, area)
		if err != nil {
			return err
		}
		c.RecipientID = id
	}

	sender := resolveSender(ctx, c.Sender)

	// The laptop mails the Dispatcher steward through the cloud mail bead.
	if c.RecipientID == CloudStewardHandle {
		return c.sendToCloudSteward(ctx, sender)
	}

	if handled, err := c.trySendToCloud(ctx, sender); handled {
		return err
	}

	// On a hosted workspace the recipient is read BEFORE the message is created
	// so its host can be stamped on the create row (docs/hosted-beads.md F7).
	// Elsewhere the read stays after the create, as before.
	var (
		toHost    string
		preIssue  bd.Issue
		preWT     string
		preErr    error
		preloaded bool
	)
	if _, hosted := bd.HostedServer(ctx.Home); hosted && c.RecipientID != StewardHandle {
		preIssue, preWT, preErr = recipientWorktree(ctx, c.RecipientID)
		preloaded = true
		var ok bool
		if preErr == nil {
			toHost, ok = strings.CutPrefix(initiative.Of(preIssue).Where, whereHostPrefix)
		}
		if preErr != nil {
			return fmt.Errorf("ateam send: read recipient %s: %w; hosted mail needs a \"where: host:<name>\" line on the recipient, written by ateam register or dispatch", c.RecipientID, preErr)
		}
		if !ok || toHost == "" {
			return fmt.Errorf("ateam send: hosted mail to %s needs a \"where: host:<name>\" line on the recipient, written by ateam register or dispatch", c.RecipientID)
		}
	}

	msgID, deduped, err := c.createOrDedupMessage(ctx, sender, toHost)
	if err != nil {
		return err
	}
	c.storedID = msgID
	if deduped {
		fmt.Fprintf(ctx.Stdout, "message_id: %s (deduplicated)\n", msgID)
	} else {
		fmt.Fprintf(ctx.Stdout, "message_id: %s\n", msgID)
	}
	fmt.Fprintf(ctx.Stdout, "recipient: %s\n", c.RecipientID)

	// Recipient status is resolved BEFORE the doorbell is ever touched
	// (CONTRACT 8st0.18 item 1b): the message above is always stored
	// regardless of recipient state, but a closed recipient gets no
	// doorbell, no resume, no reopen — just a queued message. Steward is a
	// machine-scoped singleton, not an initiative bead; recipientWorktree
	// returns the zero-value bd.Issue for it, so Status is never "closed"
	// and this never gates Steward mail.
	recipIssue, wtPath, liveErr := preIssue, preWT, preErr
	if !preloaded {
		recipIssue, wtPath, liveErr = recipientWorktree(ctx, c.RecipientID)
	}
	if liveErr != nil {
		fmt.Fprintf(ctx.Stdout, "note: could not resolve recipient worktree (%v); skipping liveness check\n", liveErr)
		return nil
	}

	if c.RecipientID != StewardHandle && recipIssue.Status == "closed" {
		fmt.Fprintf(ctx.Stdout, "recipient %s is closed; message queued until reopened\n", c.RecipientID)
		return nil
	}

	// A recipient that runs on another host is rung by the journal there
	// (docs/hosted-beads.md F6): no local doorbell, liveness query, or resume.
	if c.RecipientID != StewardHandle && remoteInitiative(ctx.Home, initiative.Of(recipIssue)) {
		fmt.Fprintf(ctx.Stdout, "recipient %s runs on %s; the journal rings its doorbell\n",
			c.RecipientID, initiative.Of(recipIssue).Where)
		return nil
	}

	doorbellDir := filepath.Join(ctx.Home, "mailbox")
	if err := os.MkdirAll(doorbellDir, 0o755); err != nil {
		return fmt.Errorf("ateam send: create mailbox dir: %w", err)
	}
	doorbellPath := filepath.Join(doorbellDir, c.RecipientID+".wake")
	if err := touchFile(doorbellPath); err != nil {
		return fmt.Errorf("ateam send: touch doorbell: %w", err)
	}

	// Disabled repo: the message stays queued (the bd issue above already
	// exists, a mailbox entry rather than a delivery), but this call must not
	// actively wake or revive anything. Remove the doorbell just touched
	// above so neither an already-armed watcher nor any other doorbell-driven
	// path has something to react to, and skip the resume/respawn escalation
	// below entirely — respawn in particular has no gate of its own (unlike
	// resumeFunc, which routes through the already-gated resumeKong), so
	// this is the one place that closes it. recipientWorktree's doc comment
	// makes recipIssue the zero value for the Steward, so repo is always ""
	// there and this never gates Steward mail.
	if repo := initiative.Of(recipIssue).Repo; repo != "" && !repoconfig.Enabled(repo) {
		_ = os.Remove(doorbellPath)
		c.notWoken = "its repo is disabled"
		fmt.Fprintf(ctx.Stdout, "note: recipient %s's repo is disabled (%s); message queued, not waking\n",
			c.RecipientID, repoconfig.FileName)
		return nil
	}

	fields := initiative.Of(recipIssue)
	runtimeKind, runtimeErr := sessionruntime.ResolveStored(fields.Runtime)
	if runtimeErr != nil {
		c.notWoken = fmt.Sprintf("its runtime is invalid: %v", runtimeErr)
		fmt.Fprintf(ctx.Stdout, "warning: recipient runtime is invalid (%v); message %s remains queued\n", runtimeErr, msgID)
		return nil
	}
	if runtimeKind == sessionruntime.Codex {
		wake := c.codexWake
		if wake == nil {
			wake = defaultCodexWake
		}
		err := wake(ctx, recipIssue)
		if errors.Is(err, errCodexDeliveryBusy) {
			fmt.Fprintln(ctx.Stdout, "Codex delivery already in progress; durable mail and doorbell remain pending")
			return nil
		}
		if err != nil {
			c.notWoken = fmt.Sprintf("the Codex wake failed: %v", err)
			fmt.Fprintf(ctx.Stdout, "warning: Codex wake failed (%v); message %s remains queued\n", err, msgID)
			return nil
		}
		fmt.Fprintln(ctx.Stdout, "Codex thread accepted the mail wake request")
		return nil
	}

	sessions, agentsErr := c.agentsFunc()
	if agentsErr != nil {
		c.notWoken = fmt.Sprintf("the live sessions could not be read: %v", agentsErr)
		fmt.Fprintf(ctx.Stdout, "note: could not query live sessions (%v); message delivered via doorbell\n", agentsErr)
		return nil
	}

	want := canonicalPath(wtPath)
	fmt.Fprintf(ctx.Stdout, "liveness: recipient worktree=%q; %d session(s) reported by claude agents --all --json\n", wtPath, len(sessions))
	for i, s := range sessions {
		fmt.Fprintf(ctx.Stdout, "liveness:   session[%d] id=%q cwd=%q status=%q pid-present=%t match=%t\n",
			i, s.ID, s.CWD, s.Status, s.PID != nil, canonicalPath(s.CWD) == want)
	}

	// Resolve the liveness/respawn target via matchSessionsForInitiative
	// (agent-teams-zalv.1 §3/§4a): take the PRIMARY (first live tied
	// session); falls back to the worktree/Name match for legacy entries
	// with no session: lines. The Steward is not an initiative bead (no bd
	// show possible) and is NOT tied via session: lines — it keeps the
	// original worktree/Name match untouched (agent-teams-zalv.1 "Steward
	// routing is UNAFFECTED"). recipientWorktree above already fetched the
	// recipient issue once (single bd.ShowIssue per send); reuse it here
	// instead of fetching again.
	var entry *agentSession
	if c.RecipientID == StewardHandle {
		entry = matchSessionByWorktree(sessions, wtPath)
	} else if matched := matchSessionsForInitiative(sessions, recipIssue); len(matched) > 0 {
		entry = &matched[0]
	}
	if entry == nil {
		// The Steward has no initiative-resume path (there's no "/dri <id>" to
		// launch it with) — auto-relaunch is e3mq.10's scope. Just leave the
		// mail queued for whenever a steward session next comes up.
		if c.RecipientID == StewardHandle {
			fmt.Fprintf(ctx.Stdout, "note: steward session not running; mail queued\n")
			return nil
		}
		fmt.Fprintf(ctx.Stdout, "recipient not found in claude agents; launching via ateam resume\n")
		if err := c.resumeFunc(ctx, c.RecipientID, c.ResumeLaunchPrompt, c.ResumeModel); err != nil {
			if errors.Is(err, errNothingToReview) {
				return c.closeAsNothingToReview(ctx, err)
			}
			c.notWoken = fmt.Sprintf("the resume failed: %v", err)
			return fmt.Errorf("ateam send: resume escalation: %w", err)
		}
		return nil
	}

	// NEVER respawn busy (interrupts in-flight tool calls) or waiting (would
	// drop a pending AskUserQuestion/permission dialog) — Stop re-arms the
	// watcher, which will see the doorbell the instant the turn ends.
	if entry.Status == "busy" || entry.Status == "waiting" {
		fmt.Fprintf(ctx.Stdout, "recipient is %s; doorbell will be picked up when its turn ends\n", entry.Status)
		return nil
	}

	// Hosted: the journal follower rings the doorbell after a poll interval, so
	// the deaf-probe wait can outrun a live recipient and respawning would interrupt it
	// (agent-teams-c4i9.20.29). Skip the deaf probe and respawn; the doorbell
	// stays and the watcher or the next turn delivers.
	if _, hosted := bd.HostedServer(ctx.Home); hosted {
		if entry.PID == nil {
			c.notWoken = "its session is listed but not running"
		}
		fmt.Fprintf(ctx.Stdout, "hosted workspace; doorbell will be picked up by the recipient's watcher\n")
		return nil
	}

	// idle or pid-less: give an armed watcher a moment to deliver, then
	// re-check the doorbell. inbox-drain is the only consumer now, so "gone"
	// reliably means a turn saw it; "still present" means the recipient is
	// deaf and needs reviving.
	for waited := time.Duration(0); waited < deafProbeWait; waited += deafProbePoll {
		c.sleeper(deafProbePoll)
		if !c.doorbellExists(doorbellPath) {
			fmt.Fprintf(ctx.Stdout, "doorbell consumed; delivery in progress\n")
			return nil
		}
	}

	fmt.Fprintf(ctx.Stdout, "doorbell still present after %s; recipient is deaf — respawning %s\n", deafProbeWait, entry.ID)
	if err := c.respawnFunc(entry.ID); err != nil {
		c.notWoken = fmt.Sprintf("the respawn failed: %v", err)
		fmt.Fprintf(ctx.Stdout, "warning: respawn %s failed (%v); message %s remains queued for the next turn\n", entry.ID, err, msgID)
		return nil
	}
	fmt.Fprintf(ctx.Stdout, "respawned %s to deliver the doorbell\n", entry.ID)
	return nil
}

// sendStewardThroughOutbox appends a kind: message mail op for the steward to
// the run outbox. The initiative is the run's DSP_META_INITIATIVE.
func (c *sendKong) sendStewardThroughOutbox(ctx *cli.Context) error {
	id := os.Getenv("DSP_META_INITIATIVE")
	if id == "" {
		return errors.New("ateam send: DSP_META_INITIATIVE is empty; cannot address the steward from this run")
	}
	text, err := os.ReadFile(c.File)
	if err != nil {
		return fmt.Errorf("ateam send: read %s: %w", c.File, err)
	}
	if err := appendOutboxOp(newMessageMailOp(id, string(text))); err != nil {
		return fmt.Errorf("ateam send: outbox: %w", err)
	}
	fmt.Fprintln(ctx.Stdout, "sent to steward through the run outbox")
	return nil
}

// sendAskPOThroughOutbox appends a question for this run's product owner to the
// run outbox. An empty file is refused and nothing is written.
func (c *sendKong) sendAskPOThroughOutbox(ctx *cli.Context) error {
	text, err := os.ReadFile(c.File)
	if err != nil {
		return fmt.Errorf("ateam send: read %s: %w", c.File, err)
	}
	if len(text) == 0 {
		return fmt.Errorf("ateam send: %s is empty; nothing sent", c.File)
	}
	if err := appendOutboxOp(newAskPoOp(string(text))); err != nil {
		return fmt.Errorf("ateam send: outbox: %w", err)
	}
	fmt.Fprintln(ctx.Stdout, "sent to your product owner through the run outbox; keep working, the answer arrives as mail. It is advice. Do not reply with thanks.")
	return nil
}

// peerInitiativeID is the recipient id shape Dispatcher accepts for a peer mail op.
var peerInitiativeID = regexp.MustCompile(`^[a-z][a-z0-9]*-[a-z0-9.]+$`)

// sendPeerThroughOutbox sends mail from a cloud run to another cloud
// initiative by appending a peer mail op to the run outbox. Every refusal
// returns an error and writes nothing.
func (c *sendKong) sendPeerThroughOutbox(ctx *cli.Context) error {
	if c.RecipientID == os.Getenv("DSP_META_INITIATIVE") {
		return fmt.Errorf("ateam send: %s is this run's own initiative; nothing sent (peers are addressed by initiative id, like at-xxx; list them with: ateam list)", c.RecipientID)
	}
	if runBead, _, ok := dispatcherRun(); ok && c.RecipientID == runBead {
		return fmt.Errorf("ateam send: %s is this run's own run bead; a peer is addressed by its initiative id (like at-xxx), and this run's initiative is %s; nothing sent", c.RecipientID, os.Getenv("DSP_META_INITIATIVE"))
	}
	if !peerInitiativeID.MatchString(c.RecipientID) {
		return fmt.Errorf("ateam send: %q is not a valid initiative id; nothing sent (peers are addressed by initiative id, like at-xxx; list them with: ateam list)", c.RecipientID)
	}
	to := c.RecipientID
	var resolvedNote string
	issue, err := bd.ShowIssue(ctx.BD, to)
	if err != nil {
		if !bd.IsNotFound(err) {
			return fmt.Errorf("ateam send: read recipient %s: %w; nothing sent", c.RecipientID, err)
		}
		// Not an initiative id here. A run bead id resolves to its one open
		// initiative; anything else is mail for a laptop initiative.
		resolved, listErr, rerr := resolvePeerRunBead(ctx, to)
		if rerr != nil {
			return rerr
		}
		if resolved.ID == "" {
			if listErr != nil {
				return fmt.Errorf("ateam send: could not find initiative %s (%w) and could not list initiatives to resolve it as a run bead (%v); nothing sent; a cloud peer is addressed by its initiative id (like at-xxx), find it with: ateam list", to, err, listErr)
			}
			return c.sendBridgeFromRun(ctx, err)
		}
		issue = resolved
		if issue.ID == os.Getenv("DSP_META_INITIATIVE") {
			return fmt.Errorf("ateam send: run bead %s resolves to %s, this run's own initiative; a peer is addressed by its initiative id (like at-xxx), find peers with: ateam list; nothing sent", to, issue.ID)
		}
		resolvedNote = fmt.Sprintf("resolved run bead %s to initiative %s; address peers by initiative id (like at-xxx), find them with: ateam list\n", to, issue.ID)
		to = issue.ID
	}
	if issue.Status == "closed" {
		return fmt.Errorf("ateam send: %s is closed; nothing sent", to)
	}
	where := initiative.Of(issue).Where
	runBead, ok := strings.CutPrefix(where, whereRunPrefix)
	if !ok || runBead == "" {
		shown := where
		if shown == "" {
			shown = "none"
		}
		return fmt.Errorf("ateam send: %s is not a cloud initiative (where: %s); a laptop initiative must not be registered in the hosted workspace; nothing sent", to, shown)
	}
	text, err := os.ReadFile(c.File)
	if err != nil {
		return fmt.Errorf("ateam send: read %s: %w", c.File, err)
	}
	if len(text) == 0 {
		return fmt.Errorf("ateam send: %s is empty; nothing sent", c.File)
	}
	if err := appendOutboxOp(newPeerMailOp(to, runBead, string(text))); err != nil {
		return fmt.Errorf("ateam send: outbox: %w", err)
	}
	fmt.Fprint(ctx.Stdout, resolvedNote)
	fmt.Fprintf(ctx.Stdout, "sent to %s through the run outbox (run %s)\n", to, runBead)
	return nil
}

// resolvePeerRunBead maps a run bead id to the one initiative whose where:
// line is run:<id>. It returns a zero Issue and nil error when nothing matches
// so the caller reports the not-found text; a failed list is returned as the
// second value so the caller can surface it. It refuses when several open initiatives match or only a closed one does.
func resolvePeerRunBead(ctx *cli.Context, id string) (bd.Issue, error, error) {
	var all []bd.Issue
	if err := ctx.BD.RunJSON(&all, "list", "--all", "--limit=0", "--json"); err != nil {
		return bd.Issue{}, err, nil
	}
	var open, closed []bd.Issue
	for _, iss := range all {
		if initiative.Of(iss).Where != whereRunPrefix+id {
			continue
		}
		if iss.Status == "closed" {
			closed = append(closed, iss)
		} else {
			open = append(open, iss)
		}
	}
	switch {
	case len(open) == 1:
		return open[0], nil, nil
	case len(open) > 1:
		ids := make([]string, len(open))
		for i, iss := range open {
			ids[i] = iss.ID
		}
		return bd.Issue{}, nil, fmt.Errorf("ateam send: run bead %s matches several open initiatives (%s); address the peer by its initiative id (like at-xxx), find it with: ateam list; nothing sent", id, strings.Join(ids, ", "))
	case len(closed) > 0:
		return bd.Issue{}, nil, fmt.Errorf("ateam send: run bead %s belongs to initiative %s, which is closed; address a peer by an open initiative id (like at-xxx), find one with: ateam list; nothing sent", id, closed[0].ID)
	}
	return bd.Issue{}, nil, nil
}

// createOrDedupMessage implements CONTRACT 8st0.18 item 1a: on a dedup-key
// hit, create nothing and return the existing open message's id (deduped =
// true); on a non-hosted workspace mail send never refuses a recipient, so
// this only ever short-circuits the create call, never the delivery steps that
// follow it. On a hosted workspace send errors for a recipient with no
// where: host line (F7).
func (c *sendKong) createOrDedupMessage(ctx *cli.Context, sender, toHost string) (string, bool, error) {
	if c.existingID != "" {
		return c.existingID, true, nil
	}
	if existingID, hit, err := openMailWithDedupKey(ctx, c.RecipientID, c.DedupKey); err != nil {
		return "", false, fmt.Errorf("ateam send: dedup lookup: %w", err)
	} else if hit {
		return existingID, true, nil
	}

	createArgs := []string{
		"create",
		"--type=message",
		"--assignee=" + c.RecipientID,
		"--notes=from: " + sender,
		"--labels=delivery:pending",
		"--body-file=" + c.File,
		"--title=message from " + sender,
		"--json",
	}
	if toHost != "" {
		createArgs = append(createArgs, "--labels="+toHostLabelPrefix+toHost)
	}
	if c.Thread != "" {
		createArgs = append(createArgs, "--labels=thread:"+c.Thread)
	}
	if c.DedupKey != "" {
		createArgs = append(createArgs, "--labels=dedup:"+c.DedupKey)
	}

	var issue bd.Issue
	if err := ctx.BD.RunJSON(&issue, createArgs...); err != nil {
		return "", false, fmt.Errorf("ateam send: create message bead: %w", err)
	}
	if issue.ID == "" {
		return "", false, fmt.Errorf("ateam send: bd create returned no id")
	}
	return issue.ID, false, nil
}

// closeAsNothingToReview implements CONTRACT 8st0.18 item 1e: resume found
// nothing left to review (the PR it was resuming for is already merged or
// closed) — every message still queued for the recipient is closed as moot
// rather than left open for a review that will never happen, and the
// recipient initiative is closed alongside it. Closing the mail and the
// initiative is best-effort: a failure there is reported to ctx.Stderr but
// never turns this into a non-zero exit — the contract calls for exit 0
// either way. The unread query itself is NOT best-effort: if it fails, we
// don't know what's still queued, so the initiative must stay open rather
// than risk stranding unclosed mail on a closed initiative — this returns
// an error, mail send exits 1, and the message stays queued for a retry
// that redoes the moot path (agent-teams-8st0.29 fix 1).
func (c *sendKong) closeAsNothingToReview(ctx *cli.Context, resumeErr error) error {
	note := fmt.Sprintf("%s; nothing to act on", resumeErr)

	unread, err := unreadMailFor(ctx, c.RecipientID)
	if err != nil {
		return fmt.Errorf("ateam send: query unread mail for %s: %w", c.RecipientID, err)
	}
	ids := make([]string, len(unread))
	for i, m := range unread {
		ids[i] = m.ID
	}
	if err := closeMailAs(ctx, ids, "delivery:moot", note); err != nil {
		fmt.Fprintf(ctx.Stderr, "ateam send: close moot mail for %s: %v\n", c.RecipientID, err)
	}
	if _, err := ctx.BD.Run("close", c.RecipientID, "--reason="+note); err != nil {
		fmt.Fprintf(ctx.Stderr, "ateam send: close initiative %s: %v\n", c.RecipientID, err)
	}
	fmt.Fprintf(ctx.Stdout, "nothing to review for %s; closed %d message(s) as moot\n", c.RecipientID, len(ids))
	return nil
}

// ── inboxKong ─────────────────────────────────────────────────────────────────

// inboxKong is the kong-native form of inboxCmd.
type inboxKong struct {
	JSON bool `name:"json" help:"Output messages as JSON instead of a system-reminder block."`
	Peek bool `name:"peek" help:"Print unread count without consuming messages."`
}

// Run satisfies the kong runner interface; ctx is injected via kong.Bind.
func (c *inboxKong) Run(ctx *cli.Context) error {
	if ctx == nil {
		return fmt.Errorf("ateam inbox: nil context")
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("ateam inbox: getwd: %w", err)
	}

	_, sup, inRun := dispatcherRun()
	inRun = inRun && sup != ""

	myID, codexRecipient, err := resolveInboxRecipientRuntime(ctx, cwd)
	if err != nil {
		if !inRun {
			return nil
		}
		// Inside a run, run messages need no initiative lookup.
		myID = ""
	}

	// Session-of-record guard (agent-teams-e3mq.31): only the Steward path
	// needs this — a duplicate steward session must not be able to consume
	// (or peek) the incumbent's mail just because it ran `ateam mail inbox`
	// per its own playbook. One guard site ahead of the c.Peek branch below
	// covers BOTH the consuming and --peek paths (defense in depth).
	if myID == StewardHandle {
		if err := checkStewardInboxGuard(ctx); err != nil {
			return err
		}
	}

	var messages []bd.Issue
	if myID != "" {
		messages, err = queryUnreadMessages(ctx, myID)
		if err != nil {
			return fmt.Errorf("ateam inbox: query: %w", err)
		}
	}

	var runInbox runInboxState
	if inRun {
		runInbox = readRunInbox(ctx, sup, !c.Peek && !c.JSON)
	}

	if c.Peek {
		if n := len(runInbox.files) + len(runInbox.repeats) + len(messages); n == 0 {
			fmt.Fprintln(ctx.Stdout, "no unread mail")
		} else {
			fmt.Fprintf(ctx.Stdout, "%d unread message(s)\n", n)
		}
		return nil
	}

	if n := len(runInbox.files) + len(runInbox.repeats); c.JSON && n > 0 {
		fmt.Fprintf(ctx.Stderr, "ateam inbox: %d run message(s) not shown in --json; run ateam mail inbox\n", n)
	}
	consumeRun := inRun && !c.JSON

	if len(messages) == 0 && !(consumeRun && len(runInbox.files) > 0) {
		if consumeRun {
			// Only repeats (if any): clear them without printing a reminder.
			runInbox.ack(ctx)
		}
		fmt.Fprintln(ctx.Stdout, "no unread mail")
		if codexRecipient {
			reconcileCodexInboxDoorbell(ctx, myID)
		}
		return nil
	}

	if c.JSON {
		raw, err := json.Marshal(markMailSenders(messages))
		if err != nil {
			return fmt.Errorf("ateam inbox: marshal: %w", err)
		}
		fmt.Fprintln(ctx.Stdout, string(raw))
	} else {
		var shown []inboxFile
		if consumeRun {
			shown = runInbox.files
		}
		printInboxBlock(ctx, shown, messages)
	}

	if consumeRun {
		runInbox.ack(ctx)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, msg := range messages {
		if err := markMessageRead(ctx, msg.ID, myID, now); err != nil {
			fmt.Fprintf(ctx.Stderr, "ateam inbox: mark read %s: %v\n", msg.ID, err)
		}
	}
	if codexRecipient {
		reconcileCodexInboxDoorbell(ctx, myID)
	}

	return nil
}

// runInboxState is the run-message files found under $DSP_SUP/inbox.
type runInboxState struct {
	sup     string
	files   []inboxFile // new messages, sorted by seq
	repeats []int       // seqs whose inbox/read/<seq>.json already exists
}

// readRunInbox parses $DSP_SUP/inbox/*.json. A file whose name is not a
// positive integer seq, or whose content does not parse, is named on stderr;
// with quarantine it is also moved to inbox/bad/ so it is not counted again.
func readRunInbox(ctx *cli.Context, sup string, quarantine bool) runInboxState {
	st := runInboxState{sup: sup}
	for _, name := range listInboxJSON(sup) {
		seq, ok := inboxSeq(name)
		var f inboxFile
		var err error
		if !ok {
			err = errors.New("name is not <positive integer>.json")
		} else {
			var data []byte
			if data, err = os.ReadFile(filepath.Join(sup, "inbox", name)); err == nil {
				err = json.Unmarshal(data, &f)
			}
		}
		if err != nil {
			fmt.Fprintf(ctx.Stderr, "ateam inbox: skip %s: %v\n", name, err)
			if quarantine {
				quarantineInboxFile(ctx, sup, name)
			}
			continue
		}
		f.Seq = seq
		if _, statErr := os.Stat(filepath.Join(sup, "inbox", "read", name)); statErr == nil {
			st.repeats = append(st.repeats, seq)
			continue
		}
		st.files = append(st.files, f)
	}
	sort.Slice(st.files, func(i, j int) bool { return st.files[i].Seq < st.files[j].Seq })
	sort.Ints(st.repeats)
	return st
}

// quarantineInboxFile moves inbox/<name> to inbox/bad/<name>.
func quarantineInboxFile(ctx *cli.Context, sup, name string) {
	bad := filepath.Join(sup, "inbox", "bad")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		fmt.Fprintf(ctx.Stderr, "ateam inbox: create bad dir: %v\n", err)
		return
	}
	if err := os.Rename(filepath.Join(sup, "inbox", name), filepath.Join(bad, name)); err != nil {
		fmt.Fprintf(ctx.Stderr, "ateam inbox: quarantine %s: %v\n", name, err)
		return
	}
	fmt.Fprintf(ctx.Stderr, "ateam inbox: moved %s to inbox/bad/\n", name)
}

// maxAckSeqs is Dispatcher's cap on seqs in one ack line.
const maxAckSeqs = 100

// ack appends ack lines of at most maxAckSeqs seqs covering every new and
// repeated seq. After a chunk appends, its new files move to inbox/read/ and
// its repeats are deleted. After a failed append, later chunks stay untouched.
func (r runInboxState) ack(ctx *cli.Context) {
	repeat := map[int]bool{}
	var seqs []int
	for _, s := range r.repeats {
		repeat[s] = true
		seqs = append(seqs, s)
	}
	for _, f := range r.files {
		seqs = append(seqs, f.Seq)
	}
	sort.Ints(seqs)
	inbox := filepath.Join(r.sup, "inbox")
	for len(seqs) > 0 {
		n := min(len(seqs), maxAckSeqs)
		chunk := seqs[:n]
		seqs = seqs[n:]
		if err := appendOutboxOp(outboxAckOp{Op: "ack", Seqs: chunk}); err != nil {
			fmt.Fprintf(ctx.Stderr, "ateam inbox: ack failed: %v; messages stay unread\n", err)
			return
		}
		if err := os.MkdirAll(filepath.Join(inbox, "read"), 0o755); err != nil {
			fmt.Fprintf(ctx.Stderr, "ateam inbox: create read dir: %v\n", err)
			return
		}
		for _, seq := range chunk {
			name := strconv.Itoa(seq) + ".json"
			var err error
			if repeat[seq] {
				err = os.Remove(filepath.Join(inbox, name))
			} else {
				err = os.Rename(filepath.Join(inbox, name), filepath.Join(inbox, "read", name))
			}
			if err != nil {
				fmt.Fprintf(ctx.Stderr, "ateam inbox: clear %s: %v\n", name, err)
			}
		}
	}
}

// printInboxBlock prints run messages first, then at mail, in one block.
func printInboxBlock(ctx *cli.Context, runMsgs []inboxFile, messages []bd.Issue) {
	fmt.Fprintln(ctx.Stdout, "<system-reminder>")
	fmt.Fprintf(ctx.Stdout, "You have %d unread message(s): %s\n", len(runMsgs)+len(messages), quotedMailRule)
	for _, m := range runMsgs {
		fmt.Fprintf(ctx.Stdout, "\nfrom %s (run comment %d, %s):\n%s\n", mailHeaderField(m.Author), m.Seq, mailHeaderField(m.At), quoteMailText(m.Text))
	}
	printMessageEntries(ctx, messages)
	fmt.Fprintln(ctx.Stdout, "</system-reminder>")
}

func queryUnreadMessages(ctx *cli.Context, recipientID string) ([]bd.Issue, error) {
	var messages []bd.Issue
	if err := ctx.BD.RunJSON(&messages,
		"list",
		"--include-infra",
		"--assignee="+recipientID,
		"--exclude-label=read",
		"--status=open",
		"--json",
	); err != nil {
		return nil, err
	}
	return filterMessageType(messages), nil
}

// ── send ──────────────────────────────────────────────────────────────────────

// agentsJSONFunc is the function type for querying live bg sessions.
// Injected so tests can substitute a fake without touching os/exec.
type agentsJSONFunc func() ([]agentSession, error)

// resumeInitiativeFunc is the function type for escalating to ateam resume.
// launchPrompt/model are threaded through to resumeKong ("" = default /dri).
// Injected so tests can substitute a fake.
type resumeInitiativeFunc func(ctx *cli.Context, id, launchPrompt, model string) error

// agentSession is the subset of fields from `claude agents --json` relevant
// to ateam verbs.
//
// Field availability by session kind (from contract agent-teams-j9s §1):
//   - Every session:    CWD, Kind, Status (busy|idle|waiting), SessionID, StartedAt.
//   - Background only:  ID, Name, State (working|done).
//     Interactive sessions have no State/Name/ID; JSON absence is fine — Go
//     leaves the fields at their zero values ("").
//
// PID and Status are both absent (PID nil, Status "") for a tracked-but-dead
// session — one `claude agents --all --json` reports but has no live process
// backing it. Never branch on State; it's unreliable. Only PID presence and
// Status matter.
type agentSession struct {
	CWD       string `json:"cwd"`
	Kind      string `json:"kind"`      // "interactive" | "background"
	Status    string `json:"status"`    // "busy" | "idle" | "waiting"; absent for dead sessions
	Name      string `json:"name"`      // background sessions only
	State     string `json:"state"`     // unreliable; do not branch on this
	ID        string `json:"id"`        // short id for background sessions; used by claude stop/respawn
	PID       *int   `json:"pid"`       // nil => absent => tracked-but-dead session
	SessionID string `json:"sessionId"` // full session id present on all sessions
}

// defaultAgentsJSON runs `claude agents --json` and parses the result.
// Omits pid-less tracked-but-dead sessions — see defaultAgentsJSONAll.
func defaultAgentsJSON() ([]agentSession, error) {
	return runAgentsJSON("--json")
}

// defaultAgentsJSONAll runs `claude agents --all --json` and parses the
// result. --all surfaces pid-less tracked sessions that a plain
// `claude agents --json` omits; ateam send needs to see these to distinguish
// "recipient is idle" from "recipient's process is gone but claude still
// tracks it" (both require the same idle/pid-less handling in sendKong).
func defaultAgentsJSONAll() ([]agentSession, error) {
	return runAgentsJSON("--all", "--json")
}

// runAgentsJSON runs `claude agents <args...>` and parses the JSON result.
// Producer-level fix: bounded via runBoundedClaude (context.Background(), a
// self-contained per-call timeout — this DI seam's signature is shared by
// send/hung/reap-orphans/reap and stays unchanged), so an unbounded `claude
// agents` hang can no longer stall any of its callers.
func runAgentsJSON(args ...string) ([]agentSession, error) {
	out, err := runBoundedClaude(context.Background(), claudeCallTimeout, append([]string{"agents"}, args...)...)
	if err != nil {
		return nil, err
	}
	var sessions []agentSession
	if err := json.Unmarshal(out, &sessions); err != nil {
		return nil, fmt.Errorf("claude agents %s: parse: %w", strings.Join(args, " "), err)
	}
	return sessions, nil
}

// defaultResume runs `ateam resume <id>` via the resumeKong directly. It uses
// newProductionResumeKong (dispatch.go) — the same constructor
// RegisterDispatchKong's CLI "resume" verb uses — so this auto-resume
// escalation path gets every recreateWorktree seam (gitPrune, git, setup,
// prState, ...) the interactive verb gets; see that constructor's doc
// comment for why a hand-rolled literal here caused agent-teams-8st0.30.
func defaultResume(ctx *cli.Context, id, launchPrompt, model string) error {
	cmd := newProductionResumeKong()
	cmd.ID = id
	cmd.LaunchPrompt = launchPrompt
	cmd.Model = model
	return cmd.Run(ctx)
}

// hasLiveSession reports whether any session in sessions matches
// worktreePath (see matchSessionByWorktree).
func hasLiveSession(sessions []agentSession, worktreePath string) bool {
	return matchSessionByWorktree(sessions, worktreePath) != nil
}

// matchSessionByWorktree returns the session in sessions that best matches
// worktreePath. Background sessions carry Name = filepath.Base of the
// REGISTERED worktree they were dispatched with (`-n <name>`, dispatch.go)
// and Name stays stable even after the session's cwd wanders into a sibling
// track worktree — so Name is the durable initiative<->session link and is
// matched FIRST, preferring a PID-present (live) match over a PID-nil (dead)
// one so a live session always wins over a dead duplicate parked at the
// registered worktree's cwd (agent-teams-6rru.15; also fixes the mail-send
// duplicate-DRI bug at at-wisp-e50, since this helper backs messaging.go's
// liveness check too). Exact canonicalPath(CWD) equality remains a fallback
// for sessions with no Name (e.g. foreground/interactive sessions, which are
// never dispatched with `-n` and so can only be found by cwd).
//
// Precedence:
//  1. Name == filepath.Base(canonicalPath(worktreePath)) AND PID != nil.
//  2. Name == filepath.Base(canonicalPath(worktreePath)), any PID state.
//  3. exact canonicalPath(CWD) == canonicalPath(worktreePath).
//
// Returns nil if none match.
func matchSessionByWorktree(sessions []agentSession, worktreePath string) *agentSession {
	wantName := filepath.Base(canonicalPath(worktreePath))

	var deadNamed *agentSession
	for i := range sessions {
		if sessions[i].Name == "" || sessions[i].Name != wantName {
			continue
		}
		if sessions[i].PID != nil {
			return &sessions[i]
		}
		if deadNamed == nil {
			deadNamed = &sessions[i]
		}
	}
	if deadNamed != nil {
		return deadNamed
	}

	want := canonicalPath(worktreePath)
	for i := range sessions {
		if canonicalPath(sessions[i].CWD) == want {
			return &sessions[i]
		}
	}
	return nil
}

// sleeperFunc pauses execution for d. Injected so tests can substitute a no-op.
type sleeperFunc func(d time.Duration)

// defaultSleeper is time.Sleep, wired in as the production sleeperFunc.
func defaultSleeper(d time.Duration) {
	time.Sleep(d)
}

// doorbellExistsFunc reports whether the doorbell file at path still exists
// (i.e. no turn has consumed it yet via inbox-drain). Injected so tests can
// substitute a fake without touching the filesystem.
type doorbellExistsFunc func(path string) bool

// defaultDoorbellExists checks the real filesystem for path.
func defaultDoorbellExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// respawnFunc revives a tracked-but-dead or unresponsive session in place via
// `claude respawn <shortid>` (same sessionId, same single entry in
// `claude agents`, full conversation preserved — verified 6+ times). Injected
// so tests can substitute a fake without executing real claude commands.
type respawnFunc func(id string) error

// defaultRespawn execs `claude respawn <id>`.
func defaultRespawn(id string) error {
	cmd := exec.Command("claude", "respawn", id)
	return cmd.Run()
}

// resolveSender determines the mail envelope sender. An explicit --sender
// always wins (relay=human, hung_tick=hung-scan, route=pr-shepherd, and a
// human typing the CLI can override too) and never touches the filesystem, so
// those paths cannot be aborted by a cwd lookup. With no explicit sender, cwd
// is resolved best-effort: a send from the Steward's own session is stamped as
// the Steward (so model-driven steward->DRI mail is attributed to the steward
// rather than collapsing to git user.name), while every other session — and a
// cwd that cannot be read — keeps the git user.name fallback rather than
// failing the send.
func resolveSender(ctx *cli.Context, explicit string) string {
	if explicit != "" {
		return explicit
	}
	cwd, err := os.Getwd()
	if err != nil {
		return gitUserName()
	}
	return defaultSender(ctx, cwd)
}

// defaultSender picks the no-explicit-sender default for a known cwd: the
// Steward when the send originates from the Steward's session, otherwise git
// user.name.
func defaultSender(ctx *cli.Context, cwd string) string {
	if isStewardSession(ctx, cwd) {
		return StewardHandle
	}
	return gitUserName()
}

// gitUserName returns the current git user.name (best-effort; empty on error).
func gitUserName() string {
	cmd := exec.Command("git", "config", "--get", "user.name")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// touchFile creates or updates the modification time of path.
func touchFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	f.Close()
	now := time.Now()
	return os.Chtimes(path, now, now)
}

// recipientWorktree looks up the initiative by id, extracts its worktree
// path from the description, and returns the fetched issue alongside it so
// callers (sendKong.Run) can reuse it for session-set matching instead of
// fetching it a second time. The Steward is a machine-scoped singleton, not
// an initiative bead — id == StewardHandle resolves directly to
// StewardSessionDir instead of going through bd show (which would error,
// since "steward" isn't an initiative), so the liveness/deaf-check/respawn
// escalation below runs for the Steward exactly like it does for any other
// recipient (mirrors isStewardSession/resolveInboxRecipient's precedent).
// The returned bd.Issue is the zero value for the Steward case (unused by
// callers, since the Steward short-circuits to the worktree/Name match).
func recipientWorktree(ctx *cli.Context, id string) (bd.Issue, string, error) {
	if id == StewardHandle {
		return bd.Issue{}, StewardSessionDir(ctx), nil
	}
	issue, err := bd.ShowIssue(ctx.BD, id)
	if err != nil {
		return bd.Issue{}, "", fmt.Errorf("bd show %s: %w", id, err)
	}
	wt := initiative.Of(issue).Worktree
	if wt == "" {
		return bd.Issue{}, "", fmt.Errorf("initiative %s has no worktree: line", id)
	}
	return issue, wt, nil
}

// resolveMyInitiative finds the open initiative whose worktree: line matches
// cwd, or whose worktree: line is an ancestor directory of cwd (so `ateam
// mail inbox` resolves correctly from any subdirectory of a registered
// worktree, e.g. apps/mithril nested under the worktree root). When multiple
// registered initiatives are ancestors of cwd, the most specific (longest)
// worktree path wins. Returns the initiative id or an error if none matches.
func resolveMyInitiative(ctx *cli.Context, cwd string) (string, error) {
	issue, err := resolveMyInitiativeIssue(ctx, cwd)
	if err != nil {
		return "", err
	}
	return issue.ID, nil
}

func resolveMyInitiativeIssue(ctx *cli.Context, cwd string) (bd.Issue, error) {
	issues, err := listOpenIssues(ctx, false)
	if err != nil {
		return bd.Issue{}, err
	}
	return matchMyInitiativeIssue(issues, cwd)
}

// matchMyInitiativeIssue is the pure cwd-match core of resolveMyInitiativeIssue.
func matchMyInitiativeIssue(issues []bd.Issue, cwd string) (bd.Issue, error) {
	if match := matchByWorktreeOrAncestor(issues, cwd); match != nil {
		return *match, nil
	}
	return bd.Issue{}, fmt.Errorf("no initiative registered for worktree: %s", cwd)
}

// isStewardSession reports whether cwd is the Steward's own session
// directory (StewardSessionDir) or a subdirectory of it, identified by the
// contract's marker file (StewardSessionMarkerPath) existing on disk. Mirrors
// the marker-based branch wake-watcher.sh uses to recognize the Steward's
// session, symlink-normalised (canonicalPath) like every other cwd-vs-path
// comparison in this package.
func isStewardSession(ctx *cli.Context, cwd string) bool {
	marker := StewardSessionMarkerPath(ctx)
	if _, err := os.Stat(marker); err != nil {
		return false
	}
	sessionDir := canonicalPath(filepath.Dir(marker))
	wantCwd := canonicalPath(cwd)
	return wantCwd == sessionDir || strings.HasPrefix(wantCwd, sessionDir+string(filepath.Separator))
}

// resolveInboxRecipient resolves the recipient id `ateam mail inbox` queries
// and marks-read as: StewardHandle when cwd is the Steward's own session
// (isStewardSession), otherwise the open initiative whose worktree: line
// matches cwd (resolveMyInitiative, unchanged for every non-Steward caller).
func resolveInboxRecipient(ctx *cli.Context, cwd string) (string, error) {
	id, _, err := resolveInboxRecipientRuntime(ctx, cwd)
	return id, err
}

// resolveInboxRecipientRuntime returns whether the resolved recipient is a
// Codex initiative. Legacy or invalid runtime metadata still permits inbox
// consumption; it simply does not opt into the Codex doorbell contract.
//
// Resolution order: the Steward's own session (isStewardSession) always wins
// first. Next, a durable session tie (resolveInitiativeBySession), keyed on
// the CURRENT session's runtime-native id — this is what lets `ateam mail
// inbox` resolve correctly from a cwd that doesn't match any registered
// worktree (e.g. a nested subshell, or a session whose worktree moved), which
// the cwd-only path below cannot do. Only when no session id is available, or
// no open initiative is tied to it, does this fall through to
// resolveMyInitiativeIssue's pure-cwd match — UNCHANGED, since tie-session
// (SessionStart) depends on that resolution staying cwd-only.
func resolveInboxRecipientRuntime(ctx *cli.Context, cwd string) (string, bool, error) {
	if isStewardSession(ctx, cwd) {
		return StewardHandle, false, nil
	}

	// One open list serves both the session-tie match and the cwd match.
	issues, err := listOpenIssues(ctx, false)
	if err != nil {
		return "", false, err
	}
	if runtimeKind, sessionID, ok := currentRuntimeSessionID(); ok {
		if issue, found := matchInitiativeBySession(issues, runtimeKind, sessionID); found {
			resolvedKind, runtimeErr := sessionruntime.ResolveStored(initiative.Of(issue).Runtime)
			return issue.ID, runtimeErr == nil && resolvedKind == sessionruntime.Codex, nil
		}
	}

	issue, err := matchMyInitiativeIssue(issues, cwd)
	if err != nil {
		return "", false, err
	}
	runtimeKind, runtimeErr := sessionruntime.ResolveStored(initiative.Of(issue).Runtime)
	return issue.ID, runtimeErr == nil && runtimeKind == sessionruntime.Codex, nil
}

// currentRuntimeSessionID returns the calling process's own runtime kind and
// session id, read from whichever runtime-native env var is set — CODEX-FIRST.
//
// codexSessionIDEnvVar (CODEX_THREAD_ID) is checked before sessionIDEnvVar
// (CLAUDE_CODE_SESSION_ID) because CLAUDE_CODE_SESSION_ID has been observed,
// live, to LEAK into Codex tool subprocesses (inherited from a parent Claude
// process — see hung_tick.go:297's hazard note for the same leak surfacing
// elsewhere). CODEX_THREAD_ID's presence is therefore the reliable "I am
// Codex" signal: a Codex subprocess may have both set, but only
// CODEX_THREAD_ID identifies which session it actually is. If neither is
// set, ok is false and callers fall back to cwd-based resolution.
func currentRuntimeSessionID() (kind sessionruntime.Kind, sessionID string, ok bool) {
	if id := os.Getenv(codexSessionIDEnvVar); id != "" {
		return sessionruntime.Codex, id, true
	}
	if id := os.Getenv(sessionIDEnvVar); id != "" {
		return sessionruntime.Claude, id, true
	}
	return "", "", false
}

// sessionIDEnvVar is the env var Claude Code exports into every session's
// Bash env carrying that session's id (verified live against the
// steward-duplicate incident that motivated agent-teams-e3mq.31).
// checkStewardInboxGuard reads it to identify the calling session.
const sessionIDEnvVar = "CLAUDE_CODE_SESSION_ID"

// codexSessionIDEnvVar is the env var the Codex CLI injects, codex-native,
// into every tool subprocess it spawns, carrying that thread's id (the same
// value stored on the initiative's "session:" line for a Codex session — see
// docs/codex-runtime-contract.md §2.2). currentRuntimeSessionID checks this
// BEFORE sessionIDEnvVar (codex-first) because CLAUDE_CODE_SESSION_ID has
// been confirmed, live, to leak into Codex tool subprocesses inherited from a
// parent Claude process, which would otherwise misidentify a Codex session as
// Claude.
const codexSessionIDEnvVar = "CODEX_THREAD_ID"

// pidfileEntryPid and pidfileEntrySession parse a watcher pidfile entry of
// the form "pid<TAB>session_id" (or a bare pid for a pre-e3mq.30 entry,
// whose session is then unattributable — pidfileEntrySession returns "").
// This MUST mirror pidfile_pid/pidfile_session in
// plugins/agent-teams/hooks/scripts/lib/watcher-pidfile.sh exactly — that
// shell lib and this Go twin parse the one pidfile format the hooks and this
// guard both depend on; letting them drift reopens the singleton race
// e3mq.29/e3mq.30 closed.
func pidfileEntryPid(entry string) string {
	if idx := strings.IndexByte(entry, '\t'); idx >= 0 {
		return entry[:idx]
	}
	return entry
}

func pidfileEntrySession(entry string) string {
	if idx := strings.IndexByte(entry, '\t'); idx >= 0 {
		return entry[idx+1:]
	}
	return ""
}

// checkStewardInboxGuard enforces session-of-record protection for steward
// mail (agent-teams-e3mq.31): observed live, a duplicate steward session got
// every hook-level advisory and guard, yet still ran `ateam mail inbox` per
// its own startup playbook and would have consumed the incumbent's unread
// mail — mail consumption is a model-driven CLI call the hooks cannot
// intercept, so the backstop has to live here. Decision table mirrors
// inbox-drain.sh's foreign-watcher-live disarm rule exactly:
//
//   - pidfile absent/unreadable, or pid dead/unparseable -> proceed (nil):
//     no session-of-record to protect.
//   - pid alive and pidfile session == caller session -> proceed (nil):
//     the caller IS the session of record.
//   - caller env var unset/empty -> proceed (nil): the caller can't be
//     attributed, which keeps manual/debug invocations working — this guard
//     only fires on a positive mismatch, never on ambiguity.
//   - pid alive and pidfile session != caller session (including an
//     old-format entry, whose session is unattributable) -> refuse (error).
func checkStewardInboxGuard(ctx *cli.Context) error {
	callerSession := os.Getenv(sessionIDEnvVar)
	if callerSession == "" {
		return nil
	}

	pidfilePath := filepath.Join(ctx.Home, "mailbox", StewardHandle+".watcher.pid")
	data, err := os.ReadFile(pidfilePath)
	if err != nil {
		return nil // no pidfile -> no session-of-record to protect
	}

	entry := strings.TrimRight(string(data), "\n")
	pid, err := strconv.Atoi(pidfileEntryPid(entry))
	if err != nil || pid <= 0 || !pidAlive(pid) {
		return nil // dead/unparseable pidfile -> no session-of-record to protect
	}

	pidfileSession := pidfileEntrySession(entry)
	if pidfileSession != "" && pidfileSession == callerSession {
		return nil // caller is the session of record
	}

	sessionDesc := pidfileSession
	if sessionDesc == "" {
		sessionDesc = "unknown"
	}
	return fmt.Errorf(
		"ateam inbox: refusing to read steward mail: another steward session of record exists "+
			"(watcher pid %d held by session %s). You appear to be a DUPLICATE steward session. "+
			"Announce to the human: 'Looks like I'm a duplicate steward — shut down my session "+
			"(claude stop <your-session-short-id>)' and do nothing else.",
		pid, sessionDesc)
}

// filterMessageType returns only issues with IssueType == "message".
func filterMessageType(issues []bd.Issue) []bd.Issue {
	var out []bd.Issue
	for _, iss := range issues {
		if iss.IssueType == "message" {
			out = append(out, iss)
		}
	}
	return out
}

// printMessageEntries prints each at message and the re-read footer. It prints
// nothing for an empty list.
func printMessageEntries(ctx *cli.Context, messages []bd.Issue) {
	if len(messages) == 0 {
		return
	}
	for _, msg := range messages {
		sender := senderFromNotes(msg.Notes)
		if sender == "" {
			sender = msg.CreatedBy
		}
		if text, ok := verifiedOwnerMail(ctx, msg, sender); ok {
			fmt.Fprintf(ctx.Stdout, "\n[%s] from: %s (verified by the relay on this machine)\n%s\n", mailHeaderField(msg.ID), ownermsg.MailSender, quoteMailText(text))
			continue
		}
		fmt.Fprintf(ctx.Stdout, "\n[%s] from: %s\n%s\n", mailHeaderField(msg.ID), mailSender(sender), quoteMailText(msg.Description))
	}
	fmt.Fprintln(ctx.Stdout, "To re-read a consumed message:")
	for _, msg := range messages {
		fmt.Fprintf(ctx.Stdout, "  ateam show %s\n", msg.ID)
	}
}

// senderFromNotes extracts the sender from a "from: <sender>" line in notes.
func senderFromNotes(notes string) string {
	for _, line := range strings.Split(notes, "\n") {
		if strings.HasPrefix(line, "from: ") {
			return strings.TrimPrefix(line, "from: ")
		}
	}
	return ""
}

// markMessageRead adds the 'read' label and delivery ack labels to a message
// bead, then closes it. Closing is idempotent — `bd close` on an
// already-closed bead succeeds as a no-op, so a re-drain (or a duplicate
// inbox read) never fails here.
func markMessageRead(ctx *cli.Context, msgID, myID, ts string) error {
	// One update for the read and two-phase delivery ack labels; label
	// adds and the delivery:pending removal are idempotent.
	if _, err := ctx.BD.Run("update", msgID,
		"--add-label", "read",
		"--add-label", "delivery:acked",
		"--add-label", "delivery-acked-by:"+myID,
		"--add-label", "delivery-acked-at:"+ts,
		"--remove-label", "delivery:pending",
	); err != nil {
		return fmt.Errorf("ack message: %w", err)
	}
	// Auto-close on read. Fires only here (post-ack), never on delivery —
	// unread/pending messages and messages to a dead initiative stay open.
	// --force: bd 1.3.0 refuses close when assignee != actor, and mail
	// wisps are assigned to the recipient initiative while ateam's actor
	// resolves to the git user — never the recipient. Mail is single-owner
	// (only the recipient ever closes its own wisp), so the concurrent-
	// reclaim race the guard protects against doesn't apply here.
	// bd close, not update --status closed: only close records close_reason.
	if _, err := ctx.BD.Run("close", msgID, "--force"); err != nil {
		return fmt.Errorf("close message: %w", err)
	}
	return nil
}

// poHandleArea reports the area named by a po-<area> mail handle. A recipient
// that does not start with the prefix, or whose remainder is not a valid area,
// is not a PO handle.
func poHandleArea(recipient string) (string, bool) {
	area, ok := strings.CutPrefix(recipient, initiative.POHandlePrefix)
	if !ok || po.ValidateArea(area) != nil {
		return "", false
	}
	return area, true
}

// resolvePOHandle returns the id of the one open initiative whose po-area is
// area. Zero or several matches are errors and nothing is sent.
func resolvePOHandle(ctx *cli.Context, area string) (string, error) {
	issues, err := listOpenIssues(ctx, false)
	if err != nil {
		return "", fmt.Errorf("ateam send: resolve %s%s: %w", initiative.POHandlePrefix, area, err)
	}
	var ids []string
	for _, iss := range issues {
		if a, _, ok := initiative.PO(iss); ok && a == area {
			ids = append(ids, iss.ID)
		}
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("ateam send: no PO for area %s; start one with ateam po start", area)
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("ateam send: more than one PO for area %s: %s; nothing sent", area, strings.Join(ids, ", "))
}
