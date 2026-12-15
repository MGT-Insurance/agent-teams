package verbs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func makeExtraPlugin(t *testing.T, name string) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(d, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, ".claude-plugin", "plugin.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

// pluginDirFlags returns the values following each --plugin-dir in argv.
func pluginDirFlags(argv []string) []string {
	var out []string
	for i, a := range argv {
		if a == "--plugin-dir" && i+1 < len(argv) {
			out = append(out, argv[i+1])
		}
	}
	return out
}

func TestCloudBootExtraPluginsUnsetIsUnchanged(t *testing.T) {
	t.Setenv(cloudExtraPluginsEnv, "")
	e := newCBEnv(t)
	e.leadSeq("sid-1", "idle")
	e.common.IdlePolls = 1
	wantExit(t, e.start(), cloudBootParkExit)
	if got := pluginDirFlags(e.tmux[0]); !slices.Equal(got, []string{e.pluginDr}) {
		t.Errorf("plugin dirs = %q, want only %q", got, e.pluginDr)
	}
}

func TestCloudBootExtraPluginsOrderAndSkips(t *testing.T) {
	a := makeExtraPlugin(t, "extra-plugin")
	b := makeExtraPlugin(t, "second-plugin")
	bad := filepath.Join(t.TempDir(), "no-manifest")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	e := newCBEnv(t)
	t.Setenv(cloudExtraPluginsEnv, strings.Join([]string{"", a, bad, a, e.pluginDr, "", b}, ":"))
	e.leadSeq("sid-1", "idle")
	e.common.IdlePolls = 1
	wantExit(t, e.start(), cloudBootParkExit)
	want := []string{e.pluginDr, a, b}
	if got := pluginDirFlags(e.tmux[0]); !slices.Equal(got, want) {
		t.Errorf("plugin dirs = %q, want %q", got, want)
	}
	warn := "cloud-boot: WARNING: ATEAM_CLOUD_PLUGIN_DIRS entry " + bad + ": no .claude-plugin/plugin.json (skipping)"
	if n := strings.Count(e.stderr(), warn); n != 1 {
		t.Errorf("want one warning %q, got %d in:\n%s", warn, n, e.stderr())
	}
	if strings.Count(e.stderr(), "WARNING: ATEAM_CLOUD_PLUGIN_DIRS") != 1 {
		t.Errorf("unexpected extra warnings:\n%s", e.stderr())
	}
}

func TestCloudBootExtraPluginsOnResume(t *testing.T) {
	a := makeExtraPlugin(t, "extra-plugin")
	e := newCBEnv(t)
	t.Setenv(cloudExtraPluginsEnv, a)
	e.desc = "repo: x\nwhere: laptop\n"
	state := `{"initiative":"at-ab12","session":"sid-9","bead":"dsp-run1"}`
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ateam-cloud-boot.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	e.common.IdlePolls = 1
	e.leadSeq("sid-9", "idle")
	wantExit(t, e.resume(), cloudBootParkExit)
	if got := pluginDirFlags(e.tmux[0]); !slices.Equal(got, []string{e.pluginDr, a}) {
		t.Errorf("plugin dirs = %q", got)
	}
	if !slices.Contains(e.tmux[0], "--resume") {
		t.Errorf("not a resume argv: %q", e.tmux[0])
	}
}
