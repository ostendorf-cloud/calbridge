# SPDX-License-Identifier: Elastic-2.0
"""The one place that names which files carry an SPDX line, and how the line looks.

The tasks check:license-headers and check:license-spdx and the fixing task
fix:license-headers all read the file set from here, so the presence check and the
identifier check cannot cover different files. The file is the same in every
repository of the owner. Only EXEMPT_PATHS differs.

Covered: the files of a type that takes a comment on its first lines, listed by git
(tracked files and new files that are not ignored). Not covered, on purpose:

- types without a comment or where a comment changes behavior: JSON, lockfiles,
  Markdown, plain text, SVG, images, golden files, license texts, `.yml` files of
  the documentation content
- generated files that name themselves in their first lines
- empty files
- directories named testdata, node_modules or vendor
- the paths in EXEMPT_PATHS, each with its reason
"""

from __future__ import annotations

import re
import subprocess
from pathlib import Path

# Paths that stay without a header, a directory prefix or a file. One reason each.
EXEMPT_PATHS: tuple[str, ...] = (
    # The legal texts of the site are content and not part of the license, see NOTICE.
    "apps/landing/app/legal",
)

HEAD_LINES = 5

STYLE_BY_SUFFIX = {
    ".go": "//",
    ".ts": "//",
    ".js": "//",
    ".mjs": "//",
    ".sql": "--",
    ".py": "#",
    ".yaml": "#",
    ".css": "/*",
    ".vue": "<!--",
    ".tpl": "{{/*",
}
STYLE_BY_NAME = {"Containerfile": "#", "commit-msg": "#"}
NOT_COVERED_NAMES = ("pnpm-lock.yaml",)
SKIPPED_DIRECTORIES = ("testdata", "node_modules", "vendor")

SPDX = re.compile(r"SPDX-License-Identifier:[ \t]*([A-Za-z0-9.+-]+)")
GENERATED = re.compile(r"code generated|do not edit|@generated|auto-?generated", re.IGNORECASE)
CODING_COOKIE = re.compile(r"^[ \t\f]*#.*?coding[:=]")
DIRECTIVE = re.compile(r"^#[ \t]*(syntax|escape|check)[ \t]*=", re.IGNORECASE)

PERMISSION = "Permission is hereby granted, free of charge, to any person obtaining a copy"
CONDITION = "the above copyright notice and this permission notice shall be included"


def exempt(path: str) -> bool:
    """True when the path is in EXEMPT_PATHS."""
    return any(path == entry or path.startswith(entry.rstrip("/") + "/") for entry in EXEMPT_PATHS)


def style_of(path: str) -> str | None:
    """Returns the comment style of the file type, or None when the type is not covered."""
    parts = path.split("/")
    name = parts[-1]
    if name in NOT_COVERED_NAMES or any(part in SKIPPED_DIRECTORIES for part in parts[:-1]):
        return None
    if exempt(path):
        return None
    if name in STYLE_BY_NAME:
        return STYLE_BY_NAME[name]
    style = STYLE_BY_SUFFIX.get(Path(name).suffix)
    directories = parts[:-1]
    if (
        style == "#"
        and name.endswith(".yaml")
        and "charts" in directories
        and "templates" in directories[directories.index("charts") :]
    ):
        return "helm"
    return style


def head_of(text: str) -> list[str]:
    return text.splitlines()[:HEAD_LINES]


def find_identifier(text: str) -> str | None:
    """Returns the identifier of the first SPDX line in the first lines, or None."""
    for line in head_of(text):
        match = SPDX.search(line)
        if match:
            return match[1]
    return None


def is_generated(text: str) -> bool:
    return any(GENERATED.search(line) for line in head_of(text))


def header_text(style: str, identifier: str) -> str:
    """Returns the header lines for a style, with the blank line that line comments need."""
    line = f"SPDX-License-Identifier: {identifier}"
    return {
        "#": f"# {line}\n",
        "//": f"// {line}\n\n",
        "--": f"-- {line}\n\n",
        "/*": f"/* {line} */\n",
        "<!--": f"<!-- {line} -->\n",
        "{{/*": f"{{{{/* {line} */}}}}\n",
        "helm": f"{{{{- /* {line} */ -}}}}\n",
    }[style]


def with_header(text: str, style: str, identifier: str) -> str:
    """Returns the text with the header on its first line the file type allows.

    A shebang, a Python coding line and the parser directives of a Containerfile have to
    stay first, so the header goes after them.
    """
    lines = text.splitlines(keepends=True)
    index = 0
    if lines and lines[0].startswith("#!"):
        index = 1
    if style == "#" and index < len(lines):
        if CODING_COOKIE.match(lines[index]) and index < 2:
            index += 1
        while index < len(lines) and DIRECTIVE.match(lines[index]):
            index += 1
    header = header_text(style, identifier)
    if "\r\n" in text:
        header = header.replace("\n", "\r\n")
    return "".join(lines[:index]) + header + "".join(lines[index:])


def listed_files(root: Path) -> list[str]:
    """Returns the files git lists: tracked ones and new ones that are not ignored."""
    result = subprocess.run(
        ["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z"],
        cwd=root,
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
    )
    return sorted(set(path for path in result.stdout.split("\0") if path))


def covered_files(root: Path) -> list[str]:
    """Returns the files that have to carry the header, as paths relative to root."""
    found = []
    for path in listed_files(root):
        full = root / path
        if style_of(path) is None or not full.is_file() or full.is_symlink():
            continue
        text = full.read_text(encoding="utf-8", errors="replace")
        if text.strip() and not is_generated(text):
            found.append(path)
    return found


def flatten(text: str) -> str:
    """Whitespace squeezed to single spaces, so a wrapped sentence still matches."""
    return re.sub(r" +", " ", re.sub(r"[\n\t]", " ", text))


def is_mit(text: str, first: str) -> bool:
    """True for the MIT text in its common forms, false for look-alikes."""
    if first == "MIT No Attribution":
        return False
    top = flatten("\n".join(text.split("\n")[:10]))
    everything = flatten(text).lower()
    return PERMISSION in top and CONDITION in everything and "good, not evil" not in everything


def identify(license_text: str) -> tuple[str | None, str, str]:
    """Returns the SPDX identifier of a license text, or None, and its two opening lines.

    The table is pinned. A text that is not in it is an error, never a guess, so a new
    license in a repository means a new row here.
    """
    text = license_text.replace("\r", "")
    opening = [line.strip() for line in text.split("\n") if line.strip()][:2]
    first = opening[0] if opening else ""
    second = opening[1] if len(opening) > 1 else ""
    if first == "Apache License":
        return ("Apache-2.0" if second == "Version 2.0, January 2004" else None), first, second
    if first == "Elastic License 2.0":
        return "Elastic-2.0", first, second
    return ("MIT" if is_mit(text, first) else None), first, second
