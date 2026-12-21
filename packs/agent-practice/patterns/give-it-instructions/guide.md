# Guide: Give it instructions

Run this on the person's real project. Never write the file for them unasked.

1. Ask which commands they run to build, test and lint this project.
2. Show them a draft instructions file of 20 to 60 lines with those commands.
3. They add it, or they do not.

## Limits

- A case is a project, not a session. It is judged once, against the setup as
  read when the run ran. Adding a file today makes the project met; it does
  not change what earlier sessions had.
- The check reads `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`,
  `.claude/CLAUDE.md` and `.github/copilot-instructions.md` in the project,
  and `CLAUDE.md` or `AGENTS.md` in the account's config directory. It does
  not judge what the file says.
- A session in a directory that is not a project, such as the home
  directory, is not a case.
