package eval

import (
	"errors"
	"io"
)

// TaskCheckResult is the single JSON object `eval task-check` writes to
// stdout (frozen contract, agent-teams-q7a5.30):
//
//	{"task":"<id>","start":{"commit":"<sha>","exit":<int>},
//	 "fix":{"commit":"<sha>","exit":<int>},
//	 "report":{"checked":<bool>,"ok":<bool>},"ok":<bool>}
//
// ok is true only when the pass command fails at the start commit, passes at
// the fix commit, and (when report is set) the report check holds. The
// process exits 0 iff ok.
type TaskCheckResult struct {
	Task   string          `json:"task"`
	Start  TaskCheckCommit `json:"start"`
	Fix    TaskCheckCommit `json:"fix"`
	Report TaskCheckReport `json:"report"`
	OK     bool            `json:"ok"`
}

// TaskCheckCommit is the pass command's outcome at one commit.
type TaskCheckCommit struct {
	Commit string `json:"commit"`
	Exit   int    `json:"exit"`
}

// TaskCheckReport is the report-pattern outcome. Checked is false when the
// task sets no passCheck.report.
type TaskCheckReport struct {
	Checked bool `json:"checked"`
	OK      bool `json:"ok"`
}

// TaskCheck loads the task file at path, proves its pass check (fails at
// fixtureRef, passes at fixCommit) in two temporary detached worktrees of the
// resolved fixture clone, and writes a TaskCheckResult to w. It removes the
// worktrees on every path and makes no dispatch, judge, or model call.
// Track C owns this file; the body is a stub until then.
func TaskCheck(path string, w io.Writer) error {
	return errors.New("eval task-check: not implemented")
}
