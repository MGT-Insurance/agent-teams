#!/usr/bin/env bash
# Offline test for scripts/check-cli-bump.sh using a throwaway git repo.
set -u
SCRIPT="$(cd "$(dirname "$0")/.." && pwd)/scripts/check-cli-bump.sh"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
cd "$T" && git init -q -b main . && git config user.email t@t && git config user.name t
mkdir -p internal plugins/agent-teams/templates plugins/agent-teams/bin docs
echo 1.0.0 > plugins/agent-teams/bin/ateam.version
echo a > internal/a.go; echo a > plugins/agent-teams/templates/global-prime.md; echo a > internal/a_test.go; echo a > docs/a.md
git add -A && git commit -qm base

pass=0; failn=0
expect() { # name want_rc
  sh "$SCRIPT" main >/dev/null 2>"$T/err"; rc=$?
  if { [ "$2" = 0 ] && [ $rc = 0 ]; } || { [ "$2" = 1 ] && [ $rc != 0 ] && grep -q "CLI changed: bump the version per docs/plugin-versioning.md" "$T/err"; }; then
    pass=$((pass+1)); echo "ok   $1"
  else failn=$((failn+1)); echo "FAIL $1 (rc=$rc)"; cat "$T/err"; fi
}

git checkout -qb docs; echo b > docs/a.md; git commit -qam docs
expect docs-only-passes 0

git checkout -qb cli main; echo b > internal/a.go; git commit -qam cli
expect cli-without-bump-fails 1

echo 1.1.0 > plugins/agent-teams/bin/ateam.version; git commit -qam bump
expect cli-with-bump-passes 0

git checkout -qb gomod main; echo "module x" > go.mod; git add go.mod; git commit -qm gomod
expect gomod-without-bump-fails 1

git checkout -qb tmpl main; echo b > plugins/agent-teams/templates/global-prime.md; git commit -qam tmpl
expect template-without-bump-fails 1

git checkout -qb testonly main; echo b > internal/a_test.go; git commit -qam testonly
expect test-only-passes 0

git checkout -qb down main; echo b > internal/a.go; echo 0.9.0 > plugins/agent-teams/bin/ateam.version; git commit -qam down
expect downgrade-fails 1

echo "$pass passed, $failn failed"; [ $failn = 0 ]
