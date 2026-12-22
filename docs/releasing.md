# Releasing

This page is for maintainers.

## Run a release

Run the `release` workflow from the Actions tab with a version such as
`0.1.0` or `v0.1.0-preview.1`. It tags the chosen commit, builds
`dram` for linux, macOS and Windows (amd64 and arm64), ad-hoc signs
the macOS binaries, and uploads each archive plus its SHA-256 to
`dram/<os>/<arch>/<version>/` and `dram/<os>/<arch>/latest/` in the
asset bucket. The job summary lists the `releases.infracost.io` download
links. Each archive holds the Claude Code plugin with the executable in its
`bin` folder, the marketplace that lists it and an example managed settings
file, laid out by `scripts/stage_release.sh`.

The `version` job stops if `https://www.infracost.io/docs/dram/` does not
return HTTP 200. To release before the docs page is live, set
`skip-docs-check`.

The publish jobs run in the `prod` environment and need these repository
secrets: `AWS_ASSET_PUBLICATION_ROLE`, `AWS_REGION`, `AWS_ASSET_BUCKET` and
`AWS_ASSET_CLOUDFRONT_DISTRIBUTION_ID`. The role's trust policy must allow
`repo:infracost/dram:*`.

## What a release publishes

Before anything is published, the `smoke` job unpacks each archive on its own
platform. It checks the SHA-256, then runs `dram version`, `dram --help` and
`dram config list`. The version must match the release. linux/arm64 runs under
qemu. windows/arm64 is not tested, because private repositories get no arm64
runners. If a smoke test fails, the versioned archives stay in the bucket but
nothing links to them, and the tag stays on its commit. Release the fix as a
new version.

When all six platform uploads and the smoke tests succeed,
`publish-downloads` downloads and verifies the versioned archives, then publishes `dram/downloads.json` and
`dram/install.sh`. The manifest contains versioned URLs and SHA-256 hashes
for the docs page and coding agents. A versioned copy of each stays at
`dram/<version>/`. An incomplete or corrupt release does not replace the
published manifest. The per-platform `latest/` paths stay available; the
installer resolves the complete release from the manifest instead.
`promote-latest` updates the legacy paths only after verification succeeds.

`github-release` attaches the same verified archives and checksums to a GitHub
release for the tag. A preview is a prerelease and is never marked latest.
`infracost/dram-packs` CI downloads the CLI from the latest GitHub release.

`trigger-chocolatey` starts the `Release dram` workflow in
`infracost/chocolatey-packages` with the version. That workflow reads the
windows/amd64 URL and SHA-256 from `dram/<version>/downloads.json`, test-installs
the package and pushes it to Chocolatey. The job runs only for a promoted
release, never for a preview. It gets its token from the octo-sts
`dram-release-dispatch` trust policy in `infracost/.github`. To republish a
version, run `Release dram` by hand from `master` with that version.

Older versions cannot replace the public manifest, installer or legacy paths.
Release versions take precedence over previews of the same version.
When the versioned manifest exists, build jobs refuse to overwrite that
release. To retry a failed publication, rerun only `publish-downloads`, then
`promote-latest` and `invalidate-cloudfront`. To build new archives, use a new
version.

## The installer

The installer needs only a POSIX shell, curl, tar and shasum or sha256sum.
`DRAM_VERSION` selects a version. `DRAM_SOURCE` names the page the install
command came from (for example `docs`), which setup records once for
telemetry; pages that show the command should set it after the pipe:
`curl -fsSL .../install.sh | DRAM_SOURCE=docs sh`. It installs the complete bundle and a
separate CLI executable at the scheduler's stable path. With a terminal
present it then starts `dram setup`, which changes nothing until you press
Enter. Without a terminal it says to run
`dram setup`. Setup adds the plugin to Claude Code and, on a rerun, replaces
Claude Code's cached copy with the new bundle's.

## Test distribution locally

Run the distribution checks with synthetic archives and a local HTTP server:

```sh
python3 -m unittest discover -s scripts -p test_distribution.py -v
```

`DRAM_RELEASES_URL` overrides the download base URL for these tests. The
`distribution` workflow runs them on macOS and Linux without model calls.
