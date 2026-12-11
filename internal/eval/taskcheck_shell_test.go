package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExecTaskCheckShellKeepsLast40Lines(t *testing.T) {
	exit, out, err := execTaskCheckShell(t.TempDir(), "i=1; while [ $i -le 100 ]; do echo line$i; i=$((i+1)); done; echo oops >&2; exit 3")
	if err != nil || exit != 3 {
		t.Fatalf("exit=%d err=%v, want 3/nil", exit, err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != taskCheckTailLines {
		t.Fatalf("got %d lines, want %d", len(lines), taskCheckTailLines)
	}
	if lines[0] != "line62" || lines[len(lines)-1] != "oops" {
		t.Fatalf("tail = %q ... %q, want line62 ... oops (stdout and stderr merged)", lines[0], lines[len(lines)-1])
	}
}

func TestExecTaskCheckShellTimeoutKillsProcessGroup(t *testing.T) {
	old := taskCheckTimeout
	taskCheckTimeout = 300 * time.Millisecond
	t.Cleanup(func() { taskCheckTimeout = old })

	marker := filepath.Join(t.TempDir(), "grandchild-survived")
	// The grandchild would create the marker after 1.5s if it outlived the kill.
	cmd := fmt.Sprintf("echo started; (sleep 1.5; touch %s) & wait", marker)
	start := time.Now()
	_, out, err := execTaskCheckShell(t.TempDir(), cmd)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want a timeout error", err)
	}
	if !strings.Contains(out, "started") {
		t.Fatalf("output = %q, want the partial output", out)
	}
	if time.Since(start) > 1200*time.Millisecond {
		t.Fatalf("took %s, want the kill at ~300ms", time.Since(start))
	}
	time.Sleep(1700 * time.Millisecond)
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatalf("grandchild survived the timeout: process group was not killed")
	}
}
