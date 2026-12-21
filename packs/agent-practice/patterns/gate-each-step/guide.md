# Guide: Gate each step

1. Ask which check is fast enough to run after every edit: a build, a type
   check or one package's tests.
2. Show a PostToolUse hook on `Edit|Write` that runs it. Do not install it.
3. They add it, or they do not.

## Limits

- A case is a turn, not an edit: the turn's last code edit that ran. Several
  edits followed by one test are one met case.
- Only edits to files with a code extension count. An edit to `README.md` or
  a config file is not a case.
- A test, build or lint command in the same turn or the next makes the case
  met, even if it failed: the check ran. A refused one does not count.
- Edits made by a shell command, such as `sed`, are not read.
- The mechanism looks for a PostToolUse hook that covers `Edit` or `Write`
  and whose command names a check. Whether it runs on every file is not
  checked.
