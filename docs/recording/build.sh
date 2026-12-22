#!/bin/sh
# Build the demo workspace the tapes record: a home folder with synthetic
# Claude Code sessions taken from a pack's evaluation fixtures, the release
# folder `make stage` lays out, and stand-ins for the claude CLI and launchctl,
# so nothing calls a model or touches the real launchd or your settings.
#
# Usage: docs/recording/build.sh [OUT]   (OUT defaults to dist/demo)
#
# Choose what the demo shows with:
#   DEMO_PATTERNS     the pack's patterns to showcase, space-separated
#   DEMO_PACK_REPO    the registry, owner/name on GitHub
#   DEMO_PACK_ID      the pack to install from it
#   DEMO_PACK_PATH    the pack's folder in that repository
#   DEMO_CASE         the evaluation case each pattern replays
#   DEMO_REAL_CLAUDE  the claude CLI the plugin tape runs, and that plugin
#                     commands go to
set -eu

root=$(cd "$(dirname "$0")/../.." && pwd)
here="$root/docs/recording"
out=${1:-"$root/dist/demo"}
case "$out" in /*) ;; *) out="$PWD/$out" ;; esac

patterns=${DEMO_PATTERNS:-"right-size-it gate-done write-it-down script-it keep-secrets-out"}
pack_repo=${DEMO_PACK_REPO:-glenngillen/dram-packs}
pack_id=${DEMO_PACK_ID:-glenngillen/core}
pack_path=${DEMO_PACK_PATH:-core}
case_id=${DEMO_CASE:-pos-1}
# VHS draws with the fonts installed for you; without Cascadia Mono, Dram's
# logo falls apart.
has_font=false
for f in "$HOME/Library/Fonts"/CascadiaMono* /Library/Fonts/CascadiaMono*; do [ -e "$f" ] && has_font=true; done
if [ "$(uname)" = Darwin ] && ! $has_font; then
  echo "Install the Cascadia Mono font first: brew install --cask font-cascadia-mono" >&2
  exit 1
fi

rm -rf "$out"
mkdir -p "$out/home/.claude" "$out/work" "$out/bin"
# The demo's Claude Code login: a token from `claude setup-token`, kept next to
# the workspace so rebuilds don't lose it (see login.sh). A login the usual way
# would go to the keychain, which the demo's HOME doesn't have.
token="$out-auth/oauth-token"

# The demo's Claude Code must keep its settings under the demo's HOME, or
# setup would add the plugin to your own Claude Code. A wrapper that switches
# user or resets the environment fails this, so it is never used.
isolated() {
  probe="$out/probe-home"
  rm -rf "$probe" && mkdir -p "$probe"
  env -u CLAUDE_CONFIG_DIR HOME="$probe" "$1" plugin marketplace list >/dev/null 2>&1 || true
  ok=false
  [ -e "$probe/.claude.json" ] || [ -d "$probe/.claude" ] && ok=true
  rm -rf "$probe"
  $ok
}
if [ -n "${DEMO_REAL_CLAUDE:-}" ]; then
  isolated "$DEMO_REAL_CLAUDE" || { echo "$DEMO_REAL_CLAUDE doesn't keep its settings under HOME; set DEMO_REAL_CLAUDE to the claude executable itself." >&2; exit 1; }
  real_claude=$DEMO_REAL_CLAUDE
else
  real_claude=
  for c in $(which -a claude 2>/dev/null | awk '!seen[$0]++'); do
    if isolated "$c"; then real_claude=$c; break; fi
  done
  [ -n "$real_claude" ] || { echo "No claude on PATH keeps its settings under HOME; set DEMO_REAL_CLAUDE to the claude executable." >&2; exit 1; }
fi

(cd "$root" && make stage >/dev/null)
cp -R "$root/dist/dram" "$out/release"

git clone -q --depth 1 "https://github.com/$pack_repo" "$out/pack-repo"
pack_dir="$out/pack-repo/$pack_path"
python3 -I "$here/tools/sessions.py" "$pack_dir" "$out/home" "$out/work" "$case_id" $patterns

# Claude Code starts straight into a session: light theme, onboarding and its
# notices done, and the demo's projects trusted.
# It starts from what you answered on its first run in the demo (login.sh),
# less what belongs to a session.
first_run="$out-auth/first-run"
for f in "$first_run"/remote-settings.json*; do [ -e "$f" ] && cp -p "$f" "$out/home/.claude/"; done
python3 -I - "$out/home/.claude.json" "$out/work" "$first_run/claude.json" <<'PY'
import json, os, sys
path, work, saved = sys.argv[1], sys.argv[2], sys.argv[3]
SESSION = {"projects", "pluginUsage", "pluginPanes", "numStartups", "tipsHistory",
           "tipsHistoryByCommand", "tipLifetimeShownCounts", "firstStartTime"}
config = {}
if os.path.exists(saved):
    with open(saved) as f:
        config = {k: v for k, v in json.load(f).items() if k not in SESSION}
# Claude Code keys trust by the folder's real path, which differs when the
# checkout is reached through a symlink.
projects = {}
for d in sorted(os.listdir(work)):
    for p in {os.path.join(work, d), os.path.realpath(os.path.join(work, d))}:
        projects[p] = {"hasTrustDialogAccepted": True}
with open(path, "w") as f:
    config.update({"theme": "light", "hasCompletedOnboarding": True, "hasSeenAutoDefaultNotice": True,
                   "hasResetAutoModeOptInForDefaultOffer": True, "projects": projects})
    json.dump(config, f, indent=2)
PY

printf '#!/bin/sh\nexec python3 -I "%s" "$@"\n' "$here/tools/claude_stub.py" >"$out/bin/claude"
cp "$here/tools/launchctl" "$out/bin/launchctl"
# Go, for the demo projects' `make test`.
if command -v go >/dev/null; then ln -s "$(command -v go)" "$out/bin/go"; fi
chmod +x "$out/bin/claude" "$out/bin/launchctl"

cat >"$out/env" <<EOF
export HOME="$out/home" XDG_CONFIG_HOME="$out/home/.config" TZ=UTC
export PATH="$out/bin:$out/home/.local/bin:$out/release/plugin/bin:/usr/bin:/bin:/usr/sbin:/sbin"
export DO_NOT_TRACK=1 DISABLE_AUTOUPDATER=1 GOTOOLCHAIN=local GOTELEMETRY=off
export DEMO_LAUNCHD="$out/launchd" DEMO_PACK_DIR="$pack_dir" DEMO_CASE="$case_id"
export DEMO_PATTERNS="$patterns" DEMO_REAL_CLAUDE="$real_claude"
unset CLAUDE_CONFIG_DIR CODEX_HOME COPILOT_HOME CLAUDECODE CLAUDE_PID CLAUDE_EFFORT
# Variables a running Claude Code session sets would make the demo's Claude
# Code act as its child.
for v in \$(env | sed -n "s/^\\(CLAUDE_CODE_[A-Z_]*\\)=.*/\\1/p"); do unset "\$v"; done
unset ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_BASE_URL ANTHROPIC_CUSTOM_HEADERS
export DEMO_TOKEN_FILE="$token"
if [ -f "$token" ]; then export CLAUDE_CODE_OAUTH_TOKEN="\$(cat "$token")"; fi
EOF

echo "Demo workspace ready in $out."
