# Dram

`dram` is a standalone executable that reviews your local AI coding agent
history and recommends changes that make your AI use faster or cheaper. It
does not depend on or modify an installed `infracost`.

## Install

Homebrew (macOS and Linux):

```sh
brew install infracost/tap/dram
```

Install script (macOS and Linux):

```sh
curl -fsSL https://releases.infracost.io/dram/install.sh | sh
```

Go (the executable only, without the Claude Code plugin):

```sh
go install github.com/infracost/dram/cmd/dram@latest
```

Then run `dram setup`. For platform downloads, checksums and plugin setup,
see the [installation guide](https://www.infracost.io/docs/dram/). To build
from source, follow [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md).

## Use

Follow the [CLI and Claude Code plugin installation guide](https://www.infracost.io/docs/dram/)
for the install command, platform downloads, checksums and plugin setup.
The release bundle includes the executable at `plugin/bin/dram`.
The separate `infracost` CLI is unaffected. macOS Developer ID signing and
notarization are not yet provided. Other-platform runtime support is unverified.

```sh
dram setup                  # set up Dram, or see and change what you chose
dram run                    # build a new report now (reads logs, calls a model)
dram recommendations        # changes worth making; show N has the sessions behind one
dram schedule on|off        # install or remove the background run; no argument shows it
dram config list|get|set    # read and change settings
dram doctor                 # check agents, logs, git, schedule and last run
dram login|logout           # log in to Infracost Cloud; shared with the infracost CLI
```

Only `setup`, `run`, `recommendations refresh` and `schedule`
spend quota or change the system, apart from
`login` and `logout` writing the shared Infracost token. `run --preview` shows
what would run first. `run` checks your logs against the installed packs,
then, at most once a day, refreshes recommendations, which can call your
agent's model. `run --no-save` calls no model. Use your own agents, and only on a
machine whose history you may review.

## Privacy

**What's read.** Your agent history on this machine: Claude Code
(`~/.claude`), Codex (`~/.codex`) and Copilot (`~/.copilot`), or the locations
`setup` saved. Local git is read too, to see which commits were kept.

**What goes to the model.** Chunks of your sessions, sent through your own
agent CLI with your own login. Infracost doesn't see them, and runs use your
agent's quota.

**What goes to Infracost.** Telemetry, on by default. `setup` says so before
it changes anything, and lets you turn it off there. It says what happened:
setup finished or stopped, a review ran and what it cost to run, a report or
the recommendations were viewed, a recommendation was found, fixed or
dismissed, a fix was confirmed, the plugin's hint was shown, the schedule or
telemetry was turned off, or packs changed. Events carry counts, ranges and
categories: a run's tokens and API-price cost by agent, how often a fixed
problem was still seen, how long since your first setup, which tool asked
(the CLI or the plugin), how dram was installed and where you found it,
whether the schedule and the plugin are on, how many packs are added, and the
id and version of each pack a run used or a recommendation came from, as the
pack names itself. A recommendation's events share an id that is a one-way
hash, salted with a secret kept on your machine. It never includes prompts,
code, paths, what you spend or the text of a recommendation. Once you log in, it's linked to your Infracost login.
Turn it off by running `dram setup` again, with `dram config set telemetry
off`, or by setting `DO_NOT_TRACK=1`. The variable covers commands run in a
shell that has it. Background runs get it when it is set at the time `dram
setup` or `dram schedule on` turns them on (macOS and Linux).

**Work and personal.** The `work.*` settings say which sessions are personal:
`work.orgs` lists the git orgs that count as work, and `work.exclude_paths`
lists folders that never do. Personal sessions are counted in cost but never
reviewed. `exclude_sessions` leaves out single sessions by ID, and
`run --workspace PATH` reads one directory only.

Nothing is reviewed beyond what you chose. `doctor` shows how many sessions
your settings leave out.

## How a review works

A model reviews chunks of your sessions for direction, oversight, steering and
leverage, and records a recommendation per case. Local evidence backs the review up:
token usage, recurring workflows and whether your commits were merged and
kept. Every recommendation cites the sessions or commits behind it.

## Recommendations

`dram recommendations refresh` reads your last two weeks and what your
agents have set up, and asks each account's agent once for changes that would
make your AI use faster or cheaper: an instruction, a skill, a script, a hook,
a setting or a model. Code checks each one against your history and works
out what it might save; a figure with no basis, or too small to matter, reads
-. An account whose history and setup haven't changed isn't asked again, and
background runs refresh at most once a day, in whatever time they have left.
Later refreshes confirm a fix when its problem shows up less. See
[docs/recommendations.md](docs/recommendations.md).

```sh
dram recommendations                 # the list; --all adds fixed and dismissed
dram recommendations show NUMBER|ID  # one in full: the sessions behind it and the prompt that fixes it
dram recommendations fix ID          # print that prompt and mark it in progress
dram recommendations dismiss ID      # or done, or restore
dram recommendations refresh         # find new ones
```

## Background runs and budget

`setup` turns on a background run unless you switch it off there, and starts
the first one at once. `dram schedule on` turns it on too, and starts a run at
once only on macOS. It runs `dram run --scheduled` every `schedule.every`
(6 hours by default) through launchd, systemd or Task Scheduler, under your
own user. Each run reads new history, reviews what fits the budget, saves a
report and exits.

Reviews and recommendation refreshes cost money on your agent accounts, so
every run, background or not, shares one budget: `budget.usd_30d`, $100 over a
rolling 30 days by default, priced at API rates. On a subscription plan that
measures how much of the plan they use, not a bill. When the budget is used up, runs reuse earlier
reviews until older ones age out. Prices come from cost.dev, fetched at most
once a day and kept in the state directory; until a run has reached it once,
nothing is priced and no new reviews run.

The recommendation refresh a run starts is paced: it may spend 7 days' share
of the budget ($23.33 at the default) over any 7 days. When that can't cover
reading every session, it reads a sample, newest sessions first.
`dram recommendations refresh` is not paced, and `--estimate` shows what a
paced refresh would read and spend without calling a model.

```sh
dram config set budget.usd_30d 200  # raise the budget
dram schedule                        # is it on, and when it last ran
dram schedule off                    # stop background runs
```

`schedule off` removes the scheduled job and keeps your settings and reports.

## Claude Code plugin

[`plugin/`](plugin/README.md) is the Claude Code plugin that shows your budget,
context and a summary of your spend and practices while you work, reading them
through this executable. Every release archive holds both, with a marketplace
that lists the plugin, so one folder installs them for one developer or for a
whole organization through managed settings. `dram setup` adds it to Claude
Code for you, and run again after an upgrade it updates it. See
[its README](plugin/README.md).

## Develop

```sh
go test ./...
make build
bin/dram --help
```

Use the Go version in go.mod. Build output is ignored under dist/.
The terminal UI comes from `github.com/infracost/cliux`, a private module:
set `GOPRIVATE=github.com/infracost/*`. See
[docs/terminal-design.md](docs/terminal-design.md).
Maintainers release with the steps in [docs/releasing.md](docs/releasing.md).

## Security

To report a vulnerability, follow [SECURITY.md](SECURITY.md).

## License

[Apache 2.0](LICENSE)
