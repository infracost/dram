# Getting started

This guide builds `dram` from source. To install a release instead, follow
the [installation guide](https://www.infracost.io/docs/dram/).

You need:

- The Go version in `go.mod`.
- The Claude Code, Codex or Copilot CLI, with some history on this machine.
- `$(go env GOPATH)/bin` on your PATH. `make install` links `dram` there.
- Read access to `github.com/infracost/cliux`, a private Go module, and
  `go env -w GOPRIVATE=github.com/infracost/*`.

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

   `make install` links `dram` on your PATH to `bin/dram` in the clone, which
   is how setup finds the plugin there. Keep the clone where it is.

3. Run setup. Read [Privacy](../README.md#privacy) before you start.

   ```sh
   dram setup
   ```

   Setup finds your agents and their sessions and shows what it will do: which
   sessions it reviews, that it adds the plugin to Claude Code, that it reviews
   new sessions every 6 hours, and what telemetry it sends. Press Enter to go
   ahead, or `c` to change any of it. Setup then adds the plugin from your
   clone, turns on the background run and starts the first one.

4. Restart Claude Code, then type `/dram`. While the first review runs, the
   summary says so. The plugin runs the `dram` on your PATH. It needs Claude
   Code v2.1.286 or later.

   If setup couldn't add the plugin, add it yourself:

   ```sh
   claude plugin marketplace add ~/code/dram
   claude plugin install dram@dram
   ```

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

Runs use your agent's quota. The default budget is $100 over 30 days. See
[Background runs and budget](../README.md#background-runs-and-budget).

## Update to the latest `main`

1. Pull and install:

   ```sh
   cd ~/code/dram
   git pull origin main
   make install GOPATH=$(go env GOPATH)
   ```

2. Run setup again and press Enter to keep your choices:

   ```sh
   dram setup
   ```

   That refreshes the two copies the update doesn't reach: the one the
   background run uses, at `~/.local/bin/dram`, and the plugin Claude Code
   cached. Restart Claude Code afterward.

   A build from source always has plugin version 0.1.0, so Claude Code can
   keep its cached copy. If `/dram` still shows the old plugin, remove it and
   run setup again:

   ```sh
   claude plugin uninstall dram@dram
   dram setup
   ```

## If something fails

Run `dram doctor`. It checks agents, logs, git, the schedule and the last run.
Open a [GitHub issue](https://github.com/infracost/dram/issues) with the
`dram doctor` output.
