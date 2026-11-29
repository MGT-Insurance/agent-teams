# cmd/ateam — source of the `ateam` binary

This package (plus `internal/`) is the SOURCE of the `ateam` CLI. The binary that
actually runs when the plugin is installed is the per-platform **release binary**
that CI publishes (`v<ateam.version>`) and the `plugins/agent-teams/bin/ateam`
wrapper fetches — your local `go build` and source edits here have **zero effect
on installed sessions** until a version bump merges and its release is published.

## 🚨 After ANY change that affects CLI behavior, you MUST ship it

A change "affects CLI behavior" if it adds/renames/removes a verb or flag, or
changes output that callers parse. When it does, before the change is done:

1. **Do not commit binaries** (`plugins/*/bin/ateam-*` is gitignored). To verify
   locally, `sh scripts/build-binaries.sh` builds all 4 platforms into
   `plugins/agent-teams/bin/` uncommitted.
2. **Bump both plugin versions** under the coordinated contract in
   `docs/plugin-versioning.md`. A shared CLI change advances the common minor
   and resets both patches to zero. Keep `.claude-plugin/marketplace.json` and
   `plugins/agent-teams/.claude-plugin/plugin.json` identical, and keep both
   `bin/ateam.version` files equal to that version (`scripts/check-release-version.sh`
   enforces it). CI publishes `v<V>` on merge.

**No version bump = no release is published and the deployed `ateam` silently lacks
your change.** A PR that edits this package but leaves the version untouched is
INCOMPLETE — verify a locally built binary carries your change
(`plugins/agent-teams/bin/ateam-<os>-<arch> <verb>`) before delivering.

## Adding a verb (mechanics)

Implement in `internal/verbs/<verb>.go` as a kong struct with a `Run(*cli.Context) error`
method and struct tags for flags/args/help. Wire it in `RegisterAllKong` (see
`internal/verbs/kong_converted.go`). kong generates help from struct tags — no
separate UsageText entry is required.
