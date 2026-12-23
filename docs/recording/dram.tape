# The README's main gif: set up Dram, then open a recommendation in Claude
# Code and have Claude make the change.
#
# Build it with `make demo`, which runs docs/recording/build.sh, expands the
# Click and Scroll lines below (tools/tape.py), then runs VHS on the result.
# See docs/recording/README.md.

# Recorded at twice the size the README shows it (width="840"), so it stays
# sharp on high-density screens. These sizes give a 122 x 42 terminal: keep
# that if you change them, or the Click and Scroll cells below move.
Output docs/recording/dram.gif

Require dram
Set Shell "bash"
Set FontFamily "Cascadia Mono"
Set FontSize 22
Set LineHeight 1.0
Set Width 1680
Set Height 1130
Set Padding 32
Set Theme "Builtin Light"
Set TypingSpeed 40ms
Set WaitTimeout 120s

Hide
# Dram draws its logo in solid blocks only in terminals known to have the
# glyphs, such as Ghostty. Cascadia Mono has them.
Type "source dist/demo/env && export TERM_PROGRAM=ghostty PS1='$ ' && cd ~ && clear"
Enter
Sleep 500ms
Show

# 1. Set up.
Type "dram setup"
Sleep 400ms
Enter
Wait+Screen /Set up Dram/
Sleep 4s
Enter
# Adding the plugin takes Claude Code several seconds; the gif cuts from its
# start to the finished setup.
Sleep 2s
Hide
Wait+Screen /reviewing your sessions/
Show
Sleep 5s

Hide
# Off camera: let the first review finish, add the pack and propose from it.
# The pack's own steps get their own recording.
Type "sleep 2; while pgrep -f 'run --scheduled' >/dev/null; do sleep 1; done; dram pack registry add glenngillen/dram-packs >/dev/null && dram pack install glenngillen/core --trust >/dev/null && dram recommendations refresh >/dev/null 2>&1; echo recs ready | tr a-z A-Z"
Enter
Wait+Screen@300s /RECS READY/
Type `cd ~/../work/cormorant-api && clear && "$DEMO_REAL_CLAUDE"`
Enter
Wait+Screen /auto mode|shift\+tab/
# Claude Code starts off camera, and /clear drops what plugins logged as it
# started: on a machine whose policy limits plugins, Dram notes it there.
Sleep 4s
Type "/clear"
Sleep 300ms
Enter
Sleep 2s
Show

# 2. Open Dram in Claude Code.
Type "/dram"
Sleep 500ms
Enter
Wait+Screen /Summary/
Sleep 4s

# 3. The Recommendations tab, with the top one open.
# Cells count from 1 at the top left; they move if the size or font changes.
Click 96 2
Sleep 4s
Scroll down 100 30 15
Sleep 4s

# 4. Press fix: the prompt box fills, and Claude makes the change.
Click 82 35
Wait+Screen /exact change before you save/
Sleep 3s
Enter
# Claude shows the change and asks before saving it, as the fix prompt says.
Wait+Screen@180s /done \d/
Sleep 5s
Type "Yes, save it"
Sleep 500ms
Enter
# Claude saves the file and ends its turn: a "done" after the answer.
Wait+Screen@180s /Yes, save it(?s:.*)done \d/
Sleep 8s
