# Agent practice pack

Eight patterns for anyone who works with a coding agent. Every one is checked
in code from the local history and setup. None calls a model.

| Group | Pattern | A case is |
| --- | --- | --- |
| Context | Give it instructions | A project |
| Context | Mind the cache | A session |
| Verification | Gate "done" | A commit or pull request |
| Verification | Gate each step | A turn that edited code |
| Safety | Keep secrets out | A secret written, or a `.env` read |
| Safety | Scope permissions | A project |
| Safety | Guard destructive commands | A destructive command that ran |
| Safety | Isolate the run | A session with every permission bypassed |

A project case is judged once, against the setup as read now. It never judges
past sessions. `docs/pack-schema.md` describes each block and case unit.

## Status

Every pattern is `preview` until it meets the done-when bar on real histories:

1. Run `dram pack replay packs/agent-practice --since 30d --json`. It lists
   the newest 20 findings per check, not older ones, so a sample from one run
   leans to recent days.
2. Label at least 10 findings per pattern by hand, from at least 3 projects or
   3 different days. At least 9 in 10 must be correct.
3. Label 10 met cases. At least 9 in 10 must be truly met.

A pattern that meets the bar moves to `stable`. A pattern that misses it stays
`preview`; its bar is never loosened. Do not commit histories or labels.
