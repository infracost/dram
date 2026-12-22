#!/bin/sh
# Logs the demo's Claude Code in, if it isn't already, with a long-lived token
# from `claude setup-token`. The token is saved, readable only by you, next to
# the workspace (dist/demo-auth, git-ignored), and the workspace's env passes
# it to Claude Code. A login the usual way can't work here: it saves to the
# keychain, and the demo's HOME has none.
#
# Usage: docs/recording/login.sh [OUT]   (OUT defaults to dist/demo)
set -eu

root=$(cd "$(dirname "$0")/../.." && pwd)
out=${1:-"$root/dist/demo"}
. "$out/env"

state="$(dirname "$DEMO_TOKEN_FILE")/first-run"

# Opens the demo's Claude Code once so you can answer what it asks on a first
# start, such as approving your organization's managed settings, then saves
# what it kept of your answers for build.sh to restore on every rebuild: its
# config, and the managed settings you approved (Claude Code asks again for
# any it hasn't seen).
first_run() {
  [ -d "$state" ] && return 0
  echo
  echo "Claude Code will open in the demo. Answer anything it asks, such as your"
  echo "organization's managed settings, then type /exit. Rebuilds keep your answers."
  printf 'Press Enter to open it. '
  read -r _
  (cd "$(ls -d "$HOME"/../work/*/ | head -1)" && "$DEMO_REAL_CLAUDE") || true
  (umask 077 && mkdir -p "$state" && cp "$HOME/.claude.json" "$state/claude.json" &&
    for f in "$HOME"/.claude/remote-settings.json*; do [ -e "$f" ] && cp "$f" "$state/"; done; true)
}

if "$DEMO_REAL_CLAUDE" auth status >/dev/null 2>&1; then first_run; exit 0; fi

echo "The demo's Claude Code isn't logged in. Create a token for it, once:"
"$DEMO_REAL_CLAUDE" setup-token
printf 'Paste the token it printed (sk-ant-oat…): '
stty -echo 2>/dev/null || true
read -r tok
stty echo 2>/dev/null || true
echo
case "$tok" in sk-ant-*) ;; *) echo "That doesn't look like a token. Run docs/recording/login.sh to try again." >&2; exit 1 ;; esac

mkdir -p "$(dirname "$DEMO_TOKEN_FILE")"
(umask 077 && printf '%s' "$tok" >"$DEMO_TOKEN_FILE")
# auth status takes any token on trust, so one tiny prompt checks it works.
echo "Reply with the word ok." | CLAUDE_CODE_OAUTH_TOKEN=$tok "$DEMO_REAL_CLAUDE" -p --model haiku >/dev/null 2>&1 || {
  echo "Claude Code didn't accept that token. Run docs/recording/login.sh to try again." >&2
  rm -f "$DEMO_TOKEN_FILE"
  exit 1
}
echo "Logged in. The token is in $DEMO_TOKEN_FILE; delete it to log the demo out."
export CLAUDE_CODE_OAUTH_TOKEN=$tok
first_run
