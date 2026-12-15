#!/bin/sh
# Lays out a release folder as an organization installs it: the Claude Code plugin with
# dram in its bin folder, since Claude Code installs only the plugin folder, and the marketplace that lists it.
# The plugin is stamped with the release version, since Claude Code caches a plugin by its version.
# Usage: scripts/stage_release.sh <executable> <output folder> [version]
set -eu
binary=$1
out=$2
root=$(cd "$(dirname "$0")/.." && pwd)
version=${3:-$(sed -n 's/^  "version": "\(.*\)",$/\1/p' "$root/plugin/.claude-plugin/plugin.json")}
version=${version#v}
case "$version" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *)
    echo "version '$version' must look like 1.2.3" >&2
    exit 1
    ;;
esac
case "$version" in
  *[!0-9A-Za-z.+-]*)
    echo "version '$version' has characters a version can't have" >&2
    exit 1
    ;;
esac
if [ -e "$out" ]; then
  echo "$out already exists" >&2
  exit 1
fi
mkdir -p "$out/.claude-plugin" "$out/plugin/.claude-plugin" "$out/plugin/bin" "$out/plugin/hooks" "$out/plugin/types"
cp "$binary" "$out/plugin/bin/"
cp "$root/.claude-plugin/marketplace.json" "$out/.claude-plugin/"
cp "$root/scripts/release/managed-settings.example.json" "$out/"
cp "$root/plugin/README.md" "$out/plugin/"
sed "s/^  \"version\": \".*\",\$/  \"version\": \"$version\",/" "$root/plugin/.claude-plugin/plugin.json" >"$out/plugin/.claude-plugin/plugin.json"
grep -q "\"version\": \"$version\"," "$out/plugin/.claude-plugin/plugin.json"
# Tracked files only, so nothing local or ignored ships in the archive. The
# list is read first, so a git failure stops the script instead of staging no
# hooks.
hooks=$(git -C "$root" ls-files plugin/hooks)
if [ -z "$hooks" ]; then
  echo "git lists no plugin hooks in $root" >&2
  exit 1
fi
printf '%s\n' "$hooks" | while read -r f; do
  mkdir -p "$out/$(dirname "$f")"
  cp "$root/$f" "$out/$f"
done
cp "$root/plugin/types/index.d.ts" "$out/plugin/types/"
