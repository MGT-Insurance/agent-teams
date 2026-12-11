package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// TaskSpec is one JSON file per fixture task under eval/tasks/.
type TaskSpec struct {
	ID          string `json:"id"`          // "webapp-bugfix-1"
	Archetype   string `json:"archetype"`   // "webapp-bugfix"
	RunShape    string `json:"runShape"`    // "implement" | "pr-review" | "plan-only"
	FixtureRepo string `json:"fixtureRepo"` // OUT-OF-REPO fixture reference: a git URL or a resolvable
	// fixture name — NEVER a path inside the agent-teams repo.
	// Resolved to a local clone under the fixtures cache (see below).
	FixtureRef         string   `json:"fixtureRef"`         // pinned tag/branch/commit the run starts from
	Problem            string   `json:"problem"`            // problem statement handed to /dri
	AcceptanceCriteria []string `json:"acceptanceCriteria"` // authored; the LLM judge consumes these
	BuildCheck         string   `json:"buildCheck"`         // shell cmd run against produced diff; exit 0 = objective-floor green

	// Optional fields for `eval task-check` (frozen contract, agent-teams-q7a5.30).
	// Task files live at eval/tasks/<id>.json; hidden files live under
	// eval/tasks/<id>/hidden/. Validate does not require any of these, so
	// run/collect keep loading task files that omit them.

	// TaskType is one of "research", "greenfield", "ux-bug", "backend-bug",
	// "test-series", "triage", "pr-review".
	TaskType string `json:"taskType,omitempty"`
	// Source records where the task came from.
	Source *TaskSource `json:"source,omitempty"`
	// FixCommit is the commit where PassCheck must pass. FixtureRef stays the
	// start commit, where PassCheck must fail.
	FixCommit string `json:"fixCommit,omitempty"`
	// PassCheck is the objective check that task-check proves.
	PassCheck *PassCheck `json:"passCheck,omitempty"`
}

// TaskSource names the initiative and pull request a task was derived from.
type TaskSource struct {
	Initiative string `json:"initiative,omitempty"` // "at-xxxx"
	PR         string `json:"pr,omitempty"`         // "<owner/repo>#<n>"
}

// PassCheck is the objective pass check for a task.
type PassCheck struct {
	// Command is a shell command run at the repo root; exit 0 = pass.
	Command string `json:"command"`
	// HiddenTests are copied in before Command runs and never appear in a
	// run's worktree.
	HiddenTests []HiddenTest `json:"hiddenTests,omitempty"`
	// Report applies to triage and pr-review tasks: patterns the agent's
	// written report must match.
	Report *ReportCheck `json:"report,omitempty"`
}

// HiddenTest maps a file stored under eval/tasks/<id>/hidden/ to a
// repo-relative destination.
type HiddenTest struct {
	From string `json:"from"` // "eval/tasks/<id>/hidden/<file>"
	To   string `json:"to"`   // repo-relative path
}

// ReportCheck lists regular expressions a written report must match.
type ReportCheck struct {
	Required      []string `json:"required"`
	ReferencePath string   `json:"referencePath,omitempty"` // "eval/tasks/<id>/reference-report.md"
}

// LoadTaskSpec reads and validates the TaskSpec JSON file at path.
func LoadTaskSpec(path string) (TaskSpec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return TaskSpec{}, fmt.Errorf("eval: load task spec %s: %w", path, err)
	}
	var task TaskSpec
	if err := json.Unmarshal(data, &task); err != nil {
		return TaskSpec{}, fmt.Errorf("eval: parse task spec %s: %w", path, err)
	}
	if err := task.Validate(); err != nil {
		return TaskSpec{}, fmt.Errorf("eval: task spec %s: %w", path, err)
	}
	return task, nil
}

// Validate reports an error naming every required field that is empty.
func (t TaskSpec) Validate() error {
	var missing []string
	if t.ID == "" {
		missing = append(missing, "id")
	}
	if t.Archetype == "" {
		missing = append(missing, "archetype")
	}
	if t.RunShape == "" {
		missing = append(missing, "runShape")
	}
	if t.FixtureRepo == "" {
		missing = append(missing, "fixtureRepo")
	}
	if t.FixtureRef == "" {
		missing = append(missing, "fixtureRef")
	}
	if t.Problem == "" {
		missing = append(missing, "problem")
	}
	if t.BuildCheck == "" {
		missing = append(missing, "buildCheck")
	}
	if len(t.AcceptanceCriteria) == 0 {
		missing = append(missing, "acceptanceCriteria")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required field(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

// ValidateForTaskCheck reports an error naming every field `eval task-check`
// requires that is empty: fixtureRepo, fixtureRef, fixCommit, problem,
// taskType, and passCheck.command.
func (t TaskSpec) ValidateForTaskCheck() error {
	var missing []string
	if t.FixtureRepo == "" {
		missing = append(missing, "fixtureRepo")
	}
	if t.FixtureRef == "" {
		missing = append(missing, "fixtureRef")
	}
	if t.FixCommit == "" {
		missing = append(missing, "fixCommit")
	}
	if t.Problem == "" {
		missing = append(missing, "problem")
	}
	if t.TaskType == "" {
		missing = append(missing, "taskType")
	}
	if t.PassCheck == nil || t.PassCheck.Command == "" {
		missing = append(missing, "passCheck.command")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required field(s): %s", strings.Join(missing, ", "))
	}
	return nil
}
