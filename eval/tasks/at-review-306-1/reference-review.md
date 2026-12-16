# Reference review: PR 306

## Blocking

`plugins/agent-teams/cloud/instructions/dri.md` is 4315 bytes after this
change, 219 bytes over the 4096-byte cap. `TestCommittedCloudInstructions` in
`internal/verbs/cloud_boot_test.go` fails with "dri.md is 4315 bytes, cap is
4096".

Shorten the new line or trim other text in the file so it fits under the cap
before merging.
