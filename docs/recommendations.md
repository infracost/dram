# Recommendations

How `dram recommendations` finds, checks and figures changes to an
agent setup. The code is in `internal/blocks/propose` and
`internal/blocks/history`; the prompt and thresholds are in `packs/recommend`.

## One refresh

1. **Collect.** The last 14 days are read under the state directory's run
   lock, the same way a run reads them, but no report is saved. Personal
   sessions are left out. The report is indexed once for every account.
2. **Digest, per account.** An account is an agent's history directory, such
   as `~/.claude` or `~/.claude-work`. The digest starts with totals: spend by
   model, project, request size and skill, the costliest sessions and the
   cache rebuilds. Then counts of how sessions went: tools and shell
   commands, cd chains and inline scripts, failed and declined calls, short
   prompts, the longest sessions, compactions and /clear. Then each attended
   session turn by turn (`S3:p5`), each unattended job grouped by its opening
   request (`J2`), and each group of sessions that only ran one built-in
   command (`C1`). A turn is listed by its structure: its wait, spend, largest
   request, tools, commands and what happened in it. Text is redacted. Past
   600 kB the digest drops replies and shortens prompts, then leaves out the
   cheapest sessions.
3. **Setup.** What the account has set up: instruction files, skills,
   commands and subagents (with their model, effort and context front
   matter), plugins, MCP servers, hooks, permissions, model and compaction
   settings, for the account and each project it worked in.
4. **Propose.** One call per account, all accounts at once, on the account's
   own agent CLI at medium effort. Every built-in model pattern shares that
   call. Each added pack has calls of its own for its patterns, because its
   prompt text could otherwise steer what another pack's patterns propose.
   A call holds up to 8 of the pack's patterns that ask for the same
   `window_days` and `effort`, in pattern directory order, so that no
   pattern pays for another's wider window or higher effort. The budget
   funds a call whole or not at all, so a small `budget.added_percent` can
   fund none of a large pack's calls. Raise it to fund them. A pack with 42
   model patterns that all ask alike reads the history 6 times, not 42
   times. Claude
   uses `claude-opus-5-5` unless `agents.claude.recommend_model` is set;
   Codex uses its `recommend_model`, else the model its `config.toml` sets,
   else its review model. The CLI writes the prompt's frame once: the role,
   what each input holds, and that the data is data. Each pattern adds one
   section from its `judge.md`, in pack and pattern id order. The call reads
   the account's current list, each item tagged with its pattern, then the
   setup and the digest. It answers in a JSON schema with one list per
   pattern id, every list required. The call reads the widest window any
   pattern asks for, at the highest effort any pattern asks for. A pattern
   with a narrower window is told the date its window starts.
   Each proposal cites prompts, jobs or command groups, names a signal and
   an effect, and may estimate the share of the cited work it removes. A
   pattern's list replaces the account's items for that pattern, except
   those the person has acted on. A pattern whose list is missing or can't
   be read keeps its items, and its failure is recorded under the account's
   call. An answer no pattern can read is a failed call.
5. **Verify.** Each pattern is verified and confirmed over its own window,
   so a citation outside it is dropped. A proposal is kept only when its
   citations still name at
   least 3 prompts, job runs or command sessions across 2 sessions, and its
   signal (unless `none`) matches at least 3 times in the window, 3 of them
   cited. A skill
   change must name a skill that is set up. Nothing is judged from what
   anyone wrote.
6. **Confirm.** See [Statuses](#statuses).

A call is skipped, and nothing is charged, when its prompt (every pattern's
section, the setup and the full, unsampled history, but not the current list)
and model are the same as the last call that answered and every pattern's
list was read, however much budget is left. Editing any one pattern's
`judge.md` makes the next call. A call is also skipped for Copilot, which has
no prices yet; for an account that is paused or, for Codex, past its plan
headroom; for a model with no price; and when its allotment can't cover its
fixed cost and one session. A failed call, or one where a pattern's list
failed, waits a day before the same input is tried again. Calls are reserved
at their estimate on the same usage ledger as reviews, and settled at what
they cost. The shared call is one ledger row, with no pattern named, and its
answer is budgeted at one pattern's answer size for each pattern in it. The
shared call's record is keyed by the account in `dram recs --json` `calls`,
with each pattern's outcome under `patterns`. An added pack's call is keyed
by its pack, an empty field, the call's first pattern id and the account. It
names the pack in its ledger row, and the pattern too when the call has 1
pattern. A record from before an added pack's patterns shared a call, keyed
by the pack, the pattern and the account, goes once the pack's call has a
record. After a refresh in which every pack loaded, a record of a call that
no pack makes now goes: an uninstalled pack's, a disabled pattern's, or an
added pack's call after its patterns moved between calls. So its warning
line goes too. A call whose patterns moved still starts its sample from the
full read of a call that held one of them. If a pack did
not load, every record is kept, because that pack's calls are not known.

A call that a budget stopped has a `budget` field: `pace` (the 7-day share),
`total` (the 30-day budget), `added` (the share of packs that are not built
in) or `off` (`budget.usd_30d` is 0). `dram recs --json` also sends
`problems`, the warning lines, and `notes`, the muted lines. Each budget that
stopped calls in the latest refresh gives 1 line in `problems`, whatever the
number of calls and accounts. The line names the accounts, the `dram config
set` command that changes that budget, and `dram recommendations refresh`. If
`total` and `pace` both stopped calls, only the `total` line shows, with the
accounts of both. A budget skip from an earlier refresh gives no line. A
failed call keeps its own line, and an added pack's line names its call's
patterns.
A $0 budget gives 1 line in `notes`, not a warning. `dram
recommendations` and the plugin's Recommendations tab print these lines as
they are.

## Budget and sampling

Every call is planned before any is sent, so a refresh splits its money once.

- **What a refresh may spend.** A refresh a run starts is paced: its calls
  may spend 7/30 of `budget.usd_30d` over any 7 days ($23.33 at the default),
  less the recommendation calls already charged in those 7 days. Review calls
  don't count against the pace. `dram recommendations refresh` is not paced,
  and may spend what is left of the 30-day budget. Both also stay inside the
  30-day budget and the added-pack share.
- **Cheapest full read first.** Each account's fixed cost is its prompt with
  no session text: rules, setup, current list, schema, job lines and the
  answer's reservation. Accounts are funded cheapest full read first; each
  gets its full read or what is left, whichever is less. One whose fixed cost
  doesn't fit what is left makes no call, nor does one that is paused, past
  its Codex plan headroom, on Copilot or with no model, and those take none
  of the money.
- **Sampling.** An account whose allotment can't cover a full read reads a
  sample of whole attended sessions, as large a share of them as the
  allotment buys of the full read. Sessions whose last turn is newer than the
  last call that read every session go first, newest first; older ones fill
  what is left in an order fixed by the account and its session IDs, so the
  same history picks the same sample. An account that has never had a full
  read counts every session as new. The sample is then shortened, as a full
  read is, to what the allotment buys. Jobs are never sampled. Labels, totals
  and verification still cover the whole window. A sampled call keeps the
  account's items whose cited prompts are all in sessions it didn't read.
- **After a sample.** A paced refresh of the same history is unchanged and
  makes no call. `dram recommendations refresh` makes the call again, so it
  can read in full what the sample left out.

`dram recommendations refresh --estimate` prints a row for each call: each
account's shared call, then each of the added packs' calls. A row names the
patterns its call judges (`pattern_ids` in JSON), the account's sessions and
how many are new, its fixed cost, its full read, its share, what
is left of the pace and of the 30-day budget, and how many sessions a paced
refresh would read. It opens no agent, reserves nothing and leaves the
recommendations as they are; collecting the window still updates the parse
cache and the price catalog, as a run does.

## Signals

A signal is a structural test code counts in any digest, never reading what
anyone wrote. Any signal can add a `project` to count only there.

| Signal | Counts | Value |
|---|---|---|
| `skill` | prompts that run a skill or slash command | its name |
| `tool` | prompts whose answer calls a tool | the tool name |
| `shell` | prompts whose answer runs a shell command | its first words |
| `tool-error` | prompts with a failed tool call | empty, a tool or a command's first words |
| `declined` | prompts where a tool call was declined at a permission prompt | empty or a tool |
| `background-unseen` | prompts typed after background work sat finished for 10+ minutes | none |
| `followup-changes-files` | prompts that change files within 3 prompts of a skill run that changed none | the skill |
| `model` | prompts or job runs using a model | the model ID |
| `model-switch` | prompts where the session switched model | none |
| `context` | prompts that sent at least this many input tokens | tokens, 150000 if empty |
| `compaction` | prompts during which the context was compacted | none |
| `cache-rebuild` | prompts that sent the context again instead of reading the cache | `idle`, `model_switch`, or empty for either |
| `job` | runs of an unattended job | its label |
| `project` | prompts in a project | the project |
| `short-prompt` | prompts of at most this many words that run no command | words, 2 if empty |
| `command-only` | sessions that only ran one built-in command | the command |
| `redo` | prompts that run a command or tool one of the 3 prompts before also ran | the command's first words or the tool |
| `none` | nothing; the person closes the item by hand | none |

## Savings

Figures are code's, never the model's, in exact decimals, scaled from the
window to a 30-day month. A prompt's wait is capped at 5 minutes. By effect:

| Effect | Figure |
|---|---|
| removes-turns | A cited prompt whose answer did no work (changed no files, ran no skill, published no page, used no subagent) counts in full, with up to 2 minutes of the person's reply time before it. A cited prompt that did work counts the larger of its first model call and the proposal's share of it. Cited job runs count in full. With a `redo` signal, every prompt the signal matched counts in full. |
| reduces-work | The proposal's estimated share of the cited prompts' wait and spend and of the cited job runs' spend. No share, no figure. |
| reprices | Every call on the old model in the matched prompts or job runs, priced at the old and the new model's catalog rates. Subagents keep their own model. |
| shrinks-context | The input above the `context` signal's token count in the matched prompts' calls, at each call's cache-read price. An upper bound. |
| avoids-rebuilds | What the matched `cache-rebuild` rebuilds cost above reading the cache. An upper bound. |

When a figure uses the proposal's estimated share, its basis says so. When the
proposal names a skill to fork into a subagent, each of that skill's calls
also saves the session context it would no longer read, less what a fresh
subagent starts with (the median first call of the window's subagents, else
30k tokens).

Time for shrinks-context, avoids-rebuilds and forks is the wait those tokens
add at the person's own call speed, fitted from at least 30 timed calls.
Without that fit these give no time figure.

Minutes under 5 and dollars under $1 a month each read `-` on their own, as
does any figure without a basis. A figure that needs a price the catalog
doesn't have is left out, and the basis says why.

## Statuses

An item is open until the person acts on it. `fix` marks it in progress,
`done` marks it fixed, `dismiss` hides it, `snooze` hides it for 7 days,
after which it is open again, and `restore` brings a fixed, snoozed or
dismissed item back, but only while the latest refresh, under 30 days old for a
model's item, still has it. On an
item in progress `restore` cancels the fix: the item is open again, and drops
off the list if the latest refresh no longer has it, as it would have had the
fix never started. Items
the person acted on stay listed after refreshes stop finding them. Open items
are listed only while the last refresh is under 30 days old. The list puts in
progress first, then open, snoozed, fixed and dismissed; within each, dollars plus
minutes (a minute counts as $1) a month, the most valuable first.

Each refresh confirms fixes in progress. Once 3 or more sessions have run
since the fix started, it is marked fixed when its signal's rate has at least
halved, and reopened when the rate has not fallen. A fix with no signal, or
whose signal counts runs of the skill or command the fix changes, is left
for the person to close.

## Commands

```sh
dram recommendations                 # open and in-progress items
dram recommendations --all           # snoozed, fixed and dismissed too
dram recommendations --full          # each item in full
dram recommendations show NUMBER|ID  # one in full: its sessions and fix prompt; --run reads an older run
dram recommendations --json --summary  # what the Claude Code plugin reads of the last run
dram recommendations fix ID          # print the fix prompt, mark it in progress; --how keeps a note
dram recommendations dismiss ID      # --reason tells the next refresh why
dram recommendations snooze ID       # hide it for 7 days
dram recommendations done ID
dram recommendations restore ID
dram recommendations refresh         # --estimate prints what a paced refresh would read and spend
dram recommendations match           # the open item a prompt on stdin points at
```

`show` takes the number `dram run` prints or the item's id. It adds the
sessions behind the item, newest 5, one case each, and the pack's advice for
the moment. The cases come from the saved run and quote your prompts, so
`--json` leaves them out, as the list does. An item that only the status file
still has shows no sessions. `--run ID` reads that saved run with today's
statuses; the status commands act on the latest run only and take an id.
Where 2 packs share an id, they refuse it and list each item as
`pack:id`, such as `acme/iac:plan-before-apply`, which they and `show` take.
`evidence` and `report` are hidden names for `show` and the run's report,
kept for one release.

Each takes `--json`. The list reads saved files only and runs no agent
until you send an item from the browser. In the JSON, a snoozed item carries
`snoozed_until`, when it reads as open again, and an item from a local or
unverified pack carries `pack_note`, the caution the terminal prints. Each
item carries `pack_id` and `pack_version`, the pack that produced it and its
version at that refresh, empty when unknown. A carried-forward item keeps
the version that produced it. The plugin's detail card shows them in a dim
line under the title, `pack infracost/recommend@0.1.0`; without a version it
shows `pack infracost/recommend`, and without an ID it shows no line. It
never looks up the installed version. The
list, the browser and the plugin each say a snoozed item is `back in Nd`:
whole days left, rounded up, at least 1. In `--all` a fixed or dismissed
card says so and when, `fixed 2d ago`. A snoozed item the latest refresh no
longer has can't be restored; it drops off the list once the week is up.

In a terminal the list opens as a browser. On the open or in-progress item
under the cursor, `d` dismisses it after a `y`, as `dismiss` does, `s`
snoozes it, as `snooze` does, and `x` marks it fixed, as `done` does; each
is refused for an item the latest run no longer has, since `restore`
couldn't bring it back. The pane scrolls with pgdn, space and ctrl+d, not
`d` or `f`.
`f` sends its fix prompt to a coding agent: the item's own account first,
then each agent setup found whose source is read and whose executable is on
PATH, on its standard account unless `account_dir` names one. A confirm
screen shows the agent, its config directory, the directory it starts in
(always your home), its saved `args` and the exact prompt; `y` sends only once the prompt has
been scrolled to its end. The prompt ends by asking the agent to say when
the change is saved and that you can exit, since no agent can end its own
interactive session. The agent runs in the terminal in its own approval
mode (Claude `--permission-mode manual`, Codex `--ask-for-approval
on-request --sandbox read-only`, Copilot `--interactive`), after your saved
`args`. Saved `args` may hold only a wrapper's `--as`, the model
(`--model`, Codex `-m`), Claude's `--effort` and `--verbose`, `--no-alt-screen`
(Codex, Copilot), Copilot's `--no-color`, and Codex `-c` with the keys
`model`, `model_reasoning_effort`, `model_reasoning_summary` or
`model_verbosity`; anything else refuses the send. The item is marked in progress before the agent starts,
and put back if the agent fails to start or exits non-zero. Only items from
built-in packs, or packs your current settings still allow, with a fix
prompt can be sent; for others, copy the prompt with `fix`.

A scheduled run that worked also refreshes, in the time it has left, at most
once a day, held to the 7-day pace. A run that read a sample says how many
sessions it read and what it had to spend.

## Matching a prompt

`dram recommendations match` reads a prompt on stdin and prints
`{"item": Rec | null, "by": "signal" | "keywords"}`, with `{"item": null}`
when nothing matches. The Claude Code plugin runs it in the background on each
prompt and shows a hint above the prompt on a match. It reads saved files only,
runs no agent, and never saves or prints the prompt.

- **Eligible:** open items from the list, in its order, proposed for the
  Claude account in `$CLAUDE_CONFIG_DIR`, else `~/.claude`. The account is
  found among the history roots, so a symlinked or `~` path names the same
  one; a directory that is none of them is an error that names it, so the
  plugin logs why nothing can match. The first eligible item that matches wins. Only the first 64 KiB of
  the prompt is read.
- **The skill it changes:** a slash command given as `--skill` that names the
  item's `existing` skill or command matches, whatever its signal, so running
  `/pr-create` hints a change to `/pr-create`. An instruction file or setting
  in `existing` never names a skill.
- **Signal:** `skill` matches the slash command given as `--skill`, compared
  as `/x`, `x` or `plugin:x`. `shell` matches when the prompt holds the whole
  value as consecutive words, and only a value of two words or more, since
  `git` or `make` alone are ordinary words. `tool` matches the same way, but only an MCP
  tool (a name with `__`), since built-in tool names are ordinary words. No
  other signal type is a hit.
- **Project:** a signal limited to a project, or of type `project`, lets the
  item match only when `--cwd`'s project is that one. A project alone is never
  a hit.
- **Keywords:** the proposal call writes up to 8 short lowercase keywords per
  item, cleaned by code and kept on the candidate, not the item. Two distinct
  keywords in the prompt, each as consecutive words, are a match; a keyword
  inside another that matched, such as `terraform` in `terraform plan`, counts
  only where the prompt also has it outside that one. A slash command's name, less any `plugin:` prefix, counts as
  part of the prompt, and a word's leading slash is dropped, so `/pr-create`
  and `/infracost:pr-create` match the keyword `pr-create`.
- **Never matched:** code patterns' items, which have no account. Items saved
  before keywords existed match on their signal only, until the next refresh
  that answers.

## Files

In the state directory: `recommendation-candidates.json` holds each
account's current items with their evidence, and how its last call went; one
that can't be decoded is started afresh. A call's `read` says how much of the
history it read; a sampled read adds `sampled`, `allotment_usd`,
`full_read_usd` and, when the 7-day pace set the allotment, `paced`. A call's `complete_at` is when the last call that read every
session ran, carried forward by later calls. `recommendation-statuses.json` holds
what the person did with each item; one that can't be decoded is an error,
never replaced.
