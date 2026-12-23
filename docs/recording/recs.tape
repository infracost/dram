# The terminal gif: browse recommendations with `dram recs`, outside Claude
# Code, and send one to your agent.
#
# Build it with `make demo-recs`. See docs/recording/README.md.

# Recorded at twice the size the README shows it, as dram.tape is.
Output docs/recording/recs.gif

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
# Off camera: set up, add the pack and review with it.
Type "source dist/demo-recs/env && export TERM_PROGRAM=ghostty PS1='$ ' && cd ~ && dram setup --yes >/dev/null 2>&1; sleep 2; while pgrep -f 'run --scheduled' >/dev/null; do sleep 1; done; dram pack registry add glenngillen/dram-packs >/dev/null && dram pack install glenngillen/core --trust >/dev/null && dram recommendations refresh >/dev/null 2>&1; clear"
Enter
Wait+Line@300s /^\$\s*$/
Show

# 1. Browse: the list at the top, the open recommendation below it.
Type "dram recs"
Sleep 400ms
Enter
Wait+Screen /1 of \d/
Sleep 4s
Down
Sleep 3s
Down
Sleep 3s
Down
Sleep 3s

# 2. Fix one from a built-in pack: Dram shows the prompt and asks before it
# sends it to your agent. The gif stops short of sending.
Down
Sleep 400ms
Down
Sleep 3s
Type "f"
Wait+Screen /Send this prompt/
Sleep 6s
Type "n"
Sleep 2s
