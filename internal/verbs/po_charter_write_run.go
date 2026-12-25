package verbs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/gitutil"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
	"github.com/mgt-insurance/agent-teams/internal/po"
	"github.com/mgt-insurance/agent-teams/internal/workspace"
)

// poCharterWriteRun implements `ateam po charter write (--mail <file> | --mail-id <id>)`
// (internal/po/doc.go section 9 item 6): the only writer of a local charter.
// Every check runs before any write; then write, commit only the charter
// path, publish.
func poCharterWriteRun(ctx *cli.Context, c *poCharterWriteKong) error {
	const verb = "ateam po charter write"
	if role := os.Getenv("ATEAM_ROLE"); role == "po" {
		return cli.Usagef("%s: refused: ATEAM_ROLE is po; only the steward may write a charter", verb)
	}
	raw, sender, assignee, err := charterMailSource(ctx, c)
	if err != nil {
		return err
	}
	mail, err := po.ParseCharterMail(raw)
	if err != nil {
		return cli.Usagef("%s: %v", verb, err)
	}
	area := mail.Area
	if err := po.ValidateArea(area); err != nil {
		return cli.Usagef("%s: %v", verb, err)
	}

	var open []bd.Issue
	if err := ctx.BD.RunJSON(&open, "list", "--status=open", "--limit=0", "--json"); err != nil {
		return err
	}
	var registered string
	var ids []string
	for _, iss := range open {
		if a, ch, ok := initiative.PO(iss); ok && a == area {
			ids = append(ids, iss.ID)
			registered = ch
		}
	}
	switch len(ids) {
	case 0:
		return cli.Usagef("%s: refused: no open PO initiative for area %s", verb, area)
	case 1:
	default:
		return cli.Usagef("%s: refused: two open PO initiatives for area %s: %s and %s", verb, area, ids[0], ids[1])
	}

	if mail.PO != initiative.POHandlePrefix+area {
		return cli.Usagef("%s: refused: mail po %q is not %s%s", verb, mail.PO, initiative.POHandlePrefix, area)
	}
	if c.MailID != "" && sender != mail.PO {
		shown := mailSender(sender)
		if shown == sender {
			shown = fmt.Sprintf("%q", sender)
		}
		return cli.Usagef("%s: refused: message %s is from %s, not %s", verb, c.MailID, shown, mail.PO)
	}
	if c.MailID != "" && assignee != StewardHandle {
		return cli.Usagef("%s: refused: message %s was addressed to %q, not %s", verb, c.MailID, assignee, StewardHandle)
	}
	if mail.Charter != registered {
		return cli.Usagef("%s: refused: mail charter %q is not the registered charter %q", verb, mail.Charter, registered)
	}
	home := workspace.Home()
	rel := filepath.Join(initiative.POChartersDir, area+".md")
	path := filepath.Join(home, rel)
	if filepath.Clean(registered) != path {
		return cli.Usagef("%s: refused: registered charter %q is not %s", verb, registered, path)
	}
	ch, viol := po.CheckCharter(mail.File)
	if len(viol) > 0 {
		return cli.Usagef("%s: refused: charter file is invalid: %s: %s", verb, viol[0].Rule, viol[0].Msg)
	}
	if ch.Area != area {
		return cli.Usagef("%s: refused: charter area %q does not match %q", verb, ch.Area, area)
	}

	g := gitutil.New()
	top, err := g.RepoRoot(home)
	if err != nil {
		return cli.Usagef("%s: refused: %s is not a git work tree", verb, home)
	}
	if !samePath(top, home) {
		return cli.Usagef("%s: refused: %s is not the top of a git work tree (top is %s)", verb, home, top)
	}
	if br, err := g.CurrentBranch(home); err != nil || br != "main" {
		return cli.Usagef("%s: refused: %s is on branch %q, not main", verb, home, br)
	}
	if err := syncMainFromOrigin(ctx, g, home); err != nil {
		return cli.Usagef("%s: %v", verb, err)
	}

	prior, rerr := os.ReadFile(path)
	exists := rerr == nil
	if rerr != nil && !os.IsNotExist(rerr) {
		return fmt.Errorf("%s: %w", verb, rerr)
	}
	switch {
	case mail.Change == po.CharterChangeNew && exists:
		return cli.Usagef("%s: refused: change is new but %s already exists", verb, path)
	case mail.Change == po.CharterChangeEdit && !exists:
		return cli.Usagef("%s: refused: change is edit but %s does not exist", verb, path)
	case mail.Change == po.CharterChangeEdit && bytes.Equal(prior, mail.File):
		return cli.Usagef("%s: refused: charter unchanged", verb)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("%s: %w", verb, err)
	}
	if err := writeFileAtomic(path, mail.File); err != nil {
		return fmt.Errorf("%s: %w", verb, err)
	}
	sum := sha256.Sum256(mail.File)
	sha8 := hex.EncodeToString(sum[:])[:8]
	msg := fmt.Sprintf("po-charter: %s %s %s\n\n%s\n", area, mail.Change, sha8, mail.Summary)
	short, err := g.CommitPaths(home, msg, rel)
	if err != nil {
		if exists {
			_ = writeFileAtomic(path, prior)
		} else {
			_ = os.Remove(path)
		}
		return cli.Usagef("%s: refused: commit failed, charter restored: %v", verb, err)
	}
	line, _ := poCharterPublish(g, home)

	fmt.Fprintf(ctx.Stdout, "charter: %s\n", path)
	fmt.Fprintf(ctx.Stdout, "sha256: %s\n", sha8)
	fmt.Fprintf(ctx.Stdout, "written: %s\n", mail.Change)
	fmt.Fprintf(ctx.Stdout, "commit: %s\n", short)
	fmt.Fprintln(ctx.Stdout, line)
	return nil
}

// charterMailSource returns the mail body and, for --mail-id, the message's
// recorded sender. Exactly one of --mail and --mail-id is given. --mail-id
// reads the message bead's body from the workspace itself, so the steward
// never retypes the charter; the sender is the "from:" note `ateam mail send`
// records (the same signal the steward's envelope guard trusts).
func charterMailSource(ctx *cli.Context, c *poCharterWriteKong) ([]byte, string, string, error) {
	const verb = "ateam po charter write"
	switch {
	case c.Mail != "" && c.MailID != "":
		return nil, "", "", cli.Usagef("%s: give exactly one of --mail and --mail-id", verb)
	case c.Mail == "" && c.MailID == "":
		return nil, "", "", cli.Usagef("%s: give --mail <file> or --mail-id <id>", verb)
	case c.Mail != "":
		raw, err := os.ReadFile(c.Mail)
		if err != nil {
			return nil, "", "", fmt.Errorf("%s: %w", verb, err)
		}
		return raw, "", "", nil
	}
	var found []bd.Issue
	if err := ctx.BD.RunJSON(&found, "show", c.MailID, "--json"); err != nil {
		return nil, "", "", fmt.Errorf("%s: read message %s: %w", verb, c.MailID, err)
	}
	if len(found) != 1 || found[0].ID != c.MailID {
		return nil, "", "", cli.Usagef("%s: refused: message %s not found", verb, c.MailID)
	}
	msg := found[0]
	if msg.IssueType != "message" {
		return nil, "", "", cli.Usagef("%s: refused: %s is not a message", verb, c.MailID)
	}
	sender := senderFromNotes(msg.Notes)
	if sender == "" {
		sender = msg.CreatedBy
	}
	return []byte(msg.Description), sender, msg.Assignee, nil
}

// syncMainFromOrigin brings the workspace's main up to origin/main before the
// charter is written, so the single publish push is not rejected non-ff when
// another machine has pushed. A fetch failure (offline) does not refuse; a
// diverged main or a failed fast-forward does, before anything is written.
func syncMainFromOrigin(ctx *cli.Context, g *gitutil.Runner, home string) error {
	if err := g.Fetch(home, "origin", "main"); err != nil {
		return nil
	}
	ahead, behind, err := g.AheadBehind(home, "origin/main")
	if err != nil || behind == 0 {
		return nil
	}
	const diverged = "refused: workspace main has diverged from origin/main; sync ~/.agent-teams first"
	if ahead > 0 {
		return fmt.Errorf(diverged)
	}
	short, err := g.FastForward(home, "origin/main")
	if err != nil {
		return fmt.Errorf("refused: could not fast-forward main from origin/main: %v", err)
	}
	fmt.Fprintf(ctx.Stderr, "synced: origin/main %s\n", short)
	return nil
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// writeFileAtomic writes data to a temp file in path's directory, then
// renames it over path.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".charter-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
