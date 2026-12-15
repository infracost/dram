Dram
====

Reviews your local Claude Code, Codex and Copilot history and shows how
effectively you direct and check AI coding agents. Your history never leaves
your Mac except in calls to your own agent accounts. Setup asks before
sending telemetry to Infracost.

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

3. Run setup. It finds your agents and history, asks what to include,
   offers a first review and turns on the background run:

       ~/.local/bin/dram setup

4. Add the Claude Code plugin. It shows your budget and context after
   each answer, and a summary with /dram:

       ~/.local/bin/dram plugin install

   After an upgrade, run it again to update the plugin.

Afterwards
----------
    dram run              review now and save your report
    dram recs             show what the last run recommends
    dram doctor           check agents, history and the schedule
    dram schedule off     stop the background run

Requires macOS 11 or later (Apple Silicon or Intel) and at least one of
Claude Code, Codex or Copilot CLI installed and signed in.
