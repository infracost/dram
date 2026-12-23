# Recordings

The gifs in the README are recorded from a scripted demo, not from anyone's real history. Rebuild them after a change to what they show.

## Record the main gif

```sh
make demo
```

This writes `docs/recording/dram.gif`: `dram setup`, then Dram in Claude Code, with the top recommendation opened and fixed.

It needs:

- [VHS](https://github.com/charmbracelet/vhs) and the [Cascadia Mono](https://github.com/microsoft/cascadia-code) font. Dram's logo lines up only in a font with Unicode's block octants.
- Go, Python 3 and git.
- Claude Code, logged in once inside the demo. The fix at the end is a real Claude Code turn. The demo has its own HOME, so your usual login doesn't carry over, and a normal login can't be saved there: it goes to the keychain, which the demo's HOME doesn't have. Instead, the first `make demo` runs `login.sh`. It has `claude setup-token` create a long-lived token (this needs a Claude subscription), asks you to paste it, and checks it with one short prompt. The token is saved in `dist/demo-auth/oauth-token`, which is git-ignored and readable only by you. Rebuilds keep it. Delete that file to log the demo out.

  After logging in, `login.sh` opens the demo's Claude Code once. Answer anything it asks on a first start, such as approving your organization's managed settings, then type `/exit`. What Claude Code keeps of your answers is saved in `dist/demo-auth/first-run/`: its config, and the managed settings you approved. Every rebuild restores them. Delete that folder to answer again. If your organization's managed settings send telemetry, the demo's Claude Code sends it too once you approve them.

## Record the other gifs

```sh
make demo-packs   # docs/recording/packs.gif: add a pack, review with it, see its recommendations
make demo-recs    # docs/recording/recs.gif: browse recommendations in the terminal, and start a fix
```

Each builds its own workspace (`dist/demo-packs`, `dist/demo-recs`), so it doesn't disturb `dist/demo`. Neither runs a Claude Code turn, so neither needs the login above.

All three tapes record at twice the size the README shows them (`width="840"`), so they stay sharp on high-density screens.

## What the demo is made of

`build.sh` makes a workspace in `dist/demo` (git-ignored) and deletes the old one first:

- `home/`: the demo's HOME. Its Claude Code sessions come from the evaluation fixtures of the pack's patterns. `tools/sessions.py` rewrites them as Claude Code transcripts dated over the last few days.
- `work/`: the projects those sessions ran in, each a git repository.
- `release/`: Dram as `make stage` lays it out.
- `bin/claude`: a stand-in for the claude CLI (`tools/claude_stub.py`). When Dram asks a pattern for recommendations, it answers with the pack's recorded answer for that fixture. Its citations are renumbered to the demo's history. Dram's own checks and savings estimates still run on the answer, and no model is called. `claude plugin` commands go to the real CLI.
- `bin/launchctl`: a stand-in, so setup's background schedule registers nothing with launchd.
- `env`: sets HOME, PATH and the demo's variables. Source it before running anything by hand.

Nothing in it touches your own Claude Code settings or Dram data. `build.sh` uses a claude CLI only if that CLI keeps its settings under HOME. It refuses wrappers that switch user or reset the environment.

## Change what it shows

| To change | Do |
| --- | --- |
| Which recommendations appear | `DEMO_PATTERNS="gate-done keep-secrets-out" make demo`. Use pattern IDs from the pack. |
| The pack | `DEMO_PACK_REPO`, `DEMO_PACK_ID`, `DEMO_PACK_PATH`, and the pack commands in `dram.tape` |
| The fixture each pattern replays | `DEMO_CASE` (default `pos-1`) |
| The steps, timing, size or theme | Edit `dram.tape`, `packs.tape` or `recs.tape`. See the [VHS docs](https://github.com/charmbracelet/vhs#vhs-command-reference). |

`dram.tape` can also say `Click COL ROW` and `Scroll up|down COL ROW [N]`. `tools/tape.py` turns these into mouse reports, which is how the tape drives the Dram pane. Cells count from 1 at the top left, inside the padding. A change to the size, font or what's listed moves them. To find the cells again, add `Screenshot dist/probe/NAME.png` lines and look.

## Notes

- The pack is added off camera so that setup runs as a first run. Settings saved before setup would make it a re-run.
- If your machine's policy limits what plugins may add, Claude Code shows a notice that Dram's summary tool wasn't registered. Record on a machine without that policy for a clean gif.
