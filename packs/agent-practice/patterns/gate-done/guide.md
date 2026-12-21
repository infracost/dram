# Guide: Gate "done"

1. Ask which commands prove a change works in this project.
2. Show a Stop hook that runs them. Do not install it.
3. They add it, or they do not.

## Limits

- A case is a `git commit` or `gh pr create` that ran. A commit a hook or a
  rule refused is not a case.
- A test or lint command that passed within the 10 turns before it, in the
  same session, makes the case met. One that failed does not. A command run
  by hand in another terminal is not seen.
- The test commands are a fixed list of common tools. A project that tests
  through a script with another name reads as a miss.
- The mechanism looks for a Stop hook whose command names test, lint, check
  or verify. Whether the hook blocks on failure is not checked.
