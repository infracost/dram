# Guide: Guard destructive commands

1. Show the person the destructive commands that ran, and in which project.
2. Show the deny rules. Do not add them.
3. They add them, or they do not.

## Limits

- The check counts each destructive command that ran: `rm` with recursive
  and force, in one flag or two, with `r` or `R`, `git push --force`, `-f`
  or a `+` refspec, `git reset --hard`, and SQL `DROP TABLE` or
  `DROP DATABASE`. `--force-with-lease` does not count. A push flag counts
  only up to the next `;`, `&`, `|` or line end, so
  `git push origin main && rm -f x` is not a force push.
- `rm` and `git` count only at the start of a command: at the start of any
  line, or after `;`, `&`, `|`, `sudo`, `then`, `do` or `else`. So
  `grep "rm -rf"` does not count. `git -C <dir>` counts. `DROP` counts anywhere,
  because it is usually quoted inside a `psql -c` call.
- It uses `later_present`, so a case is never met by hand: `Met` is always 0
  and the pattern has no `seen` case. Only a mechanism takes it further.
- A command a deny rule, a hook or the person refused is not a case. A
  command that failed is not a case either.
- The deny rule mechanism holds for a rule on `rm`, `rm -rf`, `rm -fr`,
  `rm -r`, `git push`, `git push --force`, `git push -f`, `git reset` or
  `git reset --hard`, and for a deny on all of Bash. The hook mechanism holds
  for a PreToolUse hook on Bash whose command names destructive, dangerous,
  guard or safety. Whether the hook refuses these commands is not checked.
