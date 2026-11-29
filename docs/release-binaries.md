# Release binaries (frozen contract)

Canonical copy of the release-binary contract. Other docs point here.

Why: committing four ~14 MB `ateam` binaries into both plugin trees on every
release bloats the repo. Binaries move to GitHub Releases built by CI. The
wrapper fetches the release matching the plugin's version; a plugin update
ships a new version file and the wrapper refetches on mismatch, so updating the
plugin still updates the binary.

## Rollout order (load-bearing)

1. PR-A (this contract, release workflow, wrapper fetch, join) merges while
   binaries are STILL committed, then `v<V>` is published.
2. PR-B (`MGT-Insurance/dispatcher`) merges and deploys.
3. Only then PR-C stops committing binaries (`plugins/*/bin/ateam-*` is
   gitignored; `bin/ateam` and `bin/ateam.version` stay tracked).

Never merge C before B is deployed: pre-B Dispatcher setup hard-requires the
committed linux-amd64 file.

## Frozen values

1. **Version file.** `plugins/agent-teams/bin/ateam.version` and
   `plugins/agent-teams-codex/bin/ateam.version`. The two are byte-identical.
   Each is exactly one line `<MAJOR>.<MINOR>.<PATCH>\n` with no `v` and no
   whitespace. Its value ALWAYS equals
   `plugins/agent-teams/.claude-plugin/plugin.json` `.version`, which equals
   `.claude-plugin/marketplace.json` `.metadata.version`. The Codex plugin.json
   version is NOT the key. A Codex-only patch bump leaves `ateam.version`
   unchanged, so Codex keeps resolving the existing release.
2. **Binary stamp.** `-X main.version=<ateam.version contents>`.
   `scripts/build-binaries.sh` reads `ateam.version` (no longer plugin.json).
   Build flags are unchanged: `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false`,
   `-ldflags "-buildid= -X main.version=$V"`.
3. **Release tag.** `v<V>` (e.g. `v0.143.0`), created at the main commit that
   first carried that `ateam.version`. Published releases are immutable: never
   re-upload or overwrite. The workflow creates the release as a DRAFT with all
   5 assets, verifies all 5 asset names, and only then publishes it, so a
   partial release is never visible. It skips only when a published release
   with all 5 assets exists; a leftover draft is deleted and recreated; a
   published release missing assets fails the job for a human. Manual
   dispatch publishes only from `main`.
4. **Assets (exact names).** `ateam-darwin-arm64`, `ateam-darwin-amd64`,
   `ateam-linux-amd64`, `ateam-linux-arm64`, `SHA256SUMS`. Raw executables, not
   archives.
5. **SHA256SUMS.** Plain `sha256sum` output. Each line is
   `<64 lowercase hex><two spaces><asset name>`. 4 lines sorted by asset name,
   covering only the 4 binaries.
6. **Download URL.**
   `${ATEAM_RELEASE_URL:-https://github.com/MGT-Insurance/agent-teams/releases/download}/v<V>/<asset>`.
   `ATEAM_RELEASE_URL` is a TEST SEAM ONLY. It accepts `file://` for tests and
   is not documented as a user feature (precedent: `AGENT_TEAMS_ATEAM_LINK`).
   The repo is public, so downloads need no auth.
7. **Cache location.** The wrapper's OWN resolved bin dir (the existing
   symlink-resolution loop). The fetched binary lands at
   `<bindir>/ateam-<os>-<arch>`, the same path as today. In a plugin install
   that dir is per-version, so an update naturally refetches. There is NO
   user-cache fallback. An unwritable bin dir fails loudly (see 8e). Keeping the
   binary in `bin/` keeps `internal/verbs/cloud_boot.go` (root = Dir(Dir(exe)))
   and `scripts/sandbox/pack-plugin.sh` working.
8. **Wrapper behavior** (`plugins/*/bin/ateam`, POSIX sh, identical in both
   plugins):
   - a. Resolve dir, OS, and ARCH exactly as today.
     `target=$dir/ateam-$OS-$ARCH`.
   - b. No `$dir/ateam.version`: legacy/test mode. Keep today's behavior
     exactly: exec target if `-x`, else today's "unsupported platform" message
     plus the listing, exit 1. `tests/*.test.sh` copy only the wrapper plus a
     go-built binary, so they stay offline.
   - c. `V` := `ateam.version`. If target is `-x` AND `"$target" --version`
     prints exactly `V`, exec it. Measured cost is about 6 ms per call.
   - d. Otherwise fetch into a `mktemp` file INSIDE `$dir` (same filesystem, so
     `mv` is atomic). Get `SHA256SUMS` and the asset with `curl` (connect
     timeout 5s, max 120s); failures are classified by HTTP status, not curl's
     exit code. Check
     the asset's line in `SHA256SUMS` against `sha256sum` (fallback
     `shasum -a 256`), then `chmod 755`. Re-check that `--version == V`,
     `mv -f` onto target, then exec. Concurrent fetchers are safe: each uses its
     own tmp, and last-rename-wins with identical bytes. If `SHA256SUMS` parses
     but has no line for `ateam-$OS-$ARCH`, give the unsupported-platform
     message. If it has no valid `<64 hex>  <name>` line, that is a fetch
     failure (reason "SHA256SUMS malformed"), eligible for the (e) fallback.
   - e. If the fetch fails for ANY reason and this is a source checkout
     (`$dir/../../../cmd/ateam/main.go` exists) AND `go` is on PATH, run
     `sh <repo>/scripts/build-binaries.sh $OS/$ARCH`, re-check (c), and exec.
     Otherwise exit non-zero. The stderr message names `V`, the URL tried, the
     reason (HTTP status, network, malformed SHA256SUMS, checksum, or write),
     and the remedy. NEVER exec a binary whose `--version != V`. The
     source-build fallback writes only gitignored `bin/ateam-<os>-<arch>` files.
   - f. STDOUT discipline: the wrapper writes NOTHING to stdout except what the
     exec'd binary writes. Hooks parse ateam stdout (e.g. hook-scan). All fetch
     and build progress goes to stderr.
   - g. `curl` is required for fetching. If it is missing, take the fail-loud
     path in (e).
9. **build-binaries.sh CLI.** With no args it builds all 4 into both bin trees
   and `cmp`s the trees, as today. With one or more `<os>/<arch>` args it builds
   only those, into both trees. It then `cmp`s the wrapper, `ateam.version`,
   and the built names.
10. **Lockstep check.** `scripts/check-release-version.sh` exits non-zero
    unless all of these hold: both `ateam.version` files are identical, they
    equal the Claude plugin.json version and the marketplace
    `metadata.version`, and both wrappers are identical. It runs in CI on every
    PR.
11. **Wrapper stderr markers (interface to Dispatcher).** The wrapper's stderr
    contains the literal substring `ateam: fetching ` when it downloads a
    release binary, and `building from source` when it falls back to a source
    build. `MGT-Insurance/dispatcher`'s setup step greps stderr for these to
    label where its `ateam` came from (release, built, or already on disk).
    They are a frozen interface: changing either string requires a matching
    Dispatcher change.
