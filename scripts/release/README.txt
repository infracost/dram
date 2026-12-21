Dram
====

Reviews your local Claude Code, Codex and Copilot history and shows how
effectively you direct and check AI coding agents. Your history never leaves
your Mac except in calls to your own agent accounts. Telemetry to Infracost
is on by default; setup says so and lets you turn it off.

Install (Terminal)
------------------
1. Unpack the download (double-click it, or tar -xzf for a .tar.gz) and
   move what it holds into a folder you'll keep. Keep the contents together:
   the Claude Code plugin runs the dram executable in its plugin/bin folder.

       mkdir -p ~/.local/share/dram ~/.local/bin
       mv <unpacked folder>/* <unpacked folder>/.claude-plugin ~/.local/share/dram/
       ln -sf ~/.local/share/dram/plugin/bin/dram ~/.local/bin/dram

2. This build isn't notarized by Apple, so clear the download flag once
   (otherwise macOS says it "cannot be opened"):

       xattr -dr com.apple.quarantine ~/.local/share/dram

3. Run setup. It finds your agents and their sessions, shows what it
   will do and waits for Enter. Then it adds the Claude Code plugin,
   turns on the background run and starts a first review:

       ~/.local/bin/dram setup

   The plugin shows your budget and context after each answer, and a
   summary with /dram. After an upgrade, run setup again to update it.

Upgrading
---------
A hook, permission rule or CI check now gets credit (held_by in the
report) for a session only if a saved run saw it in place before that
session started. Saved runs keep 30 days of these checks, as hashes and
dates, in setup-history.json in dram's state folder. The first run after
the upgrade records a baseline only, so held_by stays empty until new
sessions start after it.

Afterwards
----------
    dram run              review now and save your report
    dram recs             show what the last run recommends
    dram doctor           check agents, history and the schedule
    dram schedule off     stop the background run

Requires macOS 11 or later (Apple Silicon or Intel) and at least one of
Claude Code, Codex or Copilot CLI installed and signed in.
