# Dram

**A linter for _how you use_ AI**. Inspect your coding sessions for recurring
mistakes, inefficient workflows and missing agent instructions. Get actionable
fixes.

Most of what slows an agent down shows up again and again in your history: the
same correction typed every week, a repo with no instructions, a workflow you
run by hand, a large model on small jobs, a run with every permission
bypassed. Dram finds these patterns and turns each one into a change you can
make in a minute.

What Dram looks for comes in [packs](#packs): sets of practices you can read.
Dram has its own built in, and you can add more from anyone who publishes one,
or write your own. For example, to add the `glenngillen/core` pack:

```sh
dram pack registry add glenngillen/dram-packs
dram pack install glenngillen/core --trust
```

![dram setup, then in Claude Code: open a recommendation, press fix, and Claude makes the change](docs/recording/dram.gif)

## What you get

- **Specific changes.** Each recommendation is a concrete edit: a line
  for your repo's instructions, a skill, a script, a hook, a setting or a
  different model. It comes with a prompt your agent can run to make the change.
- **Evidence.** Each recommendation links to the sessions or commits behind it,
  so you can check the reasoning before you act.
- **An estimate of the savings.** Dram estimates what each change might save per
  month from your own history. If there is no basis for a figure, or the figure
  is too small to matter, it shows `-`.
- **Confirmation.** Later reviews check whether the problem shows up less. If it
  does, the change is confirmed. If not, the recommendation reopens.
- **Spend and budget in Claude Code.** The plugin shows this month's spend and
  your context size after each answer, and it warns you before you pass a
  budget.

Your sessions stay on your machine. When a check needs a model, Dram calls it
through your own agent CLI and login. We never receive your sessions.

## Get started

You can let Claude Code set Dram up for you, or follow the steps yourself. Both
work on macOS and Linux. For Windows and other ways to install, see
[Other ways to install](#other-ways-to-install).

### Let Claude Code set it up

Paste this prompt into Claude Code:

```text
Install Dram (https://github.com/infracost/dram) and set it up for me. Run each
step yourself, and tell me what happened before you go on.

1. Install it: curl -fsSL https://releases.infracost.io/dram/install.sh | sh
   It installs dram in ~/.local/bin. If that folder isn't on my PATH, use
   ~/.local/bin/dram for every dram command below.
2. Run `dram doctor` and show me which agents and how many sessions Dram found.
   Setup lets Dram read all of that history, so ask me to confirm before you
   go on.
3. Add the glenngillen/core pack:
   dram pack registry add glenngillen/dram-packs
   dram pack install glenngillen/core --trust
   Tell me that the pack isn't on Dram's allow-list, so Dram marks it as
   unverified.
4. Run `dram setup --yes`. It turns on a review every 6 hours.
5. Add the Dram plugin to Claude Code:
   claude plugin marketplace add ~/.local/share/dram
   claude plugin install dram@dram --scope user
   Then ask me to type /reload-plugins.
6. Run `dram recommendations refresh`. It can take several minutes. If it says
   another run is running, wait a minute and try again.
7. Run `dram recs --plain`. Walk me through the top recommendation: the
   problem, the change, and the sessions behind it. If I want to make the
   change, get its prompt with `dram recs fix ID` and carry it out. Show me
   each edit before you save it.
```

Claude can't load the plugin into a session that is already open, so it asks
you to type `/reload-plugins`. After that, `/dram` shows your recommendations.

### Set it up yourself

#### 1. Install Dram

```sh
curl -fsSL https://releases.infracost.io/dram/install.sh | sh
```

The script installs `dram` in `~/.local/bin`. If that folder isn't on your
`PATH`, the script says so. Add the folder to your `PATH`, or run
`~/.local/bin/dram` in the steps below.

#### 2. Set up

The install script starts `dram setup` for you. If it didn't, run it yourself:

```sh
dram setup
```

Setup lists the agents it found and the number of sessions for each, and
selects them all. If an agent has more than one profile, such as a work login and
a personal login, you choose which ones to include. Press Enter, and setup
installs the Claude Code plugin, turns on a review every 6 hours and starts
your first review in the background. The first review takes a few minutes.

#### 3. Add the glenngillen/core pack

```sh
dram pack registry add glenngillen/dram-packs
dram pack install glenngillen/core --trust
```

The pack isn't on Dram's allow-list, so the install needs `--trust`. Dram labels
its recommendations as coming from an unverified pack.

Wait for the first review to finish. Claude Code shows "recommendations ready"
under its next answer. Then ask the pack for its recommendations:

```sh
dram recommendations refresh
```

The refresh makes one call to your agent's model for each pattern in the pack
and each agent account, so it can take several minutes. If it says another run
is running, the first review hasn't finished yet. Try again in a minute.

#### 4. Act on a recommendation

In Claude Code, run:

```text
/dram
```

Open the Recommendations tab and pick a recommendation. The card shows the
problem, the change, and what the change might save. Press **fix** to put the
prompt that makes the change in your prompt box. Read it, then send it.
Recommendations from your Codex and Copilot sessions appear here too.

In a terminal, browse your recommendations with `dram recs`, and print a
recommendation's prompt with `dram recs fix ID`. The ID is shown at the bottom
of each card. In the browser, `f` sends the prompt to your agent, but only for
recommendations from built-in packs.

Later reviews check whether the problem shows up less. If it does, Dram
confirms the change worked.

### Other ways to install

**Go** (the executable only, without the Claude Code plugin):

```sh
go install github.com/infracost/dram/cmd/dram@latest
```

**Release archive** (macOS, Linux and Windows). Download the archive for your
platform from the URLs and checksums listed in
[downloads.json](https://releases.infracost.io/dram/downloads.json). Unpack it
somewhere permanent, then run `plugin/bin/dram setup` from that folder.

You don't need an account to use Dram. To build from source, see
[docs/GETTING_STARTED.md](docs/GETTING_STARTED.md). Dram is not yet signed or
notarized for macOS.

## How it works

1. Dram reads the session files on disk for the agents and profiles you select
   during setup, along with local git history.
2. It runs packs of checks, called practices, over your recent sessions. Rule
   checks run locally and cost nothing. Model-backed checks go through your own
   agent CLI and count against Dram's budget.
3. It records a recommendation for each case it finds. The recommendation names
   the practice and cites the sessions behind it.

Dram reviews your sessions every 6 hours while your machine is awake. Run
`dram schedule off` to stop the reviews.

## Supported agents

| Agent       | Sessions reviewed | In-session plugin |
| ----------- | ----------------- | ----------------- |
| Claude Code | Yes               | Yes               |
| Codex       | Yes               | Not yet           |
| Copilot     | Yes               | Not yet           |

## Commands

| Command                      | What it does                                                                                                                                                                                            |
| ---------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `dram setup`                 | Choose which agents and profiles to review, and turn background reviews and telemetry on or off. Run it again to change what you chose.                                                                 |
| `dram run`                   | Review your sessions now. At most once a day, a run also refreshes recommendations, which can call your agent's model. `--preview` shows what would run without running it. `--no-save` calls no model. |
| `dram recommendations`       | List recommendations. `show N` shows one in full, `fix ID` prints its prompt, and `dismiss ID` hides it. `refresh` looks for new ones now. `recs` is a short form of this command.                      |
| `dram report`                | Show the report the last run saved. This command makes no model calls.                                                                                                                                  |
| `dram schedule on\|off`      | Install or remove the background review. With no argument, it shows the current schedule.                                                                                                               |
| `dram config list\|get\|set` | Read and change settings. See [Configuration](#configuration).                                                                                                                                          |
| `dram pack ...`              | Add, install and trust packs. See [Packs](#packs).                                                                                                                                                      |
| `dram doctor`                | Check agents, logs, git, the schedule and the last run.                                                                                                                                                 |
| `dram login\|logout`         | Log in to Cloud.                                                                                                                                                                                        |

Only `setup`, `run`, `recommendations refresh` and `schedule` spend quota or
change your system. To see the flags for a command, run
`dram <command> --help`. More detail is in
[docs/recommendations.md](docs/recommendations.md).

## Configuration

Dram works without any configuration. All runs share one budget for model
calls. By default, the budget is $100 over a rolling 30 days, priced at API
rates. When the budget runs out, runs reuse earlier reviews.

| Key                             | Meaning                                                                                                                            |
| ------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------- |
| `budget.usd_30d`                | What Dram's model calls may cost over 30 days, at API rates. Default `100`. `0` turns off new model reviews.                       |
| `budget.agent_headroom_percent` | Dram skips an agent whose plan usage is at or above this percent. Default `80`.                                                    |
| `budget.added_percent`          | The share of the budget that packs you added may spend. Built-in packs don't count toward it. Default `25`. `100` removes the cap. |

```sh
dram config set budget.usd_30d 50
```

Spend figures are notional. Dram prices each model call at public API rates so
you can see what reviews use. Your actual bill comes from your agent provider
under your own plan. To set the Claude Code plugin's monthly budget, warnings
and hints, use `/config` in Claude Code. The options are listed in the
[plugin README](plugin/README.md).
[docs/background-runs.md](docs/background-runs.md) covers the schedule, the
budget and how refreshes are paced.

## Packs

A pack is a set of practices: the prompt text and rules that Dram runs over
your sessions. You can read everything a practice checks. Dram has built-in
packs. You can also add packs from other repositories or from a
local directory. For example, to add the `glenngillen/core` pack from
[glenngillen/dram-packs](https://github.com/glenngillen/dram-packs):

```sh
dram pack registry add glenngillen/dram-packs
dram pack install glenngillen/core --trust
```

`--trust` is needed because the pack isn't from the core Dram team/repo; see [Trust](#trust).

### Trust

Packs contain prompt text that Dram sends to a model, so Dram checks where a
pack came from before it loads the pack:

- Built-in packs, local directories and repositories that an admin allows load
  normally.
- Packs from any other repository are **unverified**. They don't run until you
  opt in with `dram pack trust <id>`, or install them with `--trust`.
- Unverified packs can't use the `infracost/` ID scope, so they can't replace a
  built-in pack.
- Dram treats a pack pinned to a commit hash as unverified, even if it comes from
  an allowed repository. Pin a branch or tag instead.

A project can pin packs in `.dram/packs.yaml`. That file only requests packs. A
cloned repository can't vouch for its own prompts, so Dram stores trust on your
machine and never in the project.

To write a pack, see [docs/pack-schema.md](docs/pack-schema.md) and the built-in
packs in [`packs/`](packs/).

## Privacy and data

- **What Dram reads:** session files for the agents and profiles you select, and
  local git history. If you select a profile, Dram can read every session stored
  on this machine for that profile, including sessions from earlier logins.
- **What leaves your machine:** model-backed practices send parts of your
  sessions and agent setup to your agent's model through your own agent CLI and
  login. We don't receive them. Rule-only checks, `dram report` and
  `dram run --no-save` make no model calls.
- **Telemetry:** Dram sends usage events to us. It never sends prompts or code.
- Telemetry is on by default. You can turn it off
  in setup, with `dram config set telemetry off`, or by setting
  `DRAM_TELEMETRY=off` or `DO_NOT_TRACK=1`.

[PRIVACY.md](PRIVACY.md) lists what each event contains, and explains how to
keep personal sessions out of reviews. Use Dram only on a machine whose history
you're allowed to review.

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

[Apache 2.0](LICENSE). Dram is made by Infracost.
