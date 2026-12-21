# Guide: Isolate the run

1. Show the person the sessions that bypassed permissions outside a worktree.
2. Show how to start the same kind of session in a new worktree.
3. They change how they start it, or they do not.

## Limits

- A case is a session whose history recorded the `bypassPermissions` mode
  and whether its directory was a git worktree. Claude Code records both.
- A session with no worktree record is unknown and is not counted. Older
  Claude Code versions did not record it.
- The worktree state comes from the history only, never from the disk, so a
  worktree removed since still counts as one.
- Codex records `approval_policy`, not a permission mode, so Codex sessions
  are not counted. Copilot sessions count only if they record
  `bypassPermissions`.
- Only Isolate the run reads `bypassPermissions`. Scope permissions reads
  allow rules, so one setting does not count twice.
- A sandbox is not seen. Nothing in the history records one.
