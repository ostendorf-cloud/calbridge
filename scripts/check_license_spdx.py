# SPDX-License-Identifier: Elastic-2.0
"""Checks that the SPDX identifier of every covered file names the license in LICENSE.

check_license_headers.py accepts a header that names another license. This script closes
that gap. It exits 0 when every file matches, 1 when a file does not or the set is
empty, and 2 when LICENSE is missing or not recognized.

The files come from scripts/license_files.py, the same list the presence check uses.
The identifier is derived from the opening lines of LICENSE through a pinned table.

What it cannot catch: a LICENSE that is wrong itself, a license text edited below its
opening lines, and files outside the covered set.
"""

from __future__ import annotations

import sys
from collections.abc import Sequence
from pathlib import Path

import license_files


def check_files(root: Path, files: Sequence[str], expected: str) -> list[str]:
    """Returns one message per file whose header does not name the expected license."""
    problems = []
    for file in files:
        try:
            with (root / file).open(encoding="utf-8", errors="replace") as handle:
                found = license_files.find_identifier(handle.read())
        except OSError as error:
            problems.append(f"{file}: {error}")
            continue
        if found is None:
            problems.append(f"{file}: no SPDX-License-Identifier line in the first 5 lines")
        elif found != expected:
            problems.append(f"{file}: names '{found}', LICENSE is {expected}")
    return problems


def main(argv: Sequence[str], root: Path | None = None) -> int:
    if argv:
        print("usage: check_license_spdx.py", file=sys.stderr)
        return 2
    base = Path(__file__).resolve().parent.parent if root is None else root
    license_path = base / "LICENSE"
    if not license_path.is_file():
        print(f"LICENSE not found at {license_path}", file=sys.stderr)
        return 2
    expected, first, second = license_files.identify(license_path.read_text(encoding="utf-8"))
    if expected is None:
        print(f"LICENSE is not recognized: opens with '{first}' / '{second}'.", file=sys.stderr)
        print("Add its SPDX identifier to the table in scripts/license_files.py.", file=sys.stderr)
        return 2

    files = license_files.covered_files(base)
    if not files:
        print("no file matched scripts/license_files.py, nothing was checked", file=sys.stderr)
        return 1
    problems = check_files(base, files, expected)
    if problems:
        for problem in problems:
            print(problem, file=sys.stderr)
        print(
            f"{len(problems)} of {len(files)} file(s) do not carry"
            f" SPDX-License-Identifier: {expected}",
            file=sys.stderr,
        )
        return 1
    print(f"{len(files)} file(s) carry SPDX-License-Identifier: {expected}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
