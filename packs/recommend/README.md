# Recommend pack

Pack zero: `internal/recommend` written as a pack. It is the test case for the
format because it is the hardest one we have — it generates items, calls a
model and works out savings, and a code-checked pattern needs a subset of that.

This pack is built into the binary by `packs/embed.go` and runs through the
generic `propose` block. `dram pack show` prints what loading produced.

`patterns/recommend/judge.md` holds what the pack decides: the goal, the
quality rules and the kinds. It is one section of a call every built-in model
pattern shares: the CLI writes the role line and what each input holds once
for all of them. How each effect is counted comes from the CLI through
`{{effects}}`, and the agent settings are in `agents.md` behind `{{agents}}`.

The CLI reads `effort`, `input`, the `may_cite` parameters and the
`writes.yaml` lengths from this pack. `docs/pack-schema.md` lists what each
key does.

Invented for the draft and schemed as they stand, with nothing behind them yet:

- the savings block names in `effects.yaml`
- the `verify` and `confirm` field names in `pattern.yaml`
- the `writes.yaml` constraint vocabulary (`one_of`, `with`, `list`)
- the `expect` shape in `eval/cases.jsonl`, and its fixtures

Stays in Go, as blocks the pack names: digest sampling, the 18 signal checks,
savings arithmetic, verification, rate confirmation, the CURRENT, SETUP and
HISTORY rendering, the budget, and parse-and-drop.
