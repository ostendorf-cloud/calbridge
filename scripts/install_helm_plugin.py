# SPDX-License-Identifier: Elastic-2.0
"""Installs the helm-unittest plugin at a pinned version into a directory of the work area.

The archive of the release is checked against a SHA-256 value written in this
file before anything is unpacked. The plugin goes to the directory in
HELM_PLUGINS, not to the Helm directory of the user.

Usage:
    python scripts/install_helm_plugin.py
"""

from __future__ import annotations

import hashlib
import io
import os
import platform
import sys
import tarfile
import urllib.request
from collections.abc import Callable
from pathlib import Path

VERSION = "1.3.0"
URL = "https://github.com/helm-unittest/helm-unittest/releases/download/v{version}/helm-unittest-{platform}-{version}.tgz"
# SHA-256 of the release archives of VERSION, by platform name of the release.
CHECKSUMS = {
    "linux-amd64": "086174ce86e866266a70d1144764a8eac7dc04b9825141df09df0900773b040a",
    "linux-arm64": "166bb056a03bd3d06bd7621157c01a3d386b17461a0a0f776311fe2670346e52",
    "macos-amd64": "e2d5c73ee7d09b26676ea4470777ee2aeaa59d12600551a20fef14a1a5d8de08",
    "macos-arm64": "8935d30523bcfe29775ea0a42aa2a3947cc409a5a9037a92b2aaaa2430bfd5c4",
}
PLUGIN_NAME = "unittest"

Fetch = Callable[[str], bytes]


def platform_name(system: str, machine: str) -> str:
    """Maps the system and the machine to the platform name of the release archives."""
    os_name = {"Linux": "linux", "Darwin": "macos"}.get(system)
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(
        machine.lower()
    )
    if not os_name or not arch or f"{os_name}-{arch}" not in CHECKSUMS:
        raise ValueError(f"no helm-unittest release for {system} {machine}")
    return f"{os_name}-{arch}"


def installed(plugins: Path) -> bool:
    """Whether the plugin of the pinned version is already in place."""
    manifest = plugins / PLUGIN_NAME / "plugin.yaml"
    return manifest.is_file() and f'version: "{VERSION}"' in manifest.read_text()


def unpack(data: bytes, target: Path) -> None:
    """Unpacks the archive into target and refuses a member that would leave it."""
    root = target.resolve()
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        for member in archive.getmembers():
            destination = (target / member.name).resolve()
            if not destination.is_relative_to(root) or not (member.isfile() or member.isdir()):
                raise ValueError(f"the archive holds an unsafe entry: {member.name}")
        archive.extractall(target, filter="data")


def install(plugins: Path, plat: str, fetch: Fetch) -> bool:
    """Installs the plugin. Returns False when it was already there."""
    if installed(plugins):
        return False
    data = fetch(URL.format(version=VERSION, platform=plat))
    actual = hashlib.sha256(data).hexdigest()
    if actual != CHECKSUMS[plat]:
        raise ValueError(f"the checksum of the archive is {actual}, expected {CHECKSUMS[plat]}")
    target = plugins / PLUGIN_NAME
    target.mkdir(parents=True, exist_ok=True)
    unpack(data, target)
    return True


def download(url: str) -> bytes:
    with urllib.request.urlopen(url, timeout=120) as response:  # noqa: S310
        return response.read()


def main() -> int:
    directory = os.environ.get("HELM_PLUGINS", "")
    if not directory:
        print("install_helm_plugin: set HELM_PLUGINS to the plugin directory", file=sys.stderr)
        return 2
    try:
        plat = platform_name(platform.system(), platform.machine())
        changed = install(Path(directory), plat, download)
    except (ValueError, OSError, tarfile.TarError) as error:
        print(f"install_helm_plugin: {error}", file=sys.stderr)
        return 1
    print("helm-unittest installed" if changed else "helm-unittest is already installed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
