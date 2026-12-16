package verbs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
	"github.com/mgt-insurance/agent-teams/internal/po"
)

// poStartRun implements `ateam po start <area> --charter <path>`: find or
// register the one local PO initiative for the area (internal/po/doc.go
// section 9 items 1, 6, 10), then launch it through resumeKong, whose PO
// branch starts the po skill. It never calls `ateam register`/createEpic:
// a PO has no repo and no epic.
func poStartRun(ctx *cli.Context, c *poStartKong) error {
	if _, _, ok := dispatcherRun(); ok {
		return cli.Usagef("ateam po start: local POs are laptop-only; refused inside a Dispatcher run")
	}
	if err := po.ValidateArea(c.Area); err != nil {
		return cli.Usagef("ateam po start: %v", err)
	}
	charter := c.Charter
	drafting := charter == ""
	if drafting {
		charter = filepath.Join(ctx.Home, initiative.POChartersDir, c.Area+".md")
		if err := os.MkdirAll(filepath.Dir(charter), 0o755); err != nil {
			return fmt.Errorf("ateam po start: %w", err)
		}
	}
	charter, err := filepath.Abs(charter)
	if err != nil {
		return fmt.Errorf("ateam po start: %w", err)
	}
	if strings.IndexFunc(charter, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return cli.Usagef("ateam po start: charter path %q contains whitespace or control characters; move the charter to a plain path", charter)
	}
	data, err := os.ReadFile(charter)
	switch {
	case err != nil && drafting && os.IsNotExist(err):
		// Drafting mode: the charter does not exist yet.
	case err != nil:
		return fmt.Errorf("ateam po start: %w", err)
	default:
		ch, viol := po.CheckCharter(data)
		if len(viol) > 0 {
			for _, v := range viol {
				fmt.Fprintf(ctx.Stderr, "%s: %s\n", v.Rule, v.Msg)
			}
			return cli.Usagef("ateam po start: charter %s is invalid", charter)
		}
		if ch.Area != c.Area {
			return cli.Usagef("ateam po start: charter area %q does not match %q", ch.Area, c.Area)
		}
	}

	var open []bd.Issue
	if err := ctx.BD.RunJSON(&open, "list", "--status=open", "--limit=0", "--json"); err != nil {
		return err
	}
	var matches []bd.Issue
	for _, iss := range open {
		if a, _, ok := initiative.PO(iss); ok && a == c.Area {
			matches = append(matches, iss)
		}
	}
	if len(matches) > 1 {
		return fmt.Errorf("ateam po start: two open PO initiatives for area %s: %s and %s", c.Area, matches[0].ID, matches[1].ID)
	}

	var id string
	if len(matches) == 1 {
		id = matches[0].ID
		if _, stored, _ := initiative.PO(matches[0]); stored != charter {
			fmt.Fprintf(ctx.Stderr, "ateam po start: note: %s keeps its registered charter %s (not %s)\n", id, stored, charter)
		}
	} else {
		id, err = poRegister(ctx, c.Area, charter)
		if err != nil {
			return err
		}
	}

	if c.Idea != "" {
		if err := poWriteIdea(ctx, c.Area, c.Idea); err != nil {
			return err
		}
	}

	resume := c.resume
	if resume == nil {
		resume = newProductionResumeKong()
		resume.agentsFunc = defaultAgentsJSONAll
		resume.stopSession = defaultStopSession
	}
	resume.ID = id
	resume.Supersede = c.Supersede

	if err := resume.Run(ctx); err != nil {
		return err
	}
	fmt.Fprintf(ctx.Stdout, "po: %s\n", c.Area)
	fmt.Fprintf(ctx.Stdout, "initiative_id: %s\n", id)
	fmt.Fprintf(ctx.Stdout, "home: %s\n", poHome(ctx, c.Area))
	fmt.Fprintf(ctx.Stdout, "handle: %s%s\n", initiative.POHandlePrefix, c.Area)
	return nil
}

// poWriteIdea writes <home>/idea.md only when it is absent.
func poWriteIdea(ctx *cli.Context, area, idea string) error {
	home := poHome(ctx, area)
	if err := os.MkdirAll(home, 0o755); err != nil {
		return fmt.Errorf("ateam po start: create home: %w", err)
	}
	path := filepath.Join(home, initiative.POIdeaFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if os.IsExist(err) {
		fmt.Fprintf(ctx.Stderr, "ateam po start: note: %s already exists; --idea ignored\n", path)
		return nil
	}
	if err != nil {
		return fmt.Errorf("ateam po start: %w", err)
	}
	_, werr := f.WriteString(idea + "\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("ateam po start: %w", werr)
	}
	return nil
}

func poHome(ctx *cli.Context, area string) string {
	return filepath.Join(ctx.Home, initiative.POHomeDir, initiative.POHandlePrefix+area)
}

// poRegister creates the PO's home directory and its initiative bead in the
// global workspace and returns the new initiative id.
func poRegister(ctx *cli.Context, area, charter string) (string, error) {
	home := poHome(ctx, area)
	if err := os.MkdirAll(home, 0o755); err != nil {
		return "", fmt.Errorf("ateam po start: create home: %w", err)
	}
	plan, err := initiative.New(initiative.Fields{
		Problem:  "Product owner host for area " + area,
		Worktree: home,
		Mode:     "bg",
		Runtime:  "claude",
	})
	if err != nil {
		return "", fmt.Errorf("ateam po start: %w", err)
	}
	body := plan.Description + "po-area: " + area + "\ncharter: " + charter + "\n"

	tmp, err := os.CreateTemp("", "ateam-po-start-*")
	if err != nil {
		return "", fmt.Errorf("ateam po start: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.WriteString(body)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", fmt.Errorf("ateam po start: %w", werr)
	}
	bodyFile := tmp.Name()
	if whereBody, cleanup := appendWhereToBody(ctx, bodyFile); cleanup != nil {
		bodyFile = whereBody
		defer cleanup()
	}

	var issue bd.Issue
	if err := ctx.BD.RunJSON(&issue, "create",
		"--title=PO: "+area,
		"--type=task",
		"--priority=2",
		"--body-file="+bodyFile,
		"--json",
	); err != nil {
		return "", err
	}
	if issue.ID == "" {
		return "", cli.Depf("ateam po start: bd create returned no id")
	}
	return issue.ID, nil
}
