package verbs

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// cloudExtraPluginsEnv lists extra plugin folders (':'-separated absolute
// paths, like PATH) the Dispatcher job has made available. cloud-boot fetches
// nothing; it only passes folders that already hold a plugin manifest.
const cloudExtraPluginsEnv = "ATEAM_CLOUD_PLUGIN_DIRS"

// extraCloudPluginDirs returns the folders to pass as additional --plugin-dir
// flags, in list order. Empty entries, repeats and the primary plugin dir are
// dropped; an entry without .claude-plugin/plugin.json prints a WARNING to
// stderr and is skipped. Unset or empty yields nil.
func extraCloudPluginDirs(raw, primary string, stderr io.Writer) []string {
	if raw == "" {
		return nil
	}
	seen := map[string]bool{filepath.Clean(primary): true}
	var dirs []string
	for _, entry := range strings.Split(raw, ":") {
		if entry == "" {
			continue
		}
		key := filepath.Clean(entry)
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, err := os.Stat(filepath.Join(entry, ".claude-plugin", "plugin.json")); err != nil {
			fmt.Fprintf(stderr, "cloud-boot: WARNING: %s entry %s: no .claude-plugin/plugin.json (skipping)\n", cloudExtraPluginsEnv, entry)
			continue
		}
		dirs = append(dirs, entry)
	}
	return dirs
}
