"""Exercise release publication and installation with synthetic bundles only."""

from functools import partial
import hashlib
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import threading
import unittest

from build_downloads import build_downloads, PLATFORMS, should_promote


SCRIPTS = Path(__file__).resolve().parent
VERSION = "v1.2.3-preview.1"


class QuietHandler(SimpleHTTPRequestHandler):
    def log_message(self, *_args):
        pass


def release_files(root, version=VERSION):
    for os_name, arch in PLATFORMS:
        extension = "zip" if os_name == "windows" else "tar.gz"
        name = f"dram-{os_name}-{arch}.{extension}"
        directory = root / os_name / arch / version
        directory.mkdir(parents=True, exist_ok=True)
        archive = directory / name
        if os_name == "windows":
            archive.write_bytes(b"synthetic Windows archive")
        else:
            with tempfile.TemporaryDirectory() as temporary:
                bundle = Path(temporary)
                for path, content in {
                    ".claude-plugin/marketplace.json": '{"name":"dram"}',
                    "plugin/.claude-plugin/plugin.json": json.dumps({"version": version}),
                    "plugin/bin/dram": (
                        '#!/bin/sh\nprintf "%s\\n" "$*" >> "$HOME/commands"\n'
                        f"printf 'dram {version}\\n'\n"
                    ),
                }.items():
                    target = bundle / path
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_text(content)
                with tarfile.open(archive, "w:gz") as output:
                    output.add(bundle, arcname=".")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (directory / f"{name}.sha256").write_text(f"{digest}  {name}\n")


class InventoryTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        release_files(self.root)

    def test_complete_release_has_six_versioned_downloads(self):
        inventory = build_downloads(VERSION.removeprefix("v"), self.root)
        self.assertEqual(inventory["version"], VERSION)
        self.assertEqual(len(inventory["downloads"]), 6)
        for item in inventory["downloads"]:
            self.assertIn(f"/{VERSION}/", item["url"])
            self.assertEqual(item["checksum_url"], item["url"] + ".sha256")
            self.assertEqual(len(item["sha256"]), 64)

    def test_missing_platform_does_not_produce_an_inventory(self):
        next(self.root.glob(f"windows/arm64/{VERSION}/*.zip")).unlink()
        result = subprocess.run(
            ["python3", str(SCRIPTS / "build_downloads.py"), VERSION, str(self.root)],
            capture_output=True, text=True, check=False,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, "")

    def test_corrupt_archive_is_rejected(self):
        next(self.root.glob(f"darwin/arm64/{VERSION}/*.tar.gz")).write_bytes(b"corrupt")
        with self.assertRaisesRegex(ValueError, "checksum mismatch"):
            build_downloads(VERSION, self.root)

    def test_checksum_cannot_name_a_different_archive(self):
        path = next(self.root.glob(f"linux/amd64/{VERSION}/*.sha256"))
        path.write_text("0" * 64 + "  other.tar.gz\n")
        with self.assertRaisesRegex(ValueError, "invalid checksum"):
            build_downloads(VERSION, self.root)

    def test_invalid_version_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "version must"):
            build_downloads("../latest", self.root)


class PromotionTests(unittest.TestCase):
    def test_version_precedence(self):
        with tempfile.TemporaryDirectory() as temporary:
            current = Path(temporary) / "downloads.json"
            self.assertTrue(should_promote("v0.1.0-preview.1", current))
            for published, candidate, expected in (
                ("v0.2.0", "v0.1.5", False),
                ("v0.2.0", "v0.2.0-preview.1", False),
                ("v0.2.0", "v0.3.0-preview.1", True),
                ("v0.2.0-preview.9", "v0.2.0-preview.10", True),
                ("v0.2.0-preview.10", "v0.2.0-preview.9", False),
                ("v0.2.0-preview.10", "v0.2.0", True),
                ("v0.2.0", "v0.2.0", True),
                ("v0.9.0", "v0.10.0", True),
            ):
                with self.subTest(published=published, candidate=candidate):
                    current.write_text(json.dumps({"version": published}))
                    self.assertEqual(should_promote(candidate, current), expected)

    def test_invalid_current_manifest_fails_closed(self):
        with tempfile.TemporaryDirectory() as temporary:
            current = Path(temporary) / "downloads.json"
            for content in ('not JSON', '{"version":"invalid"}', '{}'):
                with self.subTest(content=content):
                    current.write_text(content)
                    with self.assertRaises((ValueError, KeyError)):
                        should_promote("v0.2.0", current)

    def test_old_release_is_verified_but_not_promoted(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            release_files(root)
            current = root / "downloads.json"
            current.write_text(json.dumps({"version": "v9.0.0"}))
            output = root / "github-output"
            command = ["python3", str(SCRIPTS / "build_downloads.py"), VERSION, str(root),
                       "--current-inventory", str(current), "--promotion-output", str(output)]
            result = subprocess.run(command, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(json.loads(result.stdout)["version"], VERSION)
            self.assertEqual(output.read_text(), "promote=false\n")
            output.unlink()
            next(root.glob(f"darwin/arm64/{VERSION}/*.tar.gz")).write_bytes(b"corrupt")
            result = subprocess.run(command, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(result.stdout, "")
            self.assertFalse(output.exists())


class InstallerTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="cli ai tests ")
        self.root = Path(self.temporary.name)
        self.home = self.root / "home with spaces"
        self.home.mkdir()
        self.assets = self.root / "assets"
        release_files(self.assets)
        (self.assets / "downloads.json").write_text(json.dumps(build_downloads(VERSION, self.assets), indent=2))
        self.tools = self.root / "tools"
        self.tools.mkdir()
        handler = partial(QuietHandler, directory=str(self.assets))
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), handler)
        self.thread = threading.Thread(target=lambda: self.server.serve_forever(poll_interval=0.01))
        self.thread.start()
        self.env = dict(os.environ, HOME=str(self.home), PATH=f"{self.tools}{os.pathsep}{os.environ['PATH']}")
        self.env.pop("DRAM_VERSION", None)
        self.env["DRAM_RELEASES_URL"] = f"http://127.0.0.1:{self.server.server_port}"
        self.platform("Darwin", "arm64")
        self.bundle = self.home / ".local/share/dram"
        self.binary = self.home / ".local/bin/dram"

    def tearDown(self):
        self.server.shutdown()
        self.thread.join()
        self.server.server_close()
        self.temporary.cleanup()

    def platform(self, os_name, arch):
        uname = self.tools / "uname"
        uname.write_text(f'#!/bin/sh\ncase "$1" in -s) echo {os_name};; -m) echo {arch};; esac\n')
        uname.chmod(0o755)
        self.translation_status("0")

    def translation_status(self, status):
        sysctl = self.tools / "sysctl"
        sysctl.write_text(f'#!/bin/sh\necho {status}\n')
        sysctl.chmod(0o755)

    def install(self):
        return subprocess.run(["sh", str(SCRIPTS / "install.sh")], env=self.env, capture_output=True, text=True, check=False)

    def assert_installed(self, result):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertTrue(self.binary.is_file())
        self.assertFalse(self.binary.is_symlink())
        self.assertTrue((self.bundle / ".claude-plugin/marketplace.json").is_file())
        self.assertTrue((self.bundle / "plugin/bin/dram").is_file())
        self.assertEqual(self.binary.read_bytes(), (self.bundle / "plugin/bin/dram").read_bytes())

    def test_installs_both_architectures_on_macos_and_linux(self):
        for os_name, arch in (("Darwin", "arm64"), ("Darwin", "x86_64"), ("Linux", "aarch64"), ("Linux", "x86_64")):
            with self.subTest(os=os_name, arch=arch):
                self.platform(os_name, arch)
                self.assert_installed(self.install())
        self.assertEqual((self.home / "commands").read_text().splitlines(), ["--version"] * 4)

    def test_rosetta_installs_native_arm64_bundle(self):
        self.platform("Darwin", "x86_64")
        self.translation_status("1")
        result = self.install()
        self.assert_installed(result)
        self.assertIn("darwin/arm64", result.stdout)

    def test_unavailable_translation_check_keeps_intel_build(self):
        self.platform("Darwin", "x86_64")
        sysctl = self.tools / "sysctl"
        sysctl.write_text('#!/bin/sh\nexit 1\n')
        result = self.install()
        self.assert_installed(result)
        self.assertIn("darwin/amd64", result.stdout)

    def test_reinstall_preserves_settings_and_creates_no_schedule(self):
        settings_paths = [
            self.home / ".config/infracost/dram/config.json",
            self.home / "Library/Application Support/infracost/dram/config.json",
        ]
        for settings in settings_paths:
            settings.parent.mkdir(parents=True)
            settings.write_text('{"telemetry":"off"}')
        self.assert_installed(self.install())
        self.assert_installed(self.install())
        for settings in settings_paths:
            self.assertEqual(settings.read_text(), '{"telemetry":"off"}')
        self.assertFalse((self.home / "Library/LaunchAgents").exists())
        self.assertEqual((self.home / "commands").read_text().splitlines(), ["--version"] * 2)

    def test_script_works_when_read_from_stdin(self):
        result = subprocess.run(
            ["sh"], input=(SCRIPTS / "install.sh").read_text(), env=self.env,
            capture_output=True, text=True, check=False,
        )
        self.assert_installed(result)

    def test_pinned_version_does_not_need_latest_inventory(self):
        (self.assets / "downloads.json").unlink()
        self.env["DRAM_VERSION"] = VERSION.removeprefix("v")
        self.assert_installed(self.install())

    def test_checksum_failure_preserves_previous_installation(self):
        self.assert_installed(self.install())
        before = self.binary.read_bytes()
        next(self.assets.glob(f"darwin/arm64/{VERSION}/*.tar.gz")).write_bytes(b"corrupt")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Checksum mismatch", result.stderr)
        self.assertEqual(self.binary.read_bytes(), before)
        self.assertEqual((self.bundle / "plugin/bin/dram").read_bytes(), before)

    def test_failed_download_preserves_previous_installation(self):
        self.assert_installed(self.install())
        before = self.binary.read_bytes()
        self.env["DRAM_VERSION"] = "v9.9.9"
        self.assertNotEqual(self.install().returncode, 0)
        self.assertEqual(self.binary.read_bytes(), before)

    def test_failed_executable_commit_restores_previous_bundle(self):
        self.assert_installed(self.install())
        before = self.binary.read_bytes()
        release_files(self.assets, "v1.2.4")
        self.env["DRAM_VERSION"] = "v1.2.4"
        mv = self.tools / "mv"
        mv.write_text('#!/bin/sh\nif [ "$1" = -f ]; then exit 1; fi\nexec /bin/mv "$@"\n')
        mv.chmod(0o755)
        self.assertNotEqual(self.install().returncode, 0)
        self.assertEqual(self.binary.read_bytes(), before)
        self.assertEqual((self.bundle / "plugin/bin/dram").read_bytes(), before)

    def test_rejects_unrecognized_install_directory(self):
        self.bundle.mkdir(parents=True)
        (self.bundle / "keep.txt").write_text("keep")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual((self.bundle / "keep.txt").read_text(), "keep")

    def test_rejects_unsupported_platform(self):
        self.platform("Linux", "riscv64")
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Unsupported architecture", result.stderr)
        self.assertFalse(self.bundle.exists())

    def test_rejects_malformed_inventory(self):
        (self.assets / "downloads.json").write_text('{"version":"../../unexpected"}')
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.binary.exists())


if __name__ == "__main__":
    unittest.main()
