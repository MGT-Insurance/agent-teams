# Reference report: telegram replies dropped for a reopened initiative

## Cause

`claimsInitiativeLocally` in `internal/verbs/routing_ownership.go` decides
whether this machine owns an initiative. It returns false when
`gitCurrentBranch(wt) != branch`, that is, when the initiative's worktree has
any branch checked out other than the `branch:` field in the initiative bead.

The relay gates a reply that is tied to an open initiative on that predicate.
When the predicate returns false, the relay logs "not claimed locally"
(`internal/verbs/relay.go`) and drops the reply, so the human's messages never
arrive.

## Not the close and reopen

The close and reopen is not the cause. A reopened initiative is open again and
passes the open check. The ownership predicate is what refuses it.

## Fix

Stop treating a checked-out branch other than `branch:` as a reason to refuse
the claim. The worktree path, the git checkout, and the repo match decide
ownership.
