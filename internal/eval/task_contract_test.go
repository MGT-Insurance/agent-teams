package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskSpec_OptionalContractFieldsLoadAndValidate(t *testing.T) {
	spec := `{
  "id": "at-triage-relay-1",
  "archetype": "triage",
  "runShape": "plan-only",
  "fixtureRepo": "https://example.com/repo.git",
  "fixtureRef": "1c76942",
  "problem": "why did X fail",
  "acceptanceCriteria": ["names the file"],
  "buildCheck": "true",
  "taskType": "triage",
  "source": {"initiative": "at-dojwm", "pr": "owner/repo#298"},
  "fixCommit": "b2b1df8",
  "passCheck": {
    "command": "go test ./...",
    "hiddenTests": [{"from": "eval/tasks/at-triage-relay-1/hidden/a_test.go", "to": "internal/a_test.go"}],
    "report": {"required": ["a\\.go"], "referencePath": "eval/tasks/at-triage-relay-1/reference-report.md"}
  }
}`
	path := filepath.Join(t.TempDir(), "task.json")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := LoadTaskSpec(path)
	if err != nil {
		t.Fatalf("LoadTaskSpec: %v", err)
	}
	if task.TaskType != "triage" || task.FixCommit != "b2b1df8" || task.Source == nil || task.Source.PR != "owner/repo#298" {
		t.Errorf("optional fields not decoded: %+v", task)
	}
	if task.PassCheck == nil || len(task.PassCheck.HiddenTests) != 1 || task.PassCheck.Report == nil {
		t.Fatalf("passCheck not decoded: %+v", task.PassCheck)
	}
	if err := task.ValidateForTaskCheck(); err != nil {
		t.Errorf("ValidateForTaskCheck: %v", err)
	}

	// An existing-shape task omits every new field and still validates for run/collect.
	out, err := json.Marshal(TaskSpec{})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"taskType", "source", "fixCommit", "passCheck"} {
		if strings.Contains(string(out), key) {
			t.Errorf("zero TaskSpec marshals %q; optional fields must be omitempty", key)
		}
	}
}

func TestValidateForTaskCheck_NamesEveryMissingField(t *testing.T) {
	err := TaskSpec{}.ValidateForTaskCheck()
	if err == nil {
		t.Fatal("expected an error for an empty TaskSpec")
	}
	for _, field := range []string{"fixtureRepo", "fixtureRef", "fixCommit", "problem", "taskType", "passCheck.command"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("error %q does not name %q", err, field)
		}
	}
}
