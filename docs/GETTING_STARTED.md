# Getting started

This guide builds `dram` from source. To install a release instead, follow
the [installation guide](https://www.infracost.io/docs/dram/).

You need:

- The Go version in `go.mod`.
- The Claude Code, Codex or Copilot CLI, with some history on this machine.
- `$(go env GOPATH)/bin` on your PATH. `make install` copies `dram` there.

## Install

1. Clone the repository:

   ```sh
   git clone https://github.com/infracost/dram.git ~/code/dram
   cd ~/code/dram
   ```

2. Build and install `dram`:

   ```sh
   make install GOPATH=$(go env GOPATH)
   dram --version
   ```

3. Run setup. Read [Privacy](../README.md#privacy) before you start.

   ```sh
   dram setup
   ```

   Setup finds your agents and their logs, and tests each account. It asks
   which git orgs count as work, asks about telemetry and offers a background
   run. `dram setup --yes` takes the defaults, which turn the background run on.

4. Install the Claude Code plugin from your clone:

   ```sh
   claude plugin marketplace add ~/code/dram
   claude plugin install dram@dram
   ```

   Restart Claude Code, then type `/dram` to open the summary. The plugin runs
   the `dram` on your PATH. It needs Claude Code v2.1.286 or later.

   A build from a clone is not part of a release, so `dram plugin install`
   stops and prints these 2 commands. From a release, `dram plugin install`
   does both steps.

## The background run starts at once

When setup turns on the background run, the first run starts immediately. It
reviews your history, then refreshes recommendations. The refresh calls your
agent's model once per account and can take several minutes.

While that run works, `dram run` and `dram recommendations refresh` stop with
"another AI run is running for this state directory". Wait until the service
log has a line that starts with `recommendations:`:

```sh
tail -f ~/Library/Application\ Support/infracost/dram/service/service.log   # macOS
tail -f ~/.config/infracost/dram/service/service.log                        # Linux
```

Then run `dram recommendations`. You do not have to refresh again.

## Use

```sh
dram recommendations        # changes worth making; show N has the sessions behind one
dram run --preview          # what a run would read and cost; no model call
dram doctor                 # check agents, logs, git, schedule and last run
```

Runs use your agent's quota. The default budget is $20 over 30 days. See
[Background runs and budget](../README.md#background-runs-and-budget).

## Update to the latest `main`

1. Pull and install:

   ```sh
   cd ~/code/dram
   git pull origin main
   make install GOPATH=$(go env GOPATH)
   ```

2. Refresh the copy that the background run uses:

   ```sh
   dram schedule on
   ```

   The background run uses its own copy at `~/.local/bin/dram`. Only
   `dram setup` and `dram schedule on` replace that copy, so skip this step
   and the background run keeps the old version.

3. Reinstall the plugin, then restart Claude Code:

   ```sh
   claude plugin marketplace update dram
   claude plugin uninstall dram@dram
   claude plugin install dram@dram
   ```

   Claude Code caches the plugin by its version. A build from `main` always
   has version `0.1.0`, so `claude plugin update` can keep the old copy.

## If something fails

Run `dram doctor`. It checks agents, logs, git, the schedule and the last run.
Open a [GitHub issue](https://github.com/infracost/dram/issues) with the
`dram doctor` output.
