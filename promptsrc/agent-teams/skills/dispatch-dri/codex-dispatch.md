
## 3. Dispatch through Codex

Run exactly one creation call:

```bash
ateam dispatch --runtime codex --problem "<one-line problem statement>" --title "<short name>" \
  [--body-file <tmpfile>] [--repo <absolute-path>] \
  [--base-branch <branch>] [--standby]
```

`--title` is a short noun phrase: plain words in normal case, at most 40 characters, no ids (e.g. "PO agents: Dispatcher side"). It is the initiative title and the topic name; the full problem statement stays in the description. Always pass it.

Omit `--body-file` only when no additional human context exists. Never use `--no-launch`. `ateam dispatch` handles slug creation, worktree creation, initiative registration, and submission of the Codex-native DRI skill through the managed app-server. Work beads remain the DRI's responsibility.
