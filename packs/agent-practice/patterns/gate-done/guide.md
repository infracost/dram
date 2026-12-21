# Guide: Gate "done"

1. Ask which commands prove a change works in this project.
2. Show a pre-commit hook, or a PreToolUse hook on Bash, that runs them
   before a commit. Do not install it.
3. They add it, or they do not.

## Limits

- A case is a `git commit` or `gh pr create` that ran. A commit a hook or a
  rule refused is not a case.
- A test or lint command that passed within the 10 turns before it, in the
  same session, makes the case met. One that failed does not. A test ahead
  of the commit in the same command line counts when `&&` joins them, with
  no `;` or `|` between. A command run by hand in another terminal is not
  seen.
- The test commands are a fixed list of common tools. A project that tests
  through a script with another name reads as a miss.
- A Stop hook does not count: it runs when the turn ends, after the commit
  has gone out.
- The hook mechanism looks for a PreToolUse hook on Bash whose command names
  test, lint, pre-commit or verify. Whether the hook blocks a commit on
  failure is not checked.
- The pre-commit mechanism looks for one of the listed tools in
  `.pre-commit-config.yaml`. It covers every agent, but whether the hook is
  installed in `.git/hooks` is not checked. Husky and lefthook are not read.
