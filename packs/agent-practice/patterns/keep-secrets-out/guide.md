# Guide: Keep secrets out

1. Show the person where a secret was written or a `.env` file was read.
   Never show the value.
2. Show the deny rules for `Read(./.env)` and `Read(./.env.*)`, and for
   shell reads such as `Bash(cat .env:*)`. Do not add them.
3. They add them, or they do not.

## Limits

- Collection redacts credentials before anything is read, so the check sees
  `[REDACTED]` where a secret was. It cannot tell a real secret from a line
  the redaction also marks, such as `token = config.token`: such a line
  counts as a secret written. This is the main risk to the bar.
- An edit that adds a secret is met when a later edit to the same file, in
  the same session, takes it out again.
- A `.env` read counts for the `Read` tool by path, and for `cat`, `less`,
  `more`, `head`, `tail`, `bat` and `grep` through the shell, with any flags,
  when `.env` is the last argument. So `grep .env .gitignore` and
  `git log --grep .env` do not count. Other shell reads, such as
  `source .env`, are not seen. A write to `.env` is not a read.
- `.env` counts with a chain of suffixes ending in a known one, such as
  `.env.prod.local`, `.env.ci` or `.env.secret`. `.env.example`,
  `.env.sample` and other template files do not count.
- A read that a deny rule refused is not a case.
- The mechanism looks for a `Read` deny rule whose argument names `.env`. A
  `Bash` deny rule does not hold for it. A `Read` rule alone leaves shell
  reads open, so the report and the next step name both.
