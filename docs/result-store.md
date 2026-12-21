# Result store

What a run found, as written to disk and emitted by `run --json` and
`report --json`. It is the contract every renderer reads: the terminal
renderer, the Claude Code plugin, and anything added later.

A saved run is self-contained. The pack's prose is resolved into it at run
time, so a run renders with the pack uninstalled, downgraded or deleted.

## File layout

Under the state directory (`infracost/dram` inside the OS config directory by
default, or `--state-dir`):

```
runs/
  20261124T104233Z-9f3c21ab.json   one run, never rewritten
  20261124T121500Z-0b77de41.json
  latest.json                      {"schema_version":2,"run":"<id>"}
setup-history.json                 the setup each saved run observed, 30 days
```

Runs are append-only. A new run is written under a fresh id and `latest.json`
is repointed; an earlier run is never edited. Both writes are atomic. The
newest 30 runs are kept and older files are removed after a save.

A run id is `<UTC timestamp>-<8 hex>`: `20060102T150405Z` and four random
bytes, so ids sort by time and two runs in the same second cannot collide.

## Schema version

Every saved run carries `schema_version`, currently `2`. Reading a run written
under a different version is refused rather than guessed at: a newer version
asks the reader to update the CLI, an older one asks for the run to be made
again. Raise the version when a saved run can no longer be read as the current
shape; adding an optional field does not need a raise.

## Run

| Field | What it is |
| --- | --- |
| `schema_version` | The shape of this file. |
| `id` | The run id, which is also its file name. |
| `started_at`, `finished_at` | UTC timestamps. |
| `window.start`, `window.end` | The history the run read. |
| `sessions` | How many sessions were read. |
| `session_facts` | Where each session started and which instruction files it used, by session id. See [Session facts](#session-facts). Absent on a run saved before it was recorded. |
| `setup_read_at` | When this run read the current setup. `held_by` comes from the setup history, not from this read. Absent when no loaded pattern names a mechanism. |
| `packs` | The packs that produced the run, each stamped with its version. |
| `findings` | One entry per pattern that was counted against something. |
| `usage` | What the run's model calls used. Absent on a run saved before it was recorded. |

`usage` sums every model call made under the run id, including the calls
of a refresh that failed after them. A run that made no call carries zeros.

`dram run` and the scheduled run refresh the run they have just saved. A
`recommendations refresh` on its own amends the newest saved run, which can
be days old, and adds its calls to it. So `usage` is dated by the run, not
by the call. To count spend by the day it happened, read the calls' `at` in
`usage.json`.

| Field | What it is |
| --- | --- |
| `calls` | How many model calls the run made. A call that the agent refused for a limit is not counted, as the ledger removes it. |
| `estimated_calls` | Calls whose agent reported no token counts. Each adds its estimate to `charged_usd` and no tokens. |
| `input`, `cached_input`, `cache_write`, `output` | Token sums over the calls with known counts. `input` includes cache reads and writes. |
| `charged_usd` | The calls priced at catalog API rates: the same figure the usage ledger and the 30-day budget count. It is not a bill; an agent on a plan is billed by its plan. |

`packs[]` carries `id`, `version` and the pack's display fields (`name`,
`section`, `accent`) so a renderer can group findings without the pack. It
also says where each pack came from:

| Field | What it is |
| --- | --- |
| `kind` | How the files reached this machine: `builtin`, `installed`, `pinned` or `local`, as in [pack-schema.md](pack-schema.md). |
| `trust` | `builtin`, `allowed` or `unverified`. |
| `repo` | Where the files came from: a repository, or, for a pack from a registry added as a path, that registry's absolute path. Empty for a built-in pack and for a directory named on the command line. |
| `source` | For a `local` pack only: the directory it was read from, so the card can name the working copy. |

All three are optional. A run saved before they were recorded has none, and a
renderer shows the pack's id and version without a guess.

The terminal report and `doctor`'s "Last report" line name the packs that
produced a finding, each as its id, version, kind and, where its text came
from a source that is neither built in nor allowed, that marker too. The
report counts them as "N of M packs matched", so a pack that ran and said
nothing is still visible. A record whose pack is no longer loaded is counted
apart from the rest, on both surfaces, because nothing draws under it. `doctor` names the first two and counts the rest as
"and N more", because its line does not wrap. When no pack produced a
finding, both say "N packs ran, none matched"; the report lists those packs
under it, and `doctor` keeps to the count.

A pattern that matched nothing applicable produces no finding, so an empty
`findings` list is a normal result, not a failure. A renderer says so rather
than drawing nothing, since a blank screen reads as a run that broke. The same
holds when every finding comes from a pack that is no longer loaded: nothing
under it draws. The report then says the findings came from packs that did
not load this run, rather than that nothing matched, and `doctor` says the
same: "N recommendations from packs that did not load, M packs ran".

## Session facts

`session_facts` maps a session id to what its transcripts recorded about the
session's setup. A run keeps it whether or not any finding names the
session, so a later check has the evidence. Files of one resumed session
share one entry, so the map can have fewer keys than `sessions`.

```json
"session_facts": {
  "claude:3f1c…": {
    "worktree": "yes",
    "instruction_files": [
      {"path": "CLAUDE.md", "load": true},
      {"path": "~/.claude/CLAUDE.md", "load": true},
      {"path": "pkg/AGENTS.md", "read": true}
    ]
  },
  "codex:019a…": {"worktree": "unknown"}
}
```

| Field | What it is |
| --- | --- |
| `worktree` | `yes` when the session started in a linked Git worktree, `no` in a main checkout, `unknown` when no startup record says, or two say different things. Only Claude Code records it. |
| `instruction_files` | Every distinct instruction file the session loaded or read. Absent when none was observed, which means unknown, not none. Two files outside the working directory and home both show as their base name, so a path can appear twice: each entry is still one file. |
| `instruction_files[].load` | The harness loaded the file: a Claude Code `instructions` or `nested_memory` record, or a Codex `AGENTS.md` injection. Any file name counts. |
| `instruction_files[].read` | The agent read `CLAUDE.md`, `CLAUDE.local.md` or `AGENTS.md` and the result says it succeeded: a read or view tool, or `cat` with one literal absolute path and nothing else. A relative path is not counted, because an earlier `cd` in the agent's shell is not recorded. |

[host-capabilities.md](host-capabilities.md#worktree-and-instruction-files-what-each-transcript-records)
lists the record behind each field per agent. No transcript records a
container or what launched a session, so the run has neither.

Coverage limits:

- Collection reads the files it already loads, from before the window up to
  its end. A file the run skipped as older than the window adds nothing, and
  cannot show that nothing loaded.
- A record found in the files of more than one session goes to the session
  that the others name as their fork parent. Without that link it is left
  out of every session, because file order and timestamps cannot say which
  session wrote it. A resumed Claude Code session copies records under a new
  session id, so loads it copies are left out.
- A Codex fork whose parent file was not loaded keeps none of its records,
  its own included, since any of them can be a copy. Codex subagents are
  forks, so a subagent whose parent is older than the loaded files often
  has no `instruction_files`.
- A read whose result came after the window ends does not count.

Paths are shortened when the run is built: relative to the session's
working directory, else under `~/`, else the base name. Each is then
redacted as text sent to a model is. The run keeps no file contents and no
command text.

## Finding

| Field | What it is |
| --- | --- |
| `pack_id`, `pack_version` | Which pack said this, at which version. |
| `pack_trust`, `pack_repo`, `pack_kind` | That pack's `trust`, `repo` and `kind` when this finding was made, so `recs` can name an unverified or local pack without loading it. |
| `pattern_id`, `pattern_version` | Which pattern, at which version. |
| `name` | The pattern as shown. |
| `number` | How the report and `dram recs show` name a recommendation, from 1 within the run. Absent on met records and on runs saved before numbers were kept. |
| `preview`, `preview_note` | A pattern whose results stay on this machine. |
| `status` | `met` or `opportunity`. |
| `checks` | The `detection.code` entries that ran, in the pattern's order. |
| `held_by` | The ids of the `continuous.mechanisms` that passed in the setup observed before each session the pattern was counted against. Absent when none did. |
| `figures` | The counts the text was filled from. |
| `text` | The resolved prose, by slot. |

`status` is `opportunity` when at least one check fired, `met` when the
pattern held everywhere it was counted.

`held_by` is independent of `status`. It says a mechanism was observed in
place before each counted session started; `status` says what the past calls
did. A mechanism added after a session started earns no credit for that
session. The configuration itself is never saved in a run, only the mechanism
ids. Two runs over the same history can differ in `held_by` when the setup
history changed in between. See [Setup history](#setup-history).

`figures` holds `applicable` (cases the pattern was counted against), `cases`
(where it held), `count` (where it did not), `sessions` (how many sessions
the cases where it did not hold came from) and `session` (when the newest
case happened). They are kept as strings alongside the filled text so a
renderer can show the same numbers its own way.

Saving a run sorts its findings into the order the report shows them, by
pack in run order and opportunities first, and numbers the opportunities
with no gaps. A finding from a pack the run did not load gets no number.
An amend renumbers, so a number printed before a refresh can move; `recs
show` prints the name first, so a moved number shows. Status commands take an
id, never a number, because a status change on the wrong item does not show.
Numbers are not stable across runs.

### Check

| Field | What it is |
| --- | --- |
| `id` | The entry's id in the pattern, when it has one. |
| `block` | The library block that ran, such as `tool_call_sequence`. |
| `applicable` | Cases the check was counted against. |
| `met` | Cases where the pattern held. |
| `occurrences` | Each case it fired on. |

Two checks in one pattern can count the same call, so a finding's `figures`
are the union of its checks, not the sum of them.

### Occurrence

`session_id`, `at`, `evidence_id`, `index` and `detail` — the command or tool
call that matched, shortened to one line. `evidence_id` cites the history
record the case came from, and `index` the call's place in its turn: one
record can hold several calls, so the record alone does not name a case.

A case that is not a call has a `unit`. A `session` case cites the session id
as `evidence_id`. A `project` case cites the project directory, from `~`, as
`evidence_id`, and its first session as `session_id`. Both have `index` 0.
A call case has no `unit`.

`detail` is the person's own command line, or for a `repo_file_matches` case
the edited file's path and the check's `capture`. The path is relative to the
project, or starts at `~` when the file is outside it. A call with no command
line, such as a `Read`, shows its tool and the file it names, from `~`. A
session or project case shows what was found there, and `recs show` labels
it **Found**, not **Ran**. `detail` is redacted
and clipped to 200 runes before it is saved, the same treatment the history digest gives text
it sends to a model. A check keeps its 20 newest cases; `applicable`, `cases`,
`count` and `sessions` still count every one of them.

Two optional fields say what happened around the call:

| Field | What it is |
| --- | --- |
| `asked` | The person's prompt that opened the call's turn, on one line, redacted and clipped to 200 runes. |
| `ended` | How the call's result ended: `ran`, `failed`, `refused` (the person declined it) or `no_result`. |

`asked` is empty when no prompt came before the call in its turn, or when the
quote failed its check: the record it cites must be a prompt the person sent,
inside the run's window, and the quote must equal that record put through
the same one-line, redact and clip step. A failed quote is cleared and the
case is kept, so the figures and the cited cases always agree.

A model item has no `detection.code` checks. It files the cases it cites
under one check whose `block` is `propose`: a cited prompt as a case with
`asked` only, a job run or command session as a case whose `detail` names
what ran.

### What leaves the machine

The full `report --json` and every saved run now hold the person's prompt
text in `asked`, redacted and clipped: up to 20 prompts per check across the
30 runs kept. `recommendations --json --summary` and `recommendations --json` leave
`occurrences` out, so no `asked` text goes to the plugin, and a saved
status keeps an item's counts without its cases. The `dram-evidence-viewed` event carries no
text, only whether the reference resolved.

The full `report --json`, `run --json` and every saved run also hold
`session_facts`: shortened, redacted paths of instruction files, and the
worktree answer. The parse cache keeps the full paths. Neither the plugin
summary nor any model input carries `session_facts`.

## Setup history

`setup-history.json` records the setup each eligible run observed, so
`held_by` can use the setup in place when each session ran. It is apart from
the runs and is not part of a report.

- Only a saved `dram run`, or the scheduled run, with installed packs writes
  it. `run --local-pack` (saved or not), `run --no-save` and `pack replay`
  read it and write nothing.
- After the run is saved, the run reads every enabled `permission_rule`,
  `hook_configured`, `ci_runs` and `repo_file_matches` mechanism in each
  collected agent, account and project scope. It records a pass or a failure
  for each, with the time the setup was read, also when no case matched.
- An observation holds a hash of the scope and a fingerprint of each
  mechanism: a hash of its exact definition and its block's check logic
  version. It holds no path, command, rule or file contents. A hash of a
  known path or rule can still be guessed.
- Observations older than 30 days are not read, and the next write removes
  them. The write is atomic and happens under the run lock.
- A run does not add an observation that repeats its scope's latest one from
  the same UTC day, so the file grows with days, scopes and changes, not with
  runs. Each saved run reads and rewrites the whole file.
  A run with no mechanism to record does not create the file.

For each counted session, a run uses the latest observation of the session's
scope at or before the session's `started` time. `started` is the earliest
timestamp in the whole transcript, before the window clips it, copied records
of a resumed session included. Times compare in UTC, and the transcript and
local clocks are assumed to agree. A mechanism is in `held_by` only if it
passed for every counted session. A session earns no credit when:

- it has no start time,
- no observation of its scope is at or before its start,
- the observation before its start expired, even when the session is inside
  the 30 days,
- the observation does not hold the mechanism's current fingerprint, because
  the definition or the check logic changed, or
- the observation recorded a failure. An older pass never stands in, and
  neither does the setup read today.

A run that did not collect a scope leaves that scope's observations as they
are. A history that cannot be read gives a warning and an empty history; the
run keeps its findings.

The first run after an upgrade records a baseline only. Sessions that started
before it earn no credit. A mechanism must pass for every counted session,
so `held_by` stays empty until every session a pattern is counted against
started after an observation. One older or resumed session in the window
keeps it empty. With a `days` window longer than 30, a pattern counted
against a session that started more than 30 days ago has an empty `held_by`.

## Slots

`text` is keyed by slot. A slot is a purpose, never a host surface.

| Slot | What it is for |
| --- | --- |
| `summary` | One line under the pattern name. |
| `report` | What the run found, in a report. |
| `next_step` | The one thing to do next. |
| `advice` | Why it matters. |
| `interrupt` | One line, at the moment the behavior happens. |
| `fix_prompt` | A prompt that fixes it, already wrapped. |

`fix_prompt` is wrapped where it is made, in detection for a code finding and
in `propose` for a model item. The wrapper asks the agent to read the file
first (the one named in `existing`, or any file it changes), keep everything
else the file says, and show the change before saving. Saving, amending and
carrying a run forward never wrap again. Fix prompts already copied into a
recommendation's status keep the text the person acted on.

The vocabulary is closed: a pack cannot add a slot. A renderer declares the
slots it draws, draws those, and drops the rest. It never degrades one slot
into another — without that rule the host with the worst rendering gets the
most noise. The terminal renderer drops `interrupt`, which only a host that
can interject has a surface for.

A slot the pack left empty is absent from `text`, so absence means "the pack
wrote nothing", not "the renderer should guess".

The runner fills `report` from the pattern's `report.seen` when the status is
`met` and `report.not_seen` when it is `opportunity`. `text.yaml`'s other
report variants are declared in `docs/pack-schema.md` and are not resolved
yet.

## The plugin summary

`recommendations --json --summary` emits the subset the Claude Code plugin
reads (the hidden `report --json --summary` prints the same until `report` goes):
`schema_version`, `finished_at`, `window`, `sessions`, `packs`, and `findings`,
which is always an empty array. The plugin lists recommendations from
`recs --json`, and it saves the summary to disk, so the summary carries no
pack text such as a fix prompt. The key stays because the plugin reads a
summary without it as unreadable. Everything in it is a field of the run above.
`packs[]` goes out with only `id`, `version`, `trust`, `repo` and `kind`. The
plugin hands what it reads to a model, so a pack's free text (`name`,
`section`) and a local pack's directory stay out, even for a pack that found
nothing. A `repo` that is a path registry's directory on this machine is left
out of `packs[]` too.

## The plugin spend read

`stats --json --since T [--until T]` emits the month's spend that the plugin's
status line and budget band read. It reads the histories and saves no run.

| Field | Meaning |
| --- | --- |
| `window` | `start` and `end` of the period that was priced. |
| `sessions` | Sessions with usage in the window. |
| `low_usd`, `high_usd` | The spend at API price as a range. The plugin reads `high_usd`. |
| `unpriced_records` | Usage records with no published price. They are not in `low_usd` or `high_usd`. |
| `by_source` | The same figures for each agent. |
| `unreadable_files` | History files that could not be read. |
| `catalog_unavailable` | Set when no price catalog is cached or fetched. Then every record is unpriced, and the plugin shows the budget as not measured. |
| `catalog` | Absent when `catalog_unavailable` is set. `taken_at` is when the prices were fetched. `stale` is true when they are more than 3 days old. With `DRAM_CATALOG=off`, `stale` is always false, because no fetch can refresh them. |
| `unverified_packs` | Loaded packs whose prompt text comes from a source that is neither built in nor allowed. |

`stats` fetches prices so that the status line does not depend on a run:

- If the cached catalog is less than 24 hours old, `stats` does not fetch.
- Else it fetches from cost.dev: 1 request for the model list, then 1
  request for each model with tiered prices, 8 at a time. With a cached
  catalog, the fetch stops after 5 seconds. With none, it stops after 20
  seconds.
- If the fetch fails, or leaves tier prices unknown, `stats` writes
  `cost-dev-models.failed` in the state directory and does not fetch again for
  1 hour. `dram run` ignores this file and always tries.
- If the fetch leaves tier prices unknown and the cache has all of them,
  `stats` keeps the cache.
- A fetch with all tier prices known removes `cost-dev-models.failed`.

So `stats` writes `cost-dev-models.json` and `cost-dev-models.failed` in the
state directory, and it fetches from cost.dev once a day. A proxy policy must
allow `/v1/models` and `/v1/models/<id>`. Set `DRAM_CATALOG=off` to stop all
requests.
