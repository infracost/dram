# Host capabilities

What Claude Code, Codex and Copilot CLI can each draw, and what that means for
pack copy.

The CLI produces one result. Each host draws what it can. A pack never names a
host surface, because no pack author can know what every host has. This file is
the evidence behind that rule.

## Where these facts come from

| Host | Source |
| --- | --- |
| Claude Code | `plugin/hooks/` in this repository — the surfaces our own plugin already binds |
| Codex | `codex-rs/app-server-protocol/schema/typescript/v2/Hook*.ts` in `openai/codex` |
| Copilot CLI | `README.md` and `changelog.md` in `github/copilot-cli` |

The Codex and Copilot prose documentation lives on `developers.openai.com` and
`docs.github.com`, which were not reachable when this was written. Anything
below that is not in the table above is marked unverified.

## Capability matrix

| | Claude Code | Codex | Copilot CLI |
| --- | --- | --- | --- |
| How our code runs inside | plugin (mod) with typed hooks | hooks: `command`, `mcpTool`, `prompt`, `agent` | hooks, plugins, MCP servers |
| Draw arbitrary components | yes — JSX, `Box`, `Button` | no | no |
| Persistent status line | yes — under each answer | no | yes — custom status line |
| Interrupt above the prompt | yes — `AbovePrompt` | no | no |
| Rich panel | yes — `Pane`, open/close/list | no | no |
| Interactive actions | yes — buttons with hotkeys | no | no |
| Block a prompt | yes — `drop` with a reason | yes — `stop` output kind | unverified |
| Inject context for the model | unverified | yes — `additionalContext` | yes — `userPromptSubmitted` |
| Fill the prompt box | yes — `$.prompt.fill` | unverified | unverified |
| Slash command | yes — `$.command.register` | yes | yes |
| Agent-callable tool | yes — `$.tool.register` | yes — via MCP | yes — via MCP |
| Transient message | yes — `$.ui.toast` | yes — hook `statusMessage` | unverified |

## Claude Code

The richest host, and the only one that can draw. Our plugin binds all of this
today in `plugin/hooks/register.tsx`.

**Events:** `session.start`, `session.measure`, `prompt.submit`,
`turn.complete`, `command.run`, `tool.call`, `ui.render`, `ui.focus`. The
pane's focus ring raises `ui.focus` as the arrows move it, which is how the
Recommendations list selects a row; a `ui.focus` hook sees which element, not
which key moved it. The desktop app's arrows scroll the pane instead, and it
gives the pane the keyboard unreliably (`$.ui.focus` reports the move, yet keys
still reach the prompt box). The pane offers no hotkeys on any surface: a row
and a card's actions are clicked. The desktop also draws no fill
or padding around a plain `Button`, and a `Box` has no corner radius: its tabs
are native buttons with the color on the label, and recommendation tags are
colored text, not buttons, since a tag does nothing when pressed. A row click
there only selects; only the terminal asks for the pane's keyboard.

**Render components:** `Pane`, `AbovePrompt`, `TurnDuration`,
`AssistantMessage`. A handler returns an element, or calls `next(e)` to keep
the engine's own.

**Surfaces:** `e.surface` distinguishes `terminal` from the others. The
terminal draws a closing line after each answer and the others do not, so the
same status note is attached in two different places depending on surface. A
host is therefore not one surface — Claude Code alone is at least two.

**Actions:** buttons with `hotkey`, `variant` and `role="dismiss"`, each with
an `onPress`.

**Blocking:** `prompt.submit` may return `{ drop: reason }`. We use this for
budget enforcement, and pair it with `$.prompt.fill` to give the prompt back
afterwards.

**Reading its own state:** `$.session.usage()` gives token counts and rate
limit windows with `kind` and `percentUsed`.

**Background work during a turn** (from the engine's types, Claude Code
2.1.332):

- `AbovePrompt` is drawn while a turn runs (`isWorking` is true). It is drawn
  again after `$.ui.invalidate('ui.render')` or a write to `$.state` that it
  read. A `prompt.submit` hook can therefore start work, return, and let a
  band appear mid-turn.
- A slash submission reaches `prompt.submit` with `e.command = { name, args }`,
  for example `{ name: 'review', args: 'the diff' }`. The name has no slash,
  and aliases are resolved. A skill with `context: fork` raises no
  `prompt.submit`; every typed slash command, forked or not, raises
  `command.run`, whose `origin.kind` is `composer` for the person's Enter.
- `$.process.run(argv, { stdin, timeoutMs })` writes `stdin` to the child and
  then closes it. The child is killed at `timeoutMs`, which defaults to 30s.
- `$.env.get(name)` reads the Claude Code process's own environment, which is
  the session's, and gives `undefined` when the variable is unset. The name
  must be a string literal.

## Codex

Hooks only. Text in, text out, no drawing.

**Events:** `preModelRequest`, `postModelRequest`, `preToolUse`,
`permissionRequest`, `postToolUse`, `preCompact`, `postCompact`,
`sessionStart`, `sessionEnd`, `userPromptSubmit`, `subagentStart`,
`subagentStop`, `stop`, `interrupt`.

**Handlers:** `command`, `mcpTool`, `prompt`, `agent`. Each runs `sync` or
`async`, with an optional `timeoutSec`.

**Output:** a list of entries, each `{ kind, text }`. The kinds are the whole
vocabulary:

| Kind | What it is |
| --- | --- |
| `warning` | something is wrong but work continues |
| `stop` | refuse the action |
| `feedback` | a message about what just happened |
| `context` | text added to what the model sees |
| `error` | the hook itself failed |

This is semantic, not visual. Codex decides how a `warning` looks; we cannot.
That is the model the pack format should copy.

**Transient status:** a hook handler takes a `statusMessage` shown while it
runs. It is the nearest thing Codex has to a status line, and it lasts only as
long as the hook.

**Context injection:** a `command` handler's `additionalContext` spills to disk
past about 2,500 tokens, configurable per hook with `additionalContextLimit`.

**Administration:** `allow_managed_hooks_only = true` in `requirements.toml`
makes an organization ignore user, project and session hooks. Worth knowing
before we tell anyone to install hooks.

## Copilot CLI

More surfaces than its README suggests, all found in the changelog.

**Hooks:** `sessionStart`, `userPromptSubmitted`, `preToolUse`, `postToolUse`,
`postToolUseFailure`, `notification`, `permission_prompt`. The payload carries
`hook_event_name` and `stop_hook_active`. `COPILOT_HOOK_DEPTH` guards
recursion.

**Context injection:** confirmed — context from several `userPromptSubmitted`
hooks reaches the model, not only the last one.

**Custom status line:** `/statusline`, written by a command whose output is
rendered with terminal colors. The payload includes `displayed_context_limit`.
This is the one surface Copilot has that Codex does not.

**Plugins and marketplaces:** a plugin system with team and organization
marketplaces, `${COPILOT_PLUGIN_ROOT}`, and plugin-supplied hooks and MCP
servers. One plugin can ship hooks and an MCP server together.

**Administration:** `allowManagedHooksOnly`, `disableAllHooks`.

**Its own UI, which we cannot extend:** footer, goal panel, tab bar, Sessions
sidebar, `/usage` activity graph, `/diff`, `/subagents`. These exist, and none
of them take our content.

## Session facts in saved sessions

Collection reads host facts from saved sessions for local checks: hook
runs, permission modes or approval policies, plan state, worktree state,
approvals and interruptions. The `isolated_run` check reads the permission
mode and worktree facts; no other check reads facts yet. Each
collected session keeps them in `facts`, apart from its transcript events.
Facts never reach work records, review chunks or model prompts.

A fact comes only from an explicit host field or an unambiguous harness
record. A missing fact means unknown, not "did not happen". Configuration
does not prove that a hook ran. A tool that succeeded does not prove an
approval. Text in the conversation that looks like a marker is ignored.

The records below were checked against saved sessions from Claude Code,
Codex and Copilot CLI on one machine, and against the Codex rollout policy
(`codex-rs/rollout/src/policy.rs` in `openai/codex`).

| Fact | Claude Code | Codex | Copilot CLI |
| --- | --- | --- | --- |
| Hook run | `attachment` of type `hook_success`, `hook_additional_context`, `hook_non_blocking_error` or `hook_blocking_error`, with `hookEvent`, `hookName` and `toolUseID`; stop hooks from `system`/`stop_hook_summary` | not saved | `hook.start` and `hook.end`, linked by `hookInvocationId`, with `hookType` and `success` |
| Permission mode or policy | `permissionMode` on a `user` record | `approval_policy` on `turn_context` and `thread_settings_applied` | `permissionMode` on `permission.requested` |
| Plan state | `permissionMode` = `plan` (not seen in saved sessions) | `collaboration_mode.mode` = `plan` | `agentMode` = `plan` on `permission.requested` (only `interactive` seen) |
| Worktree state | `attachment` of type `environment`, `snapshot.isWorktree` | not saved | not saved |
| Approval request | not saved | not saved | `permission.requested`, with `requestId` and `toolCallId` |
| Approval decision | `permissionDecision` (`decision`, `source`) and `toolDenialKind` on a tool result | not saved | `permission.completed`, `result.kind` |
| Interruption | a `user` record with no origin whose first content block is `[Request interrupted by user]` or `[Request interrupted by user for tool use]` | `turn_aborted` with `reason` = `interrupted` | `abort`, `reason` |

**What a fact keeps.** The source line, its timestamp, and the turn ID or
call ID when the host gives one. A hook run keeps its trigger, the host's
hook name, the tool and the outcome. It never keeps the hook's command,
input or output.

**Actors.** A Claude Code decision with a `user_` source or a
`user-rejected` denial is human. A `config` or `hook` source, a permission
rule or the auto mode classifier is policy. Copilot `approved` does not say
who approved, so its actor is unknown; saved approvals arrive in 5 ms, too
fast for a person. A Codex `turn_aborted` does not say who interrupted, so
its actor is unknown. A Claude Code tool result with `toolDenialKind` =
`interrupted` gives no fact, because the interruption text record that
follows it already gives one. The existing `rejected` flag on a
tool result event stays as it was. A tool error with no permission field is
not an approval fact.

**Hook pairing.** Claude Code writes one record per finished hook, so no
pairing is needed. A stop hook writes a summary and, when it has output, an
attachment too. Runs are counted from the summary only. Copilot writes a start
and a finish. Collection links them by `hookInvocationId` and counts the pair
once. A start with no finish is a confirmed run with an unknown outcome.

**Collection.** A fact counts only if its timestamp is inside the window
and its session is included. A fact with no timestamp never counts, so Claude
Code's `permission-mode` records, which have none, are not read. A mode set
before the window stays unknown until a record inside the window states it.
In each session, a mode, plan state or worktree state is kept only when it
differs from the last one kept. A worktree fact keeps only yes or no, not the
directory. The history records the worktree state once, at session start,
so for a session that started before the window the last worktree fact from
before it is kept with the first fact in the window. Claude Code's
`worktree-state` record has no timestamp, so it is not read. A record that a resumed or forked session replays counts once: Claude Code facts
are named by record `uuid`, Copilot facts by event `id`, and Codex facts by
their content and timestamp.

**Gaps.**

- Codex does not save hook runs or approval prompts. Its rollout policy
  lists `HookStarted`, `HookCompleted`, `ExecApprovalRequest`,
  `ApplyPatchApprovalRequest` and `RequestPermissions` as transient.
- Claude Code saves no approval request apart from its decision.
- Claude Code plan mode, and Copilot `plan` and denied results, follow the
  hosts' own value names but were not seen in saved sessions.
- A Claude Code stop hook summary does not name `Stop` or `SubagentStop`.
  Its runs are recorded with the trigger `Stop`. A single hook with output
  is `blocked` if it stopped the turn, else `error`. When a summary lists
  several hooks and some output, only hooks that the summary marks as
  failed get an outcome.

## What this means for the renderer

Three hosts, three capability sets, one result. The slots a pack writes map
like this:

| Slot | Claude Code | Codex | Copilot CLI |
| --- | --- | --- | --- |
| report | pane | stdout of a run | stdout of a run |
| next_step | pane and status | `feedback` entry | status line |
| detail | pane | stdout | stdout |
| interrupt | `AbovePrompt` band | `warning` entry | status line |
| status | per-turn status row | `statusMessage` | custom status line |
| actions | buttons with hotkeys | dropped | dropped |
| fix_prompt | `$.prompt.fill` | printed for the person to copy | printed |

Outside the hosts, `dram recommendations` can also send a `fix_prompt` to any
of the three: its browser starts the agent in the terminal with the prompt as
its first message (see `recommendations.md`).

Two rules follow, and they are the whole of the interface:

1. **A pack names a purpose, never a surface.** `band` is a Claude Code word.
   `interrupt` is not.
2. **A renderer drops a slot it cannot draw. It never degrades one slot into
   another.** Without this, a Claude Code band becomes stdout noise in Codex,
   and the person who gets the worst rendering also gets the most of it.

The `actions` row is the clearest case. Claude Code has buttons; the other two
have nothing. Dropping the row is right. Printing "press 1 to fix" into a host
with no key handler is not.

## Consequences for the pack format

Four field names in `docs/pack-schema.md` currently name a Claude Code surface
and should be renamed before any pack is published:

| Today | Names | Should be |
| --- | --- | --- |
| `copy.band` | the band above the prompt | `copy.interrupt` |
| `pack.plugin.pane_section` | the pane | `pack.section` |
| `pack.plugin.accent` | plugin theming | `pack.accent`, a hint any host may ignore |
| `pack.plugin.announcement` | the plugin | `pack.announcement` |

## Worktree and instruction files: what each transcript records

Evidence for `session_facts` (TRK-1926). Each row names the record a
transcript writes, or a gap. A gap leaves that field `unknown`. Checked
against Claude Code 2.1.345, Codex CLI rollouts with `cli_version` from
December 2026 and Copilot `events.jsonl` with `producer: copilot-agent`.

| Field | Claude Code | Codex | Copilot |
| --- | --- | --- | --- |
| Linked worktree | `attachment.type: environment`, `snapshot.isWorktree` | gap | gap |
| Runtime (host or container) | gap | gap | gap |
| Trigger (schedule, CI, script) | gap | gap | gap |
| Instruction file loaded | `attachment.type: instructions`, `files[].path`, except `type: AutoMem`; `attachment.type: nested_memory`, `path` | a user message content item that starts `# AGENTS.md instructions for <dir>` and holds `<INSTRUCTIONS>`; see below for the files | gap |
| Instruction file read | `Read` call with `file_path`, matched `tool_result`; `Bash` call `cat <absolute path>` | `shell` or `exec_command` function call `cat <absolute path>`, matched output with exit code 0: the first exit code line, or else the last `exit_code` field; a `custom_tool_call` named `exec` runs a script, which is not accepted | `view` call with `path`, matched `tool.execution_complete` with `success: true`; `bash` call `cat <absolute path>` |

Synthetic examples, one per signal:

```json
{"type":"attachment","attachment":{"type":"environment","snapshot":{"workingDirectory":"/w/repo-wt","isWorktree":true,"isGitRepo":true}}}
{"type":"attachment","attachment":{"type":"instructions","files":[{"path":"/w/repo/CLAUDE.md","type":"Project","content":"…"}]}}
{"type":"attachment","attachment":{"type":"nested_memory","path":"/w/repo/pkg/CLAUDE.md"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /w/repo\n\n<INSTRUCTIONS>…"}]}}
{"type":"tool.execution_start","data":{"toolName":"view","toolCallId":"c1","arguments":{"path":"/w/repo/AGENTS.md"}}}
```

What the gaps mean:

- `isWorktree` is absent from Claude Code transcripts older than the
  `environment` attachment, so those stay `unknown`. Codex `session_meta`
  records `cwd` and `git` (branch, commit, remote) but no worktree flag.
  Copilot `session.start` records `cwd` and `gitRoot`; a `cwd` other than
  `gitRoot` is a subdirectory, not a worktree.
- No transcript records a container. Claude Code's `platform` and
  `osVersion` say `linux` on a Linux host too.
- No transcript records a schedule or a CI job. Claude Code's `entrypoint`
  (`cli`, `sdk-cli`, `claude-desktop`), `turnOrigin` (`human`, `sdk`, `peer`)
  and Codex `source` (`cli`, `exec`, `vscode`, `subagent`) say headless or
  SDK, not what launched the session. So `session_facts` records neither a
  runtime nor a trigger.
- The Codex heading names the session's directory, not the files. The body
  joins `$CODEX_HOME/AGENTS.md` and the project files with
  `--- project-doc ---`. So the parser reads each `AGENTS.override.md` and
  `AGENTS.md` from `<dir>` up to `/`, and in `$CODEX_HOME` (default
  `~/.codex`). A file counts as loaded when its text now is a whole part of
  the body. A file that was changed or deleted after the session is missed.
- Claude Code auto-memory (`type: AutoMem`, `MEMORY.md`) is not counted. It
  is the harness's own notes, and its folder name holds the full working
  directory, account name included.
- Codex records a read by its `call_id`. A fork copies its parent's calls
  with new timestamps, so a line hash would credit the read to the fork.
- Copilot writes no record when it loads an instruction file. Its
  `skill.invoked` names a skill, not an instruction file.

## Open

- Whether Codex or Copilot can fill the prompt box. Neither is in a source we
  could read. If neither can, `fix_prompt` is printed rather than placed, and
  the copy has to read well either way.
- Whether Claude Code can inject context the way the other two can, which
  decides whether a pack can ever add to what the model sees.
- What a Copilot status line command is actually given, beyond
  `displayed_context_limit`.
- Whether Copilot's `notification` hook is a surface we can write to, or only
  an event we can read.
- Which Copilot product our `internal/sessions/copilot.go` reads. It parses
  `events.jsonl` under `COPILOT_HOME`; whether that is this CLI or another
  Copilot surface has not been confirmed here.
