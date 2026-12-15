#!/usr/bin/env python3
"""Build the public download inventory from a complete, verified release."""

import argparse
import hashlib
import json
from pathlib import Path
import re


# Keep in step with the release workflow matrix and promote-latest targets.
PLATFORMS = (
    ("darwin", "arm64"),
    ("darwin", "amd64"),
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
)
BASE_URL = "https://releases.infracost.io/dram"


def build_downloads(version, directory):
    version = "v" + version.removeprefix("v")
    if not re.fullmatch(r"v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?", version):
        raise ValueError("version must be vX.Y.Z or vX.Y.Z-preview.N")
    downloads = []
    for os_name, arch in PLATFORMS:
        extension = "zip" if os_name == "windows" else "tar.gz"
        name = f"dram-{os_name}-{arch}.{extension}"
        release_dir = directory / os_name / arch / version
        archive = release_dir / name
        checksum = release_dir / f"{name}.sha256"
        parts = checksum.read_text().split()
        if len(parts) != 2 or parts[1] != name or not re.fullmatch(r"[a-fA-F0-9]{64}", parts[0]):
            raise ValueError(f"invalid checksum file: {checksum.name}")
        with archive.open("rb") as source:
            digest = hashlib.file_digest(source, "sha256").hexdigest()
        if digest != parts[0].lower():
            raise ValueError(f"checksum mismatch: {name}")
        url = f"{BASE_URL}/{os_name}/{arch}/{version}/{name}"
        downloads.append({
            "os": os_name,
            "arch": arch,
            "url": url,
            "checksum_url": f"{url}.sha256",
            "sha256": digest,
        })
    return {"version": version, "downloads": downloads}


def version_key(version):
    match = re.fullmatch(r"v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?", version)
    if not match:
        raise ValueError("invalid release version")
    major, minor, patch, prerelease = match.groups()
    identifiers = tuple(
        (0, int(part)) if part.isdigit() else (1, part)
        for part in (prerelease or "").split(".")
    )
    return (int(major), int(minor), int(patch), prerelease is None, identifiers)


def should_promote(version, current_inventory):
    if not current_inventory.exists():
        return True
    current = json.loads(current_inventory.read_text())
    return version_key(version) >= version_key(current["version"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("directory", type=Path)
    parser.add_argument("--current-inventory", type=Path)
    parser.add_argument("--promotion-output", type=Path)
    args = parser.parse_args()
    if bool(args.current_inventory) != bool(args.promotion_output):
        parser.error("--current-inventory and --promotion-output must be used together")
    # Produce no output until every archive has passed validation.
    inventory = build_downloads(args.version, args.directory)
    if args.current_inventory:
        promote = should_promote(inventory["version"], args.current_inventory)
        with args.promotion_output.open("a") as output:
            output.write(f"promote={str(promote).lower()}\n")
    print(json.dumps(inventory, indent=2))


if __name__ == "__main__":
    main()
