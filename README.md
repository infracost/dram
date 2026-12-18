# Dram

`dram` reviews your local AI coding agent history and recommends changes that
make your AI use faster or cheaper. It is a standalone executable, and it does
not depend on or change an installed `infracost`.

![dram recommendations lists 4 changes and shows each one in full](docs/recording/recommendations.gif)

<sub>Sample data.</sub>

## Install

Choose 1 of these options, then run `dram setup`.

**Homebrew** (macOS and Linux):

```sh
brew install infracost/tap/dram
```

**Install script** (macOS and Linux). This downloads and runs
[`scripts/install.sh`](scripts/install.sh) from the latest release:

```sh
curl -fsSL https://releases.infracost.io/dram/install.sh | sh
```

To run the script from a clone of this repository:

```sh
sh scripts/install.sh
```

Both commands install the latest release bundle, not a build of your clone.
In a terminal, the script starts `dram setup` for you.

**Go** (the executable only, without the Claude Code plugin):

```sh
go install github.com/infracost/dram/cmd/dram@latest
```

- Platform downloads, checksums and plugin setup: the
  [installation guide](https://www.infracost.io/docs/dram/).
- Build from source: [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md).
- The release bundle has the executable at `plugin/bin/dram`.
- Dram does not yet have macOS Developer ID signing or notarization. Runtime
  support on other platforms is not verified.

## Use

```sh
dram setup                  # set up Dram, or see and change what you chose
dram run                    # build a new report now (reads logs, calls a model)
dram recommendations        # changes worth making; show N has the sessions behind one
dram schedule on|off        # install or remove the background run; no argument shows it
dram config list|get|set    # read and change settings
dram doctor                 # check agents, logs, git, schedule and last run
dram login|logout           # log in to Infracost Cloud; shared with the infracost CLI
```

Only `setup`, `run`, `recommendations refresh` and `schedule` spend quota or
change the system. `login` and `logout` also write the shared Infracost token.

- `run --preview` shows what would run first.
- `run` checks your logs against the installed packs. Then, at most once a
  day, it refreshes recommendations, which can call your agent's model.
- `run --no-save` calls no model.

Use your own agents, and only on a machine whose history you may review.

## Privacy

Dram reads your agent history and local git on this machine. Session chunks go
to your agent's model through your own agent CLI, not to Infracost. Telemetry
goes to Infracost and is on by default. It never includes prompts, code, paths
or what you spend. Turn it off with `dram config set telemetry off` or
`DO_NOT_TRACK=1`.

[PRIVACY.md](PRIVACY.md) lists what each event holds, and how to keep personal
sessions out of reviews.

## How a review works

A model reviews chunks of your sessions for direction, oversight, steering and
leverage, and records a recommendation per case. Local evidence supports the
review: token usage, recurring workflows, and whether your commits were merged
and kept. Every recommendation cites the sessions or commits behind it.

## Recommendations

`dram recommendations refresh` reads your last 2 weeks and what your agents
have set up. It asks each account's agent once for changes that make your AI
use faster or cheaper: an instruction, a skill, a script, a hook, a setting or
a model.

- Code checks each change against your history and calculates what it might
  save. A figure with no basis, or too small to matter, shows as `-`.
- An account whose history and setup have not changed is not asked again.
- Background runs refresh at most once a day, in the time they have left.
- Later refreshes confirm a fix when its problem shows up less.

```sh
dram recommendations                 # the list; --all adds fixed and dismissed
dram recommendations show NUMBER|ID  # one in full: the sessions behind it and the prompt that fixes it
dram recommendations fix ID          # print that prompt and mark it in progress
dram recommendations dismiss ID      # or done, or restore
dram recommendations refresh         # find new ones
```

Details: [docs/recommendations.md](docs/recommendations.md).

## Background runs and budget

`setup` turns on a background run every 6 hours. All runs share one budget,
`budget.usd_30d`: $100 over a rolling 30 days by default, priced at API rates.
When the budget is used up, runs reuse earlier reviews.

[docs/background-runs.md](docs/background-runs.md) covers the schedule, the
budget and how refreshes are paced.

## Claude Code plugin

[`plugin/`](plugin/README.md) shows your budget, context and a summary of your
spend and practices while you work. It reads them through the `dram`
executable. Every release archive holds both, with a marketplace that lists
the plugin, so 1 folder installs them for 1 developer or for a whole
organization through managed settings. `dram setup` adds the plugin to Claude
Code, and updates it when you run setup again after an upgrade.

## Develop

```sh
go test ./...
make build
bin/dram --help
```

- Use the Go version in `go.mod`. Git ignores build output under `dist/`.
- The terminal UI comes from `github.com/infracost/cliux`. See
  [docs/terminal-design.md](docs/terminal-design.md).
- Maintainers release with the steps in [docs/releasing.md](docs/releasing.md).

## Security

To report a vulnerability, follow [SECURITY.md](SECURITY.md).

## License

[Apache 2.0](LICENSE)
