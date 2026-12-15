#!/bin/sh
# Install the complete CLI AI release bundle. Setup and plugin activation are separate.
set -eu

fail() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  status=$?
  trap - EXIT HUP INT TERM
  if [ "$committed" = false ] && [ -d "$stage/previous" ]; then
    if [ "$bundle_moved" = true ]; then rm -rf "$install_dir"; fi
    mv "$stage/previous" "$install_dir" || printf 'Restore the previous bundle from %s/previous\n' "$stage" >&2
  fi
  if [ -n "$bin_tmp" ]; then rm -f "$bin_tmp"; fi
  # Keep the backup if restoration failed.
  if [ ! -d "$stage/previous" ] || [ "$committed" = true ]; then rm -rf "$stage"; fi
  exit "$status"
}

main() {
  [ "$#" -eq 0 ] || fail 'Use DRAM_VERSION to select a version; this script takes no arguments.'
  [ -n "${HOME:-}" ] || fail 'HOME must be set.'
  for tool in curl tar; do command -v "$tool" >/dev/null 2>&1 || fail "$tool is required."; done
  if command -v sha256sum >/dev/null 2>&1; then
    hash_tool=sha256sum
  elif command -v shasum >/dev/null 2>&1; then
    hash_tool=shasum
  else
    fail 'sha256sum or shasum is required to verify the download.'
  fi

  os=$(uname -s | tr '[:upper:]' '[:lower:]')
  case "$os" in darwin|linux) ;; *) fail 'Use the manual Windows instructions at https://www.infracost.io/docs/dram/.' ;; esac
  arch=$(uname -m)
  if [ "$os" = darwin ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
    arch=arm64
  fi
  case "$arch" in
    arm64|aarch64) arch=arm64 ;;
    x86_64|amd64) arch=amd64 ;;
    *) fail "Unsupported architecture: $arch" ;;
  esac

  base_url=${DRAM_RELEASES_URL:-https://releases.infracost.io/dram}
  base_url=${base_url%/}
  install_dir="$HOME/.local/share/dram"
  bin_dir="$HOME/.local/bin"
  [ ! -d "$bin_dir/dram" ] || fail "The executable path is a directory: $bin_dir/dram"
  if [ -e "$install_dir" ] || [ -L "$install_dir" ]; then
    [ ! -L "$install_dir" ] && [ -f "$install_dir/.claude-plugin/marketplace.json" ] || fail "Refusing to replace an unrecognized or linked directory: $install_dir"
  fi
  mkdir -p "$HOME/.local/share"
  stage=$(mktemp -d "$HOME/.local/share/.dram.XXXXXX")
  bin_tmp=''
  committed=false
  bundle_moved=false
  trap cleanup EXIT
  trap 'exit 1' HUP INT TERM

  version=${DRAM_VERSION:-latest}
  if [ "$version" = latest ]; then
    curl -fsSL --retry 3 "$base_url/downloads.json" -o "$stage/downloads.json"
    # Read the single version field in the release-generated inventory without requiring jq.
    version=$(sed -nE 's/^[[:space:]]*"version":[[:space:]]*"([^"]*)",?[[:space:]]*$/\1/p' "$stage/downloads.json")
  fi
  version="v${version#v}"
  printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || fail 'Invalid release version.'
  # Prevent a malformed inventory from supplying more than one version.
  [ "$(printf '%s' "$version" | wc -l | tr -d ' ')" -eq 0 ] || fail 'Invalid release inventory.'
  name="dram-${os}-${arch}.tar.gz"
  url="$base_url/$os/$arch/$version/$name"
  printf 'Downloading Dram %s for %s/%s...\n' "$version" "$os" "$arch"
  curl -fsSL --retry 3 "$url" -o "$stage/$name"
  curl -fsSL --retry 3 "$url.sha256" -o "$stage/checksum"
  expected=$(awk '{print $1}' "$stage/checksum")
  [ "${#expected}" -eq 64 ] && printf '%s\n' "$expected" | grep -Eq '^[a-fA-F0-9]{64}$' || fail 'Invalid SHA-256 checksum.'
  expected=$(printf '%s' "$expected" | tr '[:upper:]' '[:lower:]')
  if [ "$hash_tool" = sha256sum ]; then
    actual=$(sha256sum "$stage/$name" | awk '{print $1}')
  else
    actual=$(shasum -a 256 "$stage/$name" | awk '{print $1}')
  fi
  [ "$actual" = "$expected" ] || fail 'Checksum mismatch; the existing installation has not been changed.'

  mkdir "$stage/bundle"
  tar -xzf "$stage/$name" -C "$stage/bundle"
  [ -f "$stage/bundle/.claude-plugin/marketplace.json" ] &&
    [ -f "$stage/bundle/plugin/.claude-plugin/plugin.json" ] &&
    [ -f "$stage/bundle/plugin/bin/dram" ] || fail 'The archive is missing the CLI or plugin.'
  chmod +x "$stage/bundle/plugin/bin/dram"
  "$stage/bundle/plugin/bin/dram" --version
  mkdir -p "$bin_dir"
  bin_tmp=$(mktemp "$bin_dir/.dram.XXXXXX")
  cp "$stage/bundle/plugin/bin/dram" "$bin_tmp"
  chmod 755 "$bin_tmp"
  if [ -d "$install_dir" ]; then mv "$install_dir" "$stage/previous"; fi
  mv "$stage/bundle" "$install_dir"
  bundle_moved=true
  mv -f "$bin_tmp" "$bin_dir/dram"
  bin_tmp=''
  committed=true

  printf '\nInstalled Dram %s.\nExecutable: %s/dram\nMarketplace: %s\n' "$version" "$bin_dir" "$install_dir"
  case ":$PATH:" in
    *":$bin_dir:"*) ;;
    *) printf '\nAdd %s to PATH, or use the full executable path.\n' "$bin_dir" ;;
  esac
  printf '\nRun setup when ready; installation has not enabled background analysis.\n'
  printf 'Setup and Claude Code plugin instructions: https://www.infracost.io/docs/dram/\n'
  printf 'If the Claude Code plugin is already installed, update its marketplace and plugin, then restart Claude Code.\n'
}

main "$@"
