package initiative

import (
	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/po"
)

// Shared names for the local PO host (internal/po/doc.go section 9). They live
// here so no track has to edit a contract file to agree on them.
const (
	// POHandlePrefix prefixes the mail handle of a local PO: "po-<area>".
	POHandlePrefix = "po-"
	// POHomeDir is the directory under $ATH holding each PO's home,
	// $ATH/po/po-<area>.
	POHomeDir = "po"
	// POSessionsDir is the directory under $ATH holding the session markers,
	// $ATH/po-sessions/<CLAUDE_CODE_SESSION_ID>.
	POSessionsDir = "po-sessions"
	// POChartersDir is the directory under $ATH holding each local PO's
	// charter, $ATH/po-charters/<area>.md, a plain file tracked by git in the
	// workspace repo (internal/po/doc.go section 9 item 6).
	POChartersDir = "po-charters"
	// POIdeaFile is the file under a PO's home holding the human's idea text,
	// <home>/idea.md, written by ateam po start --idea only when absent.
	POIdeaFile = "idea.md"
)

// PO reports whether iss is a local product-owner initiative and, if so, its
// area and absolute charter path. ok requires both "po-area:" and "charter:"
// field lines (the one matching rule, frozen item 1 in doc.go) and an area
// that passes po.ValidateArea. It is the one PO-shaped predicate, like
// [ReviewPRURL]: every consumer calls it and nobody re-scans lines.
func PO(iss bd.Issue) (area, charter string, ok bool) {
	lines := all(iss)
	area = first(lines, "po-area")
	charter = first(lines, "charter")
	if area == "" || charter == "" || po.ValidateArea(area) != nil {
		return "", "", false
	}
	return area, charter, true
}
