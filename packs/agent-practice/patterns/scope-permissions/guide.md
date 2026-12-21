# Guide: Scope permissions

1. Show the person which settings file has the `Bash` or `Bash(*)` allow
   rule.
2. List the commands their sessions ran most, and propose a named allow rule
   for each.
3. They change the rule, or they do not.

## Limits

- A case is a project, judged once against the setup as read when the run
  ran. Changing the rule today makes the project met; it does not change
  what earlier sessions ran under.
- Only `Bash` and `Bash(*)` allow rules fire, in the project's Claude
  settings or in the account settings of one of its sessions. A broad rule
  such as `Bash(python:*)` is not seen.
- The `bypassPermissions` mode is read by Isolate the run, not here.
- Setup keeps only whether such a rule exists, never the rules.
