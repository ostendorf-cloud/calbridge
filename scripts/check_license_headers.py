# SPDX-License-Identifier: Elastic-2.0
"""Checks that every source file starts with an SPDX line, or writes the missing lines.

Usage:
    python scripts/check_license_headers.py
    python scripts/check_license_headers.py --fix

Without an argument the script only reads. It prints one line for each file that lacks
the SPDX line in its first five lines and exits 1. With --fix it adds the line, in the
comment style of the file type, with the identifier of LICENSE, and exits 0. Exits 2
when the usage is wrong or LICENSE is missing or not recognized.

The file set is scripts/license_files.py. An empty set fails instead of passing. This
check looks for the line only. check_license_spdx.py checks that it names the license.
"""

from __future__ import annotations

import sys
from collections.abc import Sequence
from pathlib import Path

import license_files


def missing_header(root: Path, files: Sequence[str]) -> list[str]:
    """Returns the files without an SPDX line in their first lines."""
    missing = []
    for file in files:
        with (root / file).open(encoding="utf-8", errors="replace", newline="") as handle:
            text = handle.read()
        if license_files.find_identifier(text) is None:
            missing.append(file)
    return missing


def add_headers(root: Path, files: Sequence[str], identifier: str) -> None:
    for file in files:
        path = root / file
        with path.open(encoding="utf-8", newline="") as handle:
            text = handle.read()
        style = license_files.style_of(file)
        if style is None:
            continue
        with path.open("w", encoding="utf-8", newline="") as handle:
            handle.write(license_files.with_header(text, style, identifier))


def main(argv: Sequence[str], root: Path | None = None) -> int:
    if list(argv) not in ([], ["--fix"]):
        print("usage: check_license_headers.py [--fix]", file=sys.stderr)
        return 2
    base = Path(__file__).resolve().parent.parent if root is None else root
    license_path = base / "LICENSE"
    if not license_path.is_file():
        print(f"LICENSE not found at {license_path}", file=sys.stderr)
        return 2
    identifier, first, second = license_files.identify(license_path.read_text(encoding="utf-8"))
    if identifier is None:
        print(f"LICENSE is not recognized: opens with '{first}' / '{second}'.", file=sys.stderr)
        return 2

    files = license_files.covered_files(base)
    if not files:
        print("no file matched scripts/license_files.py, nothing was checked", file=sys.stderr)
        return 1
    missing = missing_header(base, files)
    if argv:
        add_headers(base, missing, identifier)
        print(f"{len(missing)} of {len(files)} file(s) got SPDX-License-Identifier: {identifier}")
        return 0
    for file in missing:
        print(f"{file}: no SPDX-License-Identifier line in the first 5 lines", file=sys.stderr)
    if missing:
        print(f"{len(missing)} of {len(files)} file(s) lack the SPDX line", file=sys.stderr)
        return 1
    print(f"{len(files)} file(s) carry an SPDX line")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
