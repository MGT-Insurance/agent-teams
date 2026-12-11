package eval

import (
	"errors"
	"io"
)

// GradeResult is one JSON object per initiative, one per line, that
// `eval grade` writes to stdout (frozen contract, agent-teams-q7a5.30).
// Sessions come from the initiative's session: lines, not ~/.claude/jobs
// discovery.
//
//	{"initiative":"<id>","sessions":["<uuid>",...],
//	 "missingTranscripts":["<uuid>",...],
//	 "costUSD":<float>,"unpricedModels":["..."],"inputTokens":<int>,
//	 "outputTokens":<int>,"turns":<int>,"toolCalls":<int>,
//	 "elapsedSeconds":<int>,
//	 "leadEdits":{"count":<int>,"events":[{"ts":"<RFC3339>",
//	   "session":"<uuid>","tool":"Edit|Write|NotebookEdit|Bash",
//	   "ref":"<file or command, 200 chars max>"}]},
//	 "laterCorrections":{"checked":<bool>,"commits":[{"sha":"<sha>",
//	   "subject":"<s>","date":"<YYYY-MM-DD>","files":["..."]}]}}
//
// leadEdits counts only top-level (lead) transcripts, not subagents/: Edit,
// Write, and NotebookEdit calls, and Bash calls that write repo files
// (sed -i, perl -pi/-0pi, > or >> redirects into the worktree, tee, git
// commit). laterCorrections lists commits within 30 days after a PR's merge
// commit that change a line the merge commit added; checked is false when the
// repo or merge commit is not on this machine.
type GradeResult struct {
	Initiative         string           `json:"initiative"`
	Sessions           []string         `json:"sessions"`
	MissingTranscripts []string         `json:"missingTranscripts"`
	CostUSD            float64          `json:"costUSD"`
	UnpricedModels     []string         `json:"unpricedModels"`
	InputTokens        int64            `json:"inputTokens"`
	OutputTokens       int64            `json:"outputTokens"`
	Turns              int              `json:"turns"`
	ToolCalls          int              `json:"toolCalls"`
	ElapsedSeconds     int64            `json:"elapsedSeconds"`
	LeadEdits          GradeLeadEdits   `json:"leadEdits"`
	LaterCorrections   GradeCorrections `json:"laterCorrections"`
}

// GradeLeadEdits counts file writes made by lead sessions.
type GradeLeadEdits struct {
	Count  int              `json:"count"`
	Events []GradeEditEvent `json:"events"`
}

// GradeEditEvent is one lead write. Ts is RFC3339; Tool is one of Edit,
// Write, NotebookEdit, Bash; Ref is the file or command, at most 200 chars.
type GradeEditEvent struct {
	Ts      string `json:"ts"`
	Session string `json:"session"`
	Tool    string `json:"tool"`
	Ref     string `json:"ref"`
}

// GradeCorrections lists later commits that changed lines a PR merge added.
type GradeCorrections struct {
	Checked bool                  `json:"checked"`
	Commits []GradeCorrectionItem `json:"commits"`
}

// GradeCorrectionItem is one correcting commit. Date is YYYY-MM-DD.
type GradeCorrectionItem struct {
	SHA     string   `json:"sha"`
	Subject string   `json:"subject"`
	Date    string   `json:"date"`
	Files   []string `json:"files"`
}

// Grade writes one GradeResult JSON line per initiative id to w. It returns
// nil only when every id was graded; the CLI prints one stderr line per
// failed id and exits nonzero otherwise. It makes no judge, model, or network
// call. Track D owns this file; the body is a stub until then.
func Grade(ids []string, w io.Writer) error {
	return errors.New("eval grade: not implemented")
}
