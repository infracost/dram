# The Packs gif: add a pack from a registry, review again with it, and see its
# recommendations, marked as coming from an unverified pack.
#
# Build it with `make demo-packs`. See docs/recording/README.md.

# Recorded at twice the size the README shows it, as dram.tape is.
Output docs/recording/packs.gif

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
# Off camera: set up with the defaults and let the first review finish, so the
# pack arrives after setup, as the README's steps have it.
Type "source dist/demo-packs/env && export TERM_PROGRAM=ghostty PS1='$ ' && cd ~ && dram setup --yes >/dev/null 2>&1; sleep 2; while pgrep -f 'run --scheduled' >/dev/null; do sleep 1; done; clear"
Enter
Wait+Line /^\$\s*$/
Show

# 1. Add the registry, then the pack.
Type "dram pack registry add glenngillen/dram-packs"
Sleep 400ms
Enter
Wait+Screen /on offer/
Sleep 2s
Type "dram pack install glenngillen/core --trust"
Sleep 400ms
Enter
Wait+Screen /Installed glenngillen\/core/
Sleep 2s

# 2. Review again with it. The gif cuts the wait.
Type "dram recommendations refresh"
Sleep 400ms
Enter
Sleep 2s
Hide
Wait+Screen /(?s)estimated savings.*\n\$\s*$/
Type "clear"
Enter
Sleep 300ms
Show

# 3. Its recommendations, each marked with the pack that proposed it.
Type "dram recs"
Sleep 400ms
Enter
Wait+Screen /1 of \d/
Sleep 5s
Down
Sleep 4s
Down
Sleep 4s
