# Pack schema

What a pack may contain, field by field.

A pack is data. It holds no executable code. It names library blocks that live
in the CLI and supplies parameters and prose. Composing blocks needs only a
pack release; adding a block needs a CLI release.

A pack uses the subset of fields it needs. A field another pack uses and this
one does not is absent, not empty, and absence is never a validation error.

## File layout

```
<pack>/
  pack.yaml              manifest
  groups.yaml            pattern ordering and grouping
  outcomes.yaml          named outcome measures
  progress.yaml          milestones
  announcement.md        one-time banner copy
  README.md              what the pack is for
  patterns/<name>/
    pattern.yaml         detection and stages
    text.yaml            everything shown to a person
    guide.md             long-form explanation (optional)
    eval/cases.jsonl     labeled evaluation cases
    eval/fixtures/       one collected history per case, and for a
                         model-detected pattern its recorded response
```

## pack.yaml

| Field | What it does |
| --- | --- |
| `id` | Namespaced pack id, `org/name`. Scopes every pattern id in the pack so two packs cannot collide. No namespace is special-cased, including ours: Infracost packs and patterns are `infracost/<name>`. |
| `name` | Display name. |
| `version` | Pack version. Stamped on every result, so a finding can be traced to the pack that produced it. |
| `min_cli` | Lowest CLI version that has every block this pack names. A pack asking for a block the binary lacks is refused. |
| `channel` | Which release channel this version is intended for: `stable`, `staff`, `dev`. |
| `description` | Prose. What the pack is for and who it is for. |
| `maintainers` | List of owners, each `org/name`. Infracost's packs use `infracost/engineering`, a real GitHub team. This is contact information, not proof of origin: anyone can write any string here, so no host may show it as a mark of an official pack. Origin comes from where the files were fetched from, checked against the allow-list of repository identities. A release signature (Sigstore) is not used yet. |
| `reuses` | Patterns taken from another pack by id. Each entry is `id`, optionally with `text` pointing at a replacement text file. Detection, evaluation cases and the person's existing records carry over, and detection runs once. |
| `accent` | Hex color for this pack's surfaces. A hint; a host that cannot color may ignore it. |
| `announcement` | Markdown file shown once when the pack is first enabled. |
| `section` | Heading this pack's findings are grouped under, where a host groups them. |

## patterns/&lt;name&gt;/pattern.yaml

### Identity and status

| Field | What it does |
| --- | --- |
| `id` | Namespaced pattern id. |
| `version` | Pattern version, bumped when detection or its bar changes. |
| `status` | `stable` or `preview`. A preview pattern is labeled everywhere it appears, and its results stay on the machine — they never reach a team view. |
| `group` | Which group in `groups.yaml` it belongs to. |
| `rung` | Ordering within the group, foundational first. |
| `enabled` | Whether the pattern runs at all. |
| `featured` | Days this pattern is the coach's focus, counted from the pack version that added it. At most one pattern is featured across all loaded packs. |
| `requires` | Pattern ids that should be met before this one is raised. |
| `opportunities` | Whether a missed case is offered as something to act on, or only counted. |
| `reuses` | Reuse a pattern from another pack by id, in place of defining detection here. A reusing pattern may add copy and parameters; it cannot weaken the definition or drop an invariant. |
| `parameters` | Extensions to a reused pattern's parameters. Form: `<param>: {add: [...]}`. |

### Gating

`applies_to` narrows what the pattern is counted against. It takes one check
block with its parameters, the same vocabulary as `detection.code`. A pattern
is only scored on work that passes this gate, so "0 of 0" never reads as a
failure.

Gates in use: `tool_call_matches` (tool plus `command_matches`),
`repo_file_matches` (`glob`, with `present`, `changed` or `contains`).

A gate a build does not run narrows the pattern to nothing rather than to
everything, so the pattern produces no finding and `run --preview` lists it as
one waiting on a check. This build runs `tool_call_matches` and
`repo_file_matches`.

`repo_file_matches` as a gate needs `glob`. The glob is matched against the
path relative to the session's project, the git repository its working
directory is in: `**` is any number of directories and `{a,b}` is either one.
A glob whose `{a,b}` groups stand for more than 64 globs matches nothing.

- With `present: true`, every call in a session passes when a file in the
  project matches `glob`, and a line of it matches `contains` when given. The
  project is read when the run runs, like the mechanisms below. A directory
  that is not in a git repository is not read, so nothing passes.
- Otherwise (`changed: true`), an edit call passes when it ran (it did not
  fail and was not refused), edits a file that matches `glob`, and adds a line
  that `contains` matches, when given. With `contains`, a line `except_in`
  names does not count, and an edit whose added lines are not known (clipped,
  or a `Write` over a file) does not pass. Any other call passes when its
  session made such an edit.

### Detection

`detection.code` is a list of checks, each naming a block and supplying its
parameters. Each entry carries an `id` so copy and evaluation cases can refer
to one check. Several checks in one list are alternatives or supporting
evidence, not a required sequence.

Blocks in use:

| Block | Parameters seen |
| --- | --- |
| `tool_call_sequence` | `later`, `earlier` (each `tool`, `command_matches` and/or `path_matches`), `within_turns`, `fires_when` (`earlier_missing`, `later_present`, `never`, `later_missing`), `ran_only` |
| `tool_call_matches` | `tool`, `command_matches`, `path_matches`, `ran_only` |
| `repo_file_matches` | `scope` (`changed_lines`, `added_blocks`), `any` (list of patterns), `block_matches`, `missing`, `except_in`, `capture` (named capture group) |
| `ci_runs` | `tools` (list), `where` (`github_actions`, `gitlab_ci`, `pre_commit`) |
| `cache_rebuilds` | `min_count` (default 3) |
| `isolated_run` | none |
| `instructions_file` | none |
| `unscoped_allow` | none |
| `price_lookup` | `input` (a capture from an earlier check, as `<check-id>.<capture>`), `flag_when` (`above_percentile_in_repo`, `or_monthly_above_usd`) |
| `permission_rule` | `kind` (`deny`), `matches`, `tool` (default `Bash`) |
| `hook_configured` | `event` (`PreToolUse`), `kind` (`command_guard`), `command_matches`, `tool` (default `Bash`) |

This build runs `tool_call_sequence`, `tool_call_matches`,
`repo_file_matches`, `ci_runs`, `cache_rebuilds`, `isolated_run`,
`instructions_file` and `unscoped_allow` in `detection.code`.
`permission_rule` and `hook_configured` run only as `continuous.mechanisms`;
see Stages. A pattern whose `detection.code` names a block this build does
not run produces no finding, because that check could have fired on cases the
others passed. The run logs `pattern skipped` at debug level for it.

A `tool` of `Edit`, `MultiEdit`, `Write` or `create` matches any file-editing
call, the same way a named shell tool matches any agent's shell tool. A
`tool` of `Read` or `view` matches Claude's `Read` and Copilot's `view`.

`command_matches` runs over a shell call's command line, so it never matches
a call from another tool. `path_matches` runs over the file path a non-shell
call names in `file_path`, `path` or `filePath`, such as a `Read` of `.env`,
with `\` read as `/`. It never matches a shell call: `cat .env` needs
`command_matches`.

`ran_only: true` leaves out a call that failed, or that a deny rule, a hook or
the person refused. Without it such a call is a case, as before. A call with
no recorded result is taken to have run. In `tool_call_sequence` it applies to
`later`, and with `earlier_missing` an `earlier` call that failed does not
clear the case: a test that failed before a commit does not gate it.

With `earlier_missing` or `never`, an `earlier` match ahead of the `later`
match in the same command line counts when `&&` joins them with no `;`, `|`
or line break between, as in `go test ./... && git commit`. Both sides must
use `command_matches`.

`tool_call_sequence` with `fires_when: later_missing` needs `earlier` and
`later`. In each turn it counts one case: the last `earlier` call that ran and
that the gate passes. The gate applies to `earlier` here, not to `later`. The
case is met when a `later` call that was not refused comes after it, in the
same session, within `within_turns` turns counting its own. Gate each step
counts an edit to code with no test after it.

#### Case units

Most checks count calls. A call case cites its record and its place in the
turn. Four checks count a session or a project instead. Their cases have a
`unit`, and `index` 0:

| Unit | Blocks | The case cites |
| --- | --- | --- |
| Session | `cache_rebuilds`, `isolated_run` | The session id |
| Project | `instructions_file`, `unscoped_allow` | The project directory, from `~`, and the project's first session |

A session or project case is never the same case as a call case, so a pattern
that mixes units counts them apart. A session case needs a turn in the
window. A subagent session is not a session case: it shares its parent's
mode and project. When the pattern has a gate, a session or project counts
only if one of its calls passes the gate. A cache rebuild has a usage id, not
a record id, so its case cites the session.

A project case is judged once, against setup as read when the run ran. It
never judges the sessions in the past: adding `CLAUDE.md` today makes the
project met, and it does not turn every earlier session to met. Without a
setup read there is no project case. A session whose directory setup did not
read as a project, such as the home directory, adds no project case.

- `cache_rebuilds` counts each session whose model calls were read for cache
  rebuilds: the report has rebuild data, and usage records for the session.
  It fires on a session with at least
  `min_count` `idle` or `model_switch` cache rebuilds. `other` rebuilds, which
  include the provider evicting the cache, do not count: the person cannot
  avoid them.
- `isolated_run` counts a session whose history recorded the
  `bypassPermissions` permission mode and a worktree fact. It walks the mode
  and worktree state in order, and fires when `bypassPermissions` was on
  while the directory was not a git worktree. Before the first worktree
  fact, that fact's state holds. It reads the history
  only, never the file system, so a worktree removed since still counts as a
  worktree. A session with no worktree fact is unknown and not counted.
  Claude Code records both facts. Codex records `approval_policy`, not a
  permission mode, so a Codex session is never counted.
- `instructions_file` counts each project. It fires when the project has no
  `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`, `.claude/CLAUDE.md` or
  `.github/copilot-instructions.md`, and no account its sessions came from has
  a `CLAUDE.md` or `AGENTS.md`. A `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`
  or `.claude/CLAUDE.md` in a directory between a session's working directory
  and the repository root also counts for the project.
- `unscoped_allow` counts each project. It fires when the project's Claude
  settings, or the account settings of one of its sessions, have a `Bash` or
  `Bash(*)` allow rule. Setup keeps only that yes or no, as `unscoped_allow`,
  not the allow rules: they can hold internal hosts, paths and tokens.

`tool_call_sequence` with `fires_when: never` counts only a `later` call that
has an `earlier` call behind it, both of which ran (neither failed nor was
refused), and never fires. It is evidence that the
right path was taken: dont-drift counts an apply after an edit as a met case.
The edit can be to any file.

`repo_file_matches` reads the file edits in the history: Claude's `Edit`,
`MultiEdit` and `Write`, and Copilot's `edit` and `create`, by tool name. A
call from another tool with the same parameters is not read. Codex
`apply_patch` and edits made by a shell command (`sed`, `terraform fmt`) are
not read. Each edit call is one case.

- A history record keeps 18,000 characters, so a larger edit is clipped. A
  clipped edit keeps its path for a gate, and a check does not count it.
- A check does not count an edit that failed or that the person refused. The
  next `Write` to that file is then not compared with it.
- Every regex runs over one line at a time, without its indentation and
  comments. Whole-line `#` and `//` comments and `/* */` comment blocks never
  match, and neither does a trailing `#`, `//` or `/*` comment or a `/* */`
  span inside a line. A `/*` that leaves a line open opens a comment block. A
  marker counts only at the start of a line or after a space or tab, so
  `arn:...:logs/*` and `https://` are not comments. Text in double quotes is
  kept. A commented-out line is not in the file, so
  uncommenting it adds it and commenting it out takes it out.
- A heredoc's body (`<<EOF` or `<<-EOF` to its end marker) is read line by
  line but opens and closes no block.
- A `Write` is compared with what the session last wrote to the file, when
  its earlier `Write` and edits make that known. Otherwise a Claude `Write`
  is counted only when its result says it created the file: without that
  result, the file may have been there and what it added is not known.
  Copilot's `create` always makes a new file.
- A check does not take `present`, `glob` or `contains`: it reads every edit
  the gate passes, so they go on `applies_to`.
- `scope: changed_lines` (the default) needs `any`. It counts an edit that
  adds a line `any` matches. It fires unless later edits to the same file, in
  the same session and before a `terraform`, `tofu` or `terragrunt` apply,
  took every copy of such a line out again: a widening caught and removed is
  met. An apply the person refused does not stop the search, and an edit
  that failed or was refused does not fix anything. A whole-file write takes
  out every line it does not hold. An edit whose replaced text is part of
  one line changes that line, because the text an edit replaces is unique in
  the file; with `replace_all` it changes every copy. A copy changed into a
  line `any` still matches, outside `except_in`, is not taken out. A comment
  added to the line does not change it.
- `scope: added_blocks` needs `block_matches`. It reads the top-level blocks
  the edit adds: a block whose header line was not in the text the edit
  replaced, and whose closing brace is in the edit too. A renamed header with
  no body in the edit is not a new block. A block opened and closed on one
  line counts, and its body is its one line. It counts an edit that adds a block `block_matches` names, and
  fires when such a block has no line `missing` matches, or has a line `any`
  matches. A later edit before an apply clears it when it adds a `missing`
  line, or takes out the `any` line. A later edit that does not show its
  block is taken to be inside the counted one when the text it replaces holds
  a line that only that block has. A line of braces alone does not count.
- `except_in` is a block header regex. A line inside such a block, at any
  depth, is not counted, and neither is a line or block it names. Only the headers in
  the edit's own text are seen: an edit that changes one line inside an
  existing `egress` block shows no header, so `except_in` cannot clear it.
- `capture` takes its first group from the first counted block and adds it to
  the case detail. On its own it never fires.

`ci_runs` in `detection.code` is supporting evidence. Each session with a call
the gate passes is one case, met when the project's CI names a tool, and not
counted otherwise. It never fires. The pattern counts its case only for a
session no other check counted, so a scanner in CI does not add a met case
beside a miss. Every session the gate passes can become a met case, so a
pattern with a `ci_runs` check needs a gate as narrow as what it judges:
`contains`, and `except_in` for the lines its check does not count.
`continuous` still comes from the mechanism.

`detection.model` as an optional sibling of `detection.code`, for a pattern
whose findings are generated per person rather than named ahead of time. It
names a block (`propose`) and supplies the prompt, the thresholds and the
checks the model may cite. See "Generated patterns" below.

### Stages

Stages are `seen` → `forming` → `established` → `continuous`. A pack does not
redefine them. No totals, no streaks, no ranking: a pack cannot add a grade or
a score.

| Field | What it does |
| --- | --- |
| `seen.when` | Prose saying what counts as the person having done the right thing in a single case. |
| `continuous.mechanisms` | Check blocks that establish the thing now happens without the person. |
| `continuous.held.applies_when` | When the invariant is in scope. |
| `continuous.held.holds_when` | What it looks like when the mechanism held. |
| `continuous.held.not_holding_when` | What it looks like when it did not. |
| `automate` | Prose arguing for the mechanism over doing it by hand. |

This build reaches `seen` and `continuous`; it does not judge `forming`,
`established` or `continuous.held`.

A pattern is `continuous` when one of its mechanisms passed for every session
it was counted against, in the latest setup dram observed at or before each
session started, whatever its status says about past calls. A mechanism is
named by its `id`, else `<block>[<index>]`. Each saved run with installed
packs reads a `setup` snapshot and records which mechanisms passed in each
scope. Later runs judge sessions against that history, as
[result-store.md](result-store.md#setup-history) describes. A run reads setup only when a
loaded pattern names a mechanism this build runs, a `ci_runs`,
`instructions_file` or `unscoped_allow` check, or any `repo_file_matches`
entry. The project directory comes from setup, so `repo_file_matches` always
reads it. `instructions_file` and `unscoped_allow` judge each project against
the setup as read when the run ran, not against the history.

- A session's project is the git repository its working directory is in. A
  session outside any repository, or in a directory removed since, has no
  project, so no project check counts it. Its account is the agent config directory it was read
  from. Account settings apply only to sessions from that directory.
- A Claude account's managed policy comes from the highest of these sources
  that has a top-level key, as in Claude Code:
  1. `server`: the server-managed settings cache, `remote-settings.json` in
     the account's directory. dram reads only this local cache, and skips it
     24 hours after it was last written, as Claude Code does.
  2. `profile`: the macOS configuration profile
     `/Library/Managed Preferences/<user>/com.anthropic.claudecode.plist`,
     else the same file without `<user>`. `hklm`: the Windows
     `HKLM\SOFTWARE\Policies\ClaudeCode` `Settings` value.
  3. `files`: `managed-settings.json` and `managed-settings.d/*.json`.
  4. `hkcu`: the Windows `HKCU\SOFTWARE\Policies\ClaudeCode` `Settings` value.

  A source with only `env` keys still wins. If the winning source sets
  `managedSourcesBehavior` to `"merge"` (Claude Code v2.1.242 or later),
  every source's rules and hooks apply. If a present source cannot be read
  or parsed before a winner is found, no managed policy applies. The
  account's `managed` field in the snapshot names the source: `server`,
  `profile`, `hklm`, `files`, `hkcu`, `merged` (the winning source asked
  for merge) or `unreadable`. It is absent when no source has keys.
- `permission_rule` reads Claude Code `permissions.deny` rules from account
  and project settings, and from the managed policy that applies to each
  Claude account. `hook_configured` reads hooks from the same places.
  `matches` runs over a `Bash(...)` rule's command, with a trailing `:*` or
  ` *` removed, so `Bash(terraform apply:*)` is read as `terraform apply`.
  `Bash` and `Bash(*)` deny every command, so they always hold. Rules on
  other tools are skipped. An unreadable `matches` leaves that mechanism
  out, not the pattern's finding.
- `permission_rule` and `hook_configured` take `tool`: one tool name, or
  several joined by `|`. Without it the tool is `Bash`. With `tool: Read`,
  `matches` runs over a `Read(...)` rule's argument as written, so
  `Read(./.env)` is read as `./.env`. A rule on all of a tool, such as `Read`
  or `Read(*)`, holds only for that tool: a `Bash` deny does not hold for
  `tool: Read`. A hook holds when its matcher covers any of the tools.
- `matches` is compared with the rule's text, not with the commands the
  pattern counted. Write it to accept every rule that blocks those commands
  and nothing narrower: `^(terraform|tofu)\s+apply(\s.*-auto-approve.*)?$`
  accepts `terraform apply` and `terraform apply -auto-approve` but not
  `terraform destroy -auto-approve`. It still cannot tell that a `tofu` rule
  does not cover `terraform` sessions, or that one narrow rule such as
  `aws ec2 delete-snapshot` leaves other mutations open. A deny rule matches
  a command prefix, so another spelling, such as `terraform -chdir=x apply`,
  can still run.
- `hook_configured` holds when a hook on `event` covers the tool (its
  matcher is empty, `*`, or a regex matching the tool name) and `command_matches`
  matches its command. Only `type: command` hooks count. A `command_guard`
  without `command_matches` never holds. The command is usually a script
  path, so `command_matches` mostly sees a file name: a guard named
  `tf-guard.sh` needs `tf` in the pattern, and a logger named
  `log-terraform.sh` counts as a guard. Whether the hook actually refuses a
  call is not checked. Hook commands are clipped to 240 characters and
  redacted, so a long command can fail to match.
- `ci_runs` holds when the project's `.github/workflows/*.yml`,
  `.gitlab-ci.yml` or `.pre-commit-config.yaml` names one of `tools`, in
  `where` when given, outside a `#` comment line. A step that is disabled
  still counts. Only which tool was found where is kept.
- `repo_file_matches` as a mechanism needs `glob` and `present: true`. It
  holds when a file in the project matches `glob`, and a line of it matches
  `contains` when given, outside a comment as the checks read one. The walk
  skips `.git`, `.terraform`, `.terragrunt-cache`, `node_modules` and `vendor`,
  stops after 50,000 entries with a warning, and reads 256 KiB of each file.
  Past the limit a file reads as no match. Only a project in a git repository
  is read. A project directory that is a symlink is read through its target.
  A symlinked file counts only when it resolves to a file inside the project.
  The mechanism holds for the whole project, whatever stack or provider a
  session edited. Only which
  `glob` and `contains` pair matched is kept, as `files`; no path and no
  content.
- Codex rules and hooks are not read: `permission_rule` and
  `hook_configured` never hold for a Codex session.

### Moments

`moments` is a list of cheap local matchers for the live path in a host that
has one.
No model call, nothing stored. Each entry names a `signal` block with its
parameters: `tool_repeats` takes `tool`, `command_matches`, `count` and
`window_turns`.

### Outcomes

`outcomes` is a list of ids defined in `outcomes.yaml`.

## patterns/&lt;name&gt;/text.yaml

Everything a person reads. Code fills the placeholders; the pack writes no
figures itself.

Each field is a purpose, not a surface. Which surface draws it is the host's
decision, in `docs/host-capabilities.md`. What a run writes these fields into
is in `docs/result-store.md`. A host that has no surface for a field leaves it
out; it never draws it somewhere else instead.

| Field | What it does |
| --- | --- |
| `name` | Pattern name as shown. |
| `summary` | One line under the name. |
| `preview_note` | Shown in place of a claim when `status: preview`. |
| `report.seen` | When the pattern was met. Placeholders `{cases}`, `{applicable}`. |
| `report.not_seen` | When it was not. Placeholder `{count}`. |
| `report.continuous` | When a mechanism now does it. |
| `report.slipped` | When an established pattern was missed again. Placeholder `{session}`. |
| `next_step` | The one thing to do next. `recs show` shows it under **change**. |
| `advice` | Advice for the moment the behavior happened, in `recs show` only, under **for that moment**. |
| `interrupt` | One line, shown at the moment the behavior happens, where a host can interrupt. |
| `fix_prompt` | The body of the prompt that fixes it. `recs show` prints it last, under **prompt**. The safety wrapper around it is code and is not pack content. |

Placeholders: `{cases}`, `{applicable}`, `{count}`, `{session}`, `{sessions}`.

The report shows, per recommendation, its number and `name`, `summary`, the
report line and `next_step`; a met pattern shows its name only. `advice`, the
cases and `fix_prompt` are on `dram recs show <n>`. The labels there are code
labels. A slot the pack left empty drops its label and never borrows another
slot's text.

### No grades

A report names patterns and counts cases. It never grades, scores or ranks
the person. `summary`, every `report.*` variant, `next_step`, `advice` and
`interrupt` may not contain `%` or the whole words grade, score or rank, in
any case. `{cases} of {applicable}` is a count and is allowed. `fix_prompt`
is exempt, because it is written for an agent. A model's proposal is held to
the same words: one whose title, problem, change or unit uses one is
rejected and not shown. In a proposal only a `%` after a number counts,
since its change can hold shell such as `date +%F`.

A pack that breaks the rule is refused like any other invalid pack. A
third-party pack is then skipped, so the set is partial; a run keeps the
skipped pack's carried-forward items rather than treating it as uninstalled.

`writes` as an optional sibling of `text`, declaring the fields a model fills
rather than the author, with their limits. See "Generated patterns" below.

## groups.yaml

| Field | What it does |
| --- | --- |
| `groups[].id` | Group id, referenced by a pattern's `group`. |
| `groups[].name` | Display name. |
| `groups[].description` | Prose. |
| `groups[].patterns` | Pattern names in display order, foundational first. |

## outcomes.yaml

| Field | What it does |
| --- | --- |
| `outcomes[].id` | Referenced by a pattern's `outcomes` list. |
| `outcomes[].measure` | The measurement block in the CLI: `reverted_within`, `repeat_correction`. |
| `outcomes[].params` | Parameters for that block, such as `days`. |
| `outcomes[].groups` | Groups the measure applies to. |

## progress.yaml

Milestones composed from fixed building blocks. A pack adds milestones; it
cannot redefine the stages.

| Field | What it does |
| --- | --- |
| `milestones[].id` | Milestone id. |
| `milestones[].name` | Display name. |
| `milestones[].block` | Building block: `first_seen`, `seen_again`, `step_up`, `since_enabled`. |
| `milestones[].pattern` | Pattern it is measured on. |
| `milestones[].scope` | Qualifier on the block, such as `different_day`. |
| `milestones[].from` / `to_stage` | For `step_up`: the pattern and the stage reached. |
| `milestones[].counting_from` | Where the clock starts, such as `since_enabled`. |

## patterns/&lt;name&gt;/eval/cases.jsonl

One labeled case per line, run by the evaluation runner as the CI merge bar
and by `pack eval` locally.

| Field | What it does |
| --- | --- |
| `id` | Case id, by convention `pos-N` / `neg-N`. |
| `packet` | Path to the fixture the case is judged against, relative to the pattern's `eval/` directory. |
| `expect` | What detection must reach. For a code-checked pattern, one stage name: `seen`, `continuous`, `opportunity` or `none`. For a model-judged pattern, either `{"proposes": {"kind": ..., "signal": ...}}` or `{"proposes": "nothing"}`. |
| `why` | Prose for whoever reads a failure. |
| `unevaluable` | The author saying this case cannot be judged from a fixture, and why. It is reported with that reason, never run, and never a pass. |

`none` is the pattern producing no finding, because it was counted against
nothing. `opportunity` is a missed case. Every declared case must produce
exactly its `expect`; there is no passing average.

## patterns/&lt;name&gt;/eval/fixtures/

One JSON file per case, holding a collected history in the same shape a run
assembles and the check blocks read. There is no second input type, so a
fixture that passes evaluation cannot behave differently on a real session.

Fixtures are hand-authored, with invented repository names and paths. Nothing
is copied out of a real transcript, so no redaction step stands between a
contributor and a published pack.

A case that turns on the project's configuration or files writes them as an
optional `setup` key, as a run would read it:

```json
"setup": {
  "read_at": "2026-10-12T14:00:00Z",
  "accounts": {"/home/dana/.claude": {"hooks": [{"event": "PreToolUse", "matcher": "Bash", "command": "tf-guard.sh"}]}},
  "projects": {"/home/dana/code/orchard-infra": {
    "deny": ["Bash(terraform apply -auto-approve:*)"],
    "ci": [{"tool": "infracost", "where": "github_actions"}],
    "files": [{"glob": "**/*.tf"}, {"glob": "**/*.tf", "contains": "default_tags\\s*\\{"}]
  }}
}
```

`accounts` is keyed by a session's `meta.root`, `projects` by its `cwd` or a
directory above it. A `files` entry must repeat the pattern's `glob` and
`contains` exactly. `instructions: true` and `unscoped_allow: true` on an
account or a project are what `instructions_file` and `unscoped_allow` read.

A case that turns on how the host ran a session puts `facts` on the session,
as collection writes them: `{"kind": "permission_mode", "mode":
"bypassPermissions"}` or `{"kind": "worktree", "worktree": false}`, each with
an `id` and a `timestamp`. A case that turns on cache rebuilds writes
`activity.cache_rebuilds.rebuilds`, each with `session_id` and `cause`.

`pack eval` reads no local setup history. It converts the fixture's `setup`
into one observation per scope, dated at the fixture's first session start,
and judges mechanisms with the same logic a run uses. A session's start is its
`started` field, else the earliest timestamp of the evidence its work records
cite. A session with neither has no start and earns no credit.

A case that turns on what a file edit wrote puts it in the tool call, as the
agent sent it: `Edit` with `old_string` and `new_string`, or `Write` with
`content`. A call with only `file_path` is not read as an edit.

A case whose detection needs a check block this build does not run is reported
as unevaluable and named. It is not a pass. A pattern with no evaluable case
fails, so nothing merges looking green on cases that never ran.

A model-detected pattern's case carries a recorded model response beside its
fixture, named for the fixture with `.answer.json` in place of `.json`. The
runner reads that in place of calling the model, and judges the parse and
verify stages against it, so an evaluation makes no model call, needs no key
and no price catalog, and cannot fail on a change of wording. Re-record the
response when the prompt changes.

## Generated patterns

Most patterns know what they are about before anyone runs them:
`plan-before-apply` is about `terraform apply`. A generated pattern does not.
Its findings do not exist until a model has read the person's history, so there
is no pattern id to hang `text.yaml` on and no check the author can bind ahead
of time.

Optional fields cover it, and none changes anything above. This part of the
format is not settled.

```yaml
detection:
  model:
    block: propose
    prompt: judge.md
    max_items: 10
    may_cite: [tool, shell, model-switch, context, compaction, cache-rebuild]

verify:
  min_occurrences: 3
  min_sessions: 2
```

```yaml
# writes.yaml
items:
  max: 10
  fields:
    title:   {max_length: 80}
    problem: {max_length: 400}
    change:  {max_length: 3000}
```

`may_cite` is the list of check blocks the model may name as the structural
test behind an item. This is the one real inversion against the code patterns:
there the author binds the check, here the model picks one from a list the
author allows.

A `may_cite` entry may carry parameters for its check, such as
`background-unseen: {after_minutes: 10}`. What each check counts, and the
sentence the model reads about it, belong to the CLI, so they cannot drift from
the code. The pack chooses which checks and tunes them.

The same rule covers every passage of a prompt that describes what the CLI
does: what each input contains, and how each effect's saving is counted. A
prompt holds only what the pack decides: the goal, the quality rules, the
kinds and what it knows about the agents.

The built-in model patterns share one call per account, so the CLI writes the
prompt's frame once around them: the role line ("You are reviewing one
person's recent use of AI coding agents."), a numbered sentence for each data
section any pattern reads, what the answer holds, and that the data is data.
A `judge.md` is one section of that prompt. It starts with the pattern's own
goal, not a role line, and does not list the inputs. A prompt written when
`{{inputs}}` was required still loads: the CLI fills `{{inputs}}` with a
pointer to the frame's list. Each added pack has calls of its own for its
model patterns, up to 8 patterns in each call, with the same frame around
their sections: no other pack's prompt text is in those calls. In a shared
call, a pattern
whose `window_days` is narrower than the call's is told the date its window
starts.

A judge prompt must carry every placeholder below, or the pack is refused:

| Placeholder | What the CLI fills in |
| --- | --- |
| `{{effects}}` | A sentence for each effect the pattern declares: when it applies and how code counts its saving. |
| `{{kinds}}` | The kinds from `kinds.yaml`, with their help. |
| `{{signals}}` | A sentence for each check `may_cite` allows, carrying the parameters the pack set. |
| `{{max}}` | `max_items`. |
| `{{min_occurrences}}`, `{{min_sessions}}` | The `verify` bar. |

`{{agents}}` is required when the block names an `agents` file. `{{max_wait}}`
is filled in where a prompt writes it, but is not required: the frame's
history sentence already carries it.

What the CLI does with each `detection.model` key:

| Key | Honored as |
| --- | --- |
| `input` | The data sections the prompt describes and writes, in the CLI's order: CURRENT, SETUP, HISTORY. All three when absent. It must include `history`, which verify checks every citation against. A shared call reads every section any of its patterns lists. |
| `effort` | The call's reasoning effort. It can lower the CLI's own (`medium`), never raise it, since the budget is sized for that. A shared call runs at the highest effort any of its patterns asks for. |
| `window_days`, `max_items` | Honored, capped at the CLI's own bounds. A shared call reads the widest window any of its patterns asks for; each pattern is verified and confirmed over its own. `max_items` is per pattern. |
| `may_cite` parameters | `background-unseen.after_minutes`, `followup-changes-files.within_prompts`, `redo.within_prompts` and `context.default_tokens` set both the sentence the model reads and what the check counts. `short-prompt.default_words` is accepted and ignored: HISTORY marks short prompts by the CLI's count, and the check keeps it. |
| `max_output_tokens`, `max_wait_minutes` | Accepted and ignored. The CLI estimates a call's cost at its own answer size and sets how long a call waits. |

An effect whose sentence names a signal is offered only when the pattern
offers that signal: `shrinks-context` needs `context`, and `avoids-rebuilds`
needs `cache-rebuild`.

A `max_length` in `writes.yaml` for `title`, `unit`, `problem` or `change`
shortens that field in the answer's schema and in parsing. It cannot lengthen
one past the CLI's own limit.

The runner knows blocks, never packs. No Go code names a pack, and a second
pack using the same blocks runs with no code change.

A full draft is in `docs/drafts/recommend-pack/`. It adds four files a
generated pattern needs and a code pattern does not: `judge.md` (the prompt),
`kinds.yaml` (what an item may be, which the block must name, else the pattern
would offer the model no vocabulary), `effects.yaml` (how its saving is worked
out) and `writes.yaml` (the answer's schema). It also adds `verify` and
`confirm` to `pattern.yaml`. None of these are settled.

## dram.yaml

A pack that is not built into the binary is fetched from a repository. A
repository offers packs by carrying `dram.yaml` at its root:

```yaml
index: 1
name: Acme packs
packs:
  - id: acme/aws-tagging
    path: packs/aws-tagging
    description: Tagging policy for our AWS estate
  - id: acme/guardrails
    repo: github.com/acme/other
    path: guardrails
```

`index` is the format version, read before anything else, so a file written
for a newer CLI says so rather than failing on a field this build lacks.

`id` must be the id the pack's own `pack.yaml` carries. Install reads the pack
and refuses one that disagrees, so an index cannot install a pack under a
different id than it declares. It does not prove who owns the id: any registry
may offer `infracost/recommend` if the pack it points at calls itself that, and
an installed pack of that id takes the place of the built-in one.

`path` is relative to the repository root, and may not leave it.

`repo` is `host/owner/name`, and defaults to the repository the file was read
from. That default is the only difference between a repository publishing its
own packs and a registry aggregating other people's: both are this one file.

### What a fetched pack may not contain

A symbolic link, anywhere under the pack directory. The tree is moved into a
directory the CLI owns, and a link reaches wherever it points.

### A share instead of a repository

A company that keeps its own packs on a mounted share names the directory
instead of a repository:

```sh
dram pack registry add /Volumes/corp/infracost-packs
```

The directory needs the same `dram.yaml` at its root. Nothing is
fetched and git is not used: the index is read where it is, and installing
copies the pack in, so it keeps working when the share is not mounted. There
is no commit to record, so a pack taken from a share is not pinned.

A source is read as a directory when it starts with `/`, `./`, `../` or `~`.
Anything else is a repository: `owner/name` on github.com, `host/owner/name`
anywhere, or an `https://` URL.

### .dram/packs.yaml

A project pins the packs it uses, committed beside the code they apply to:

```yaml
packs:
  - id: acme/aws-tagging
    repo: github.com/acme/packs
    ref: v1.2.0
```

A pinned pack replaces an installed or built-in pack of the same id. The pins
are committed; the fetched trees under `.dram/packs/` are not.

`pack install` writes a record of what it took — the repository it was taken
from, the ref, the commit and a digest of the files — under the state
directory, keyed by the project it describes. Loading checks every pinned tree
against that record and refuses one that is missing, that does not match the
pin, or that has changed since.

The record is deliberately **not** in the project. A clone controls every file
it ships, so a record inside the project would let it vouch for its own trees:
commit a tree, commit a record naming an allowed repository and the tree's own
digest, and the tree would load as allowed. Keeping the record under the state
directory means only this machine's own `pack install` can vouch for a tree,
and a tree committed into a repository by hand does not load.

One consequence: a clone on a new machine, or after the record is cleared,
must run `pack install` before its pinned packs load.

## Which packs are allowed to run

A pack is prompt text a model executes, so whether it runs is decided before
its files are read, not labeled afterwards. The decision rests on where the
files came from — `Installed.Repo` or `Fetched.From`, the place they were
actually fetched from, not the registry or the pin that pointed at them. An
index entry may name a different repository from the one its index lives in,
and it is the entry's repository that the files come from, so that is what is
checked. No signature is involved.

A source is one of four kinds, and the kind is a property of the route the
files took, not of how the source is spelled:

| Kind | Where it came from | Trusted as |
| --- | --- | --- |
| `builtin` | Built into this binary | `builtin` |
| `local` | A directory or share the person named on the command line | `allowed` |
| `installed` | A repository an added registry offers | by allow-list |
| `pinned` | `.dram/packs.yaml`, which arrives with a clone | by allow-list |

A pinned source is `pinned` whatever its repository field looks like. The pins
file is committed, so a clone carries it; letting a pin claim a local source's
standing would let the clone opt its reader in.

The allow-list holds `github.com/infracost/*` and whatever the managed file
adds. A pack from anywhere else is `unverified`, and does not load until the
person opts in:

```
dram pack trust <pack-id>        # this pack, from the repository it came from
dram pack trust <repo>           # every pack that repository ships
dram pack install <id> --trust   # opt in as part of installing
```

Opt-ins are saved under `packs.allow_unverified` in the state directory's
`settings.json`, as `repo` or `repo@pack-id`. They are never read from a
project. An opt-in lets a pack run; it does not vouch for it, so the pack is
still labeled unverified in the report, in `recs show`, in `pack list` and in
`pack show`.

An allow-listed repository counts only when the files were taken at its
default branch, a branch or a tag. Taken at a commit id, full or short, the
pack is `unverified`: GitHub serves a fork's commits through the parent
repository, so a commit id proves nothing was reviewed. Any ref of 7 to 40
lowercase hex characters reads as a commit id, so a branch or tag named that
way is treated the same. Outside the reserved scope an opt-in still loads it;
inside, it is refused and the reason says to pin a branch or tag. A pin at a
commit id of an allowed repository is refused before anything is fetched at it.

### The reserved scope

The `infracost/` pack-id scope is reserved. An unverified pack claiming it is
refused whether or not the person opted in, so an added registry cannot ship a
pack calling itself `infracost/iac` and take over its prompt text, and cannot
ship a look-alike such as `infracost/iac-pro` either. A fork that keeps our
ids has to rename. Pattern ids are scoped by their pack id, so this covers
pattern ids too.

### Managed settings

An administrator can decide this for a machine in a file the CLI reads and the
person cannot write:

| OS | Path |
| --- | --- |
| macOS | `/Library/Application Support/Dram/managed-settings.json` |
| Linux | `/etc/dram/managed-settings.json` |
| Windows | `C:\Program Files\Dram\managed-settings.json` |

```json
{"packs": {"block_added": true, "allow": ["github.com/acme/*"]}}
```

`allow` extends the built-in allow-list; packs matching it load as `allowed`,
unlabeled, with no per-person opt-in. It cannot shorten the list:
`github.com/infracost/*` is always allowed, because the built-in packs are the
product. `block_added` skips every pack that is not built in, including ones
`allow` covers and ones the person opted in to. A file that will not parse is
an error, not a fallback to permitting.

A skipped pack is named with its reason. A managed block names the file and
offers no command, because no command would help; a missing opt-in names
`dram pack trust`.

### The budget added packs share

Added packs share the one 30-day USD ledger with the built-in packs and can
never spend what a core call needed. Two things hold that:

- Built-in packs are asked before added ones within a run, so a core call
  reserves first whatever the pack ids sort to.
- Added packs together may spend at most `budget.added_percent` of
  `budget.usd_30d`, 25 by default. The ledger records each call's `pack_trust`,
  so the share is measured across the same rolling window the budget uses.
  100 lifts the cap; 0 means they may spend nothing.

"Added" is decided by trust, not by the pack id. An allowed repository may
ship an `infracost/` id, and its calls are still an added pack's spending.

Ordering alone only protects within one run; the window is shared between
runs, which is what the cap is for. Calls recorded before trust was
tracked carry none, and count as built-in rather than added.

## Authoring a pack

The loop for whoever is writing a pack, fastest first. `validate` and `eval`
read the working directory beside the built-in packs only, so their answer does
not depend on what this machine has installed. `replay` and `run --local-pack`
also load the installed and pinned packs, and the working pack replaces any of
them with the same id. `replay` and `--local-pack` do not run mechanism checks,
so a broken mechanism, such as a bad `matches` regex, is only absent from
`held_by`. Run `pack eval` to see the warning.

| Command | What it does |
| --- | --- |
| `pack validate DIR` | Schema and block references. |
| `pack eval [DIR]` | The pack's own `cases.jsonl` against its fixtures. |
| `pack replay [DIR] --since 30d` | Reads this machine's sessions since then once, runs the installed packs and then the same packs with DIR in place, and names every pattern that now says something different. Code checks only; it never calls a model. DIR defaults to the current directory when it holds `pack.yaml`. With `--json` it also lists DIR's findings: the newest 20 cases per check, the ones a run keeps. |
| `run --local-pack DIR` | A real run with the working pack. It calls no model and does not refresh recommendations. Add `--no-save`, here or on any run, to print the result without saving it or refreshing recommendations. |

A run from `--local-pack` that is saved becomes the latest run, stamped
`kind: local`. A directory the person named is trusted as `allowed`, so it may
replace a built-in pack of the same id; the card and the preview mark it local.

## What never moves into a pack

These stay in the CLI, whatever a pack says:

- The invariants every recognition passes: quoted verbatim, authored by the
  person, inside the window
- What may leave the machine
- The trust rule on added packs: a pack from outside the allow-list does not
  load without an explicit opt-in, an administrator can block added packs
  outright, and what does load is labeled unverified
- No grade, score or ranking anywhere
- Budgets and safety limits
- The fix-prompt safety wrapper. The body of a fix prompt is pack copy; the
  wrapper is not

## Open

- Whether `detection.code` entries are alternatives, a sequence, or both, and
  how a pattern says which. The example pack has cases of each reading and
  nothing that states it.
- What `opportunities: false` changes in the report.
- Whether `applies_to` accepts more than one check.
- Whether `requires` gates detection or only display.
