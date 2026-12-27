# SPDX-License-Identifier: Elastic-2.0
"""Tests of the helm plugin installer, with the download replaced."""

import hashlib
import io
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import install_helm_plugin as installer  # noqa: E402


def archive(members: dict[str, bytes]) -> bytes:
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w:gz") as tar:
        for name, content in members.items():
            info = tarfile.TarInfo(name)
            info.size = len(content)
            tar.addfile(info, io.BytesIO(content))
    return buffer.getvalue()


MANIFEST = f'name: "unittest"\nversion: "{installer.VERSION}"\n'.encode()


class PlatformTest(unittest.TestCase):
    def test_maps_the_supported_platforms(self) -> None:
        self.assertEqual(installer.platform_name("Linux", "x86_64"), "linux-amd64")
        self.assertEqual(installer.platform_name("Linux", "aarch64"), "linux-arm64")
        self.assertEqual(installer.platform_name("Darwin", "arm64"), "macos-arm64")

    def test_refuses_another_platform(self) -> None:
        with self.assertRaises(ValueError):
            installer.platform_name("Windows", "AMD64")


class InstallTest(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.plugins = Path(tmp.name)
        self.data = archive({"plugin.yaml": MANIFEST, "untt-linux-amd64": b"binary"})
        self.original = dict(installer.CHECKSUMS)
        installer.CHECKSUMS["linux-amd64"] = hashlib.sha256(self.data).hexdigest()
        self.addCleanup(installer.CHECKSUMS.update, self.original)

    def test_installs_a_download_that_matches_the_checksum(self) -> None:
        urls: list[str] = []

        def fetch(url: str) -> bytes:
            urls.append(url)
            return self.data

        self.assertTrue(installer.install(self.plugins, "linux-amd64", fetch))
        self.assertTrue((self.plugins / "unittest" / "untt-linux-amd64").is_file())
        self.assertTrue(installer.installed(self.plugins))
        self.assertIn(f"/v{installer.VERSION}/helm-unittest-linux-amd64-", urls[0])

    def test_a_second_run_downloads_nothing(self) -> None:
        installer.install(self.plugins, "linux-amd64", lambda url: self.data)

        def fetch(url: str) -> bytes:
            raise AssertionError("downloaded again")

        self.assertFalse(installer.install(self.plugins, "linux-amd64", fetch))

    def test_a_wrong_checksum_unpacks_nothing(self) -> None:
        with self.assertRaises(ValueError):
            installer.install(self.plugins, "linux-amd64", lambda url: self.data + b"x")
        self.assertFalse((self.plugins / "unittest").exists())

    def test_an_entry_that_leaves_the_directory_is_refused(self) -> None:
        evil = archive({"../evil": b"x"})
        installer.CHECKSUMS["linux-amd64"] = hashlib.sha256(evil).hexdigest()
        with self.assertRaises(ValueError):
            installer.install(self.plugins, "linux-amd64", lambda url: evil)
        self.assertFalse((self.plugins / "evil").exists())

    def test_another_version_is_not_taken_for_installed(self) -> None:
        manifest = self.plugins / "unittest" / "plugin.yaml"
        manifest.parent.mkdir()
        manifest.write_text('version: "0.0.1"\n')
        self.assertFalse(installer.installed(self.plugins))


if __name__ == "__main__":
    unittest.main()
