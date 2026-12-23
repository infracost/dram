# Privacy

Dram reads your agent history on this machine. It sends session chunks to
your own agent's model and sends telemetry to Infracost. This page says what
each of these covers and how to limit it.

## What dram reads

- Your agent history on this machine: Claude Code (`~/.claude`), Codex
  (`~/.codex`) and Copilot (`~/.copilot`), or the locations that `setup`
  saved.
- Local git, to see which commits were kept.

## What dram keeps on this machine

Saved runs, and a setup history for the last 30 days. The setup history
records, for each agent, account and project, which pack mechanisms (such as
a deny rule or a hook) passed when a run read them. It stores hashes and
dates, not paths, commands, rules or file contents. A hash of a known path or
rule can still be guessed. It never leaves this machine. The file is
`setup-history.json` in dram's state folder. You can delete it at any time;
the next saved run starts it again.

## What goes to the model

Chunks of your sessions go through your own agent CLI with your own login.
Infracost does not see them, and runs use your agent's quota.

## What goes to Infracost

Telemetry is on by default, from the first `dram` command, unless you turn it
off. See [Turn telemetry off](#turn-telemetry-off).

Events say what happened:

- setup finished or stopped
- a review ran, and what it cost to run
- a report or the recommendations were viewed
- a recommendation was found, fixed or dismissed, or a fix was confirmed
- the plugin's hint was shown
- the schedule or telemetry was turned off
- packs changed

Events carry counts, ranges and categories:

- a run's tokens and API-price cost, by agent
- how often a fixed problem was still seen
- how long since your first setup
- which tool asked: the CLI or the plugin
- how dram was installed, and where you found it
- whether the schedule and the plugin are on
- how many packs are added
- the id and version of each pack that a run used or a recommendation came
  from, as the pack names itself

A recommendation's events share an id. The id is a one-way hash, salted with
a secret that stays on your machine.

Telemetry never includes prompts, code, paths, what you spend or the text of
a recommendation.

Dram events are grouped with the Infracost CLI and LSP on this machine by a
shared install ID. If you’re logged in through the Infracost CLI, that ID may
allow Infracost to associate Dram events with your account. If no usable
shared ID exists, Dram uses its own install ID.

### Turn telemetry off

Use one of these:

- Run `dram config set telemetry off`.
- Set `DO_NOT_TRACK=1`.

`DO_NOT_TRACK` covers commands run in a shell that has it. Background runs
get it only if it is set when `dram setup` or `dram schedule on` turns them on
(macOS and Linux).

## Work and personal sessions

The `work.*` settings say which sessions are personal:

- `work.orgs` lists the git orgs that count as work.
- `work.exclude_paths` lists folders that never count as work.

Personal sessions count toward cost, but dram never reviews them.
`exclude_sessions` leaves out single sessions by ID, and
`run --workspace PATH` reads one directory only.

Dram reviews nothing beyond what you chose. `dram doctor` shows how many
sessions your settings leave out.
