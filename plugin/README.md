# Dram for Claude Code

The Claude Code plugin that shows Dram while you work. It reads everything through the `dram` executable on the same machine. If telemetry is on, dram counts opening the summary or the Recommendations tab, a refresh, each fix, snooze, dismiss or restore, and whether a hint was shown, opened or hidden, marked as coming from the plugin rather than the CLI.

- **After each answer**, a status under the turn: your budget with what this turn added, then the context size, each part dim. Past the budget's threshold the budget part alone takes the warning color and a ⚠️. While the first review runs, the latest answer's status opens with "⏳ Dram is reviewing your sessions", dim like the rest; later reviews run without saying so. After the first review, the latest answer's status opens with "● 3 recommendations ready" in the accent color, counting every open recommendation. After that it names only ones you haven't seen listed, as "● 1 new recommendation", and a review that finds none says nothing. Every status ends with a Show button. It is dim and opens the summary as `/dram` does; while recommendations are waiting it takes the accent color and opens the Recommendations tab. The answer whose Show you pressed keeps its line as it was. Later answers go back to the plain status, and so do new sessions.
- **Above the prompt**, a band when the budget crosses its threshold. You can open the summary, snooze it to a later threshold, or dismiss it.
- **While a prompt runs**, a line above the prompt when the prompt looks related to one of your open recommendations: "Recommendation: … · related to this prompt". It stays until your next typed prompt; a task notification or another plugin's prompt leaves it. Show opens the Recommendations tab on its card, Snooze hides it for 7 days, and Hide clears the line. The check runs `dram recommendations match` in the background, so the prompt never waits for it. The check makes no model call, and the prompt goes to it on stdin only. Each recommendation hints at most once a session, Claude Code's own commands such as `/clear` clear the line but never hint, a prompt the budget holds clears it too, and the budget band takes precedence.
- **When your organization enforces the budget** and it's used up, a new prompt is held as a draft, and the band says who grants exceptions.
- **`/dram`**, or asking Claude how your budget is doing, opens a summary: the period and sessions your last run covered, the top recommendations, and this month's spend. The pane has a Summary tab and a Recommendations tab; clicking a recommendation on the Summary tab opens it in the Recommendations tab.

The **Recommendations** tab lists what `dram recommendations` suggests, from your last 14 days of sessions. Like the terminal browser, it lists every recommendation as a row with its status (◐ in progress, · open, ✓ fixed, ◷ snoozed in the warning color, a dim ⊘ dismissed), and the selected one's full card below. Filter buttons above the list pick which rows show, each with its count: ☐ todo (open and in progress), a green ✓ fixed, ◷ snoozed and ⊘ dismissed. Each time the pane opens, only todo is on, with the top row selected. An on filter draws with a bold label, as a primary button in the terminal and in the theme's accent in the desktop app; an off one is dim. A recommendation clicked on the Summary tab turns on the filter that lists it. Click a row to select it; the pane has no keys of its own, so a card's buttons are clicked too. A card names the pack that produced it in a dim line under its title, such as `pack infracost/recommend@0.1.0`: the ID and version `dram recommendations --all --json` gives for that item, so a carried-forward item can show an older version than the one installed. Without a version the line shows the ID alone, and without an ID there is no line. A card shows the problem, the change and its estimated savings per month ("-" where there's no basis for a figure, or it's too small), and a caution when a local or unverified pack proposed it. A card's buttons act on it: on an open one fix puts its prompt in your prompt box (asking before it replaces a draft) and marks it in progress, snooze hides it for 7 days and dismiss hides it, each saying which filter shows it again, and copy puts its prompt on the clipboard and marks nothing; on one in progress mark fixed closes it and cancel reopens it (a prompt you never sent, say); on a snoozed, fixed or dismissed one restore brings it back while the latest refresh still finds it. An open or in-progress card sits in a light gray border. A closed card is dimmed under its status ("✓ fixed 2d ago", "◷ snoozed, back in 3d", "⊘ dismissed"), a fixed one in a green border, a snoozed one in the warning color, a dismissed one in gray. Later refreshes confirm a fix in progress, or reopen it. ↻ runs `dram recommendations refresh`, which makes a model call per account that is charged to your AI budget, and can take several minutes. The plugin only draws what the CLI prints.

The budget is the monthly budget when one is set, measured against this month's spend at API price across Claude Code, Codex and Copilot (`dram stats`), plus what the session has cost since stats last read it. Stats saves the usage it has read from each transcript, so later reads only take in what was added. A session open across the month's end counts only this month's part. Without one, it's your organization's spend limit when the session has one. Your plan's fullest usage window is shown alongside, but it never replaces the budget or counts toward enforcing it, since Claude Code enforces plan limits itself. With neither a budget nor a plan limit, the status shows the month's spend instead. The summary reads `dram recommendations --json --summary`, so it's as fresh as the last `dram run`; an open summary reads it again each time the month's spend is read.

Mods run in Claude Code's terminal, the VS Code extension and the Desktop app's Code tab, from Claude Code v2.1.286.

## Install it for yourself

Each release archive is a folder holding this plugin, with `dram` in its `bin` folder, and a marketplace that lists it. Unpack it somewhere permanent, or install it with the install script, then:

```sh
dram setup
```

Setup adds the release folder as the `dram` marketplace and installs the plugin. Run it again after an upgrade to update the plugin. A `dram` marketplace from another folder is replaced.

Claude Code installs a copy of the plugin folder, and the plugin runs the `dram` in its own `bin` folder, so there's nothing else to configure. While the first review runs, `/dram` says so; your recommendations appear when it finishes.

## Install it for an organization

To run under an organization's policies, including `allowManagedModsOnly`, the plugin has to count as the organization's. Claude Code treats it that way only when it loads in place from a folder that managed settings name by absolute path ([docs](https://code.claude.com/docs/en/plugins/mods/admin#install-your-organizations-mods)).

1. Copy the unpacked release folder to the same path on every machine, such as `/opt/dram` or `C:\Program Files\Dram`, writable only by an administrator.
2. Add the keys from `managed-settings.example.json` to your managed settings, with `path` set to that folder. They register the marketplace, turn the plugin on, and set the budget policy. Keep the marketplace name `dram`, so the plugin is `dram@dram`: `dram setup` looks for that ID to find the organization's plugin. In JSON a Windows path doubles its backslashes: `"C:\\Program Files\\Dram"`. If you limit marketplaces with `strictKnownMarketplaces`, allow this directory too.

When managed settings turn `dram@dram` on, and the release folder they name is on the machine, `dram setup` does not install its own user-scope copy of the plugin, and it shows "Managed by your organization". If a developer already has a user-scope copy, setup warns and gives the command to remove it, because that copy can run a different `dram`. Setup does not remove the copy itself, and it shows the managed plugin as on.

Options set in managed settings are locked: developers see them in `/config` but can't change them. The plugin always runs the `dram` in its own `bin` folder when it's there, so `dram_path` can't point an organization's install elsewhere. Nothing updates itself. Prices come from cost.dev and are cached in the state directory for a day. The plugin's spend read fetches them when the cache is missing or a day old, for 5 seconds at most with cached prices or 20 seconds with none, and tries again at most once an hour after a failure. With no network access, the plugin and executable use the cached prices of any age; the status line names their date when they are more than 3 days old. Set `DRAM_CATALOG=off` to stop all requests to cost.dev. Then the status line does not name the date, because nothing can refresh the prices; `dram doctor` still warns about old prices.

What an enforced budget can and can't do:

- It holds prompts typed at the prompt once the budget is used up. Slash commands still run, and a held prompt keeps its text but not attached images or files.
- The month's spend comes from agent history on the developer's machine, so it's a guide rather than a control: deleting that history lowers it.
- If `dram stats` fails, the budget goes by this month's last reading of the spend, which can only be lower than the spend now, so a budget it put at 100% stays used up. With no reading yet this month, the budget isn't measured and nothing is held. The status says which, and the reason is in Claude Code's debug log.

## Settings

| Option | Default | What it does |
| --- | --- | --- |
| `monthly_budget_usd` | none | The monthly budget, which takes precedence over an organization's spend limit. Plan usage limits are shown beside it, never in its place |
| `budget_warn_percent` | 80 | Past this share, the status's budget turns to the warning color and a band appears |
| `budget_level` | `suggest` | `monitor`: status only. `suggest`: also the band. `enforce`: also hold new prompts at 100% |
| `budget_owner` | your admin | Who to ask for an exception, named when a prompt is held |
| `budget_fallback_model` | `sonnet` | Past an enforced budget, prompts on this model still go through, and a held prompt offers "Send on" it. `none` holds every model |
| `budget_exception_url` | none | An https or mailto link a held prompt shows to ask for an exception; without one, its button shows the request to send |
| `hint_level` | `suggest` | `off` never checks a prompt against your recommendations |
| `dram_path` | none | An absolute path to `dram`, or a name on PATH, when it isn't bundled in the plugin's `bin` folder. While hints are on, it gets each typed prompt on stdin |

## Develop

Run `make plugin-run` from the repository root, then type `/dram` in the Claude Code session it opens. Each session gets a temporary copy of the plugin with its own freshly built Dram executable. The target removes that copy when Claude exits. Starting `claude` separately uses your usual plugins. Run `make plugin-run` again to pick up changes to tracked files.

For live edits, load the plugin directly from the repository.

```sh
make build
claude --plugin-dir plugin
make plugin-test
```

Loaded from the repository, the plugin has no `dram` of its own, so set `dram_path` to the `bin/dram` that `make build` writes, or put it on PATH. Edits under `hooks/` reload in a running session when you save them. `make stage` lays out `dist/dram` as a release folder, to try the install steps above.
