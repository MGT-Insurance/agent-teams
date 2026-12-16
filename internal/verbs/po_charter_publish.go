package verbs

import (
	"github.com/mgt-insurance/agent-teams/internal/gitutil"
)

// poCharterPublish is the ONE publish seam of `ateam po charter write`
// (internal/po/doc.go section 9 item 6). Swapping to the PR flow replaces
// pushCharterToMain only.
var poCharterPublish = pushCharterToMain

// pushCharterToMain pushes the workspace HEAD straight to origin main, once
// (no fetch, no retry), and returns the "published: ..." output line. A
// failure is reported in the line, not as an error: the charter is already
// saved and committed locally.
func pushCharterToMain(g *gitutil.Runner, repo string) (line string, err error) {
	if perr := g.PushHead(repo, "origin", "refs/heads/main"); perr != nil {
		return "published: failed: " + perr.Error(), nil
	}
	return "published: origin/main", nil
}
