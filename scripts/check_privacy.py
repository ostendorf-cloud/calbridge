# SPDX-License-Identifier: Elastic-2.0
"""Checks privacy.yaml against what the two sites do.

Two rules:

1. Every origin that the content security policy of a site names, besides the site itself, has an
   entry in `third_parties`. The policy comes from `csp.connect` and `csp.img` in the manifest
   `build/<site>/static-server.yaml`. An entry that is a variable (`${name}`) is an address set
   when the image runs, so it counts as another origin.
2. Every storage key that the configuration of the apps names is in `storage`: the cookie of the
   language of the landing page (`cookieKey` in `apps/landing/nuxt.config.ts`) and the keys that
   the scripts in `apps/*/public` read from `localStorage` or `sessionStorage`. A key of the entry
   may have a placeholder in angle brackets, such as `<collection>`.

The file is read with a small reader for the part of YAML that privacy.yaml and the manifests
use: top level keys, lists of scalars and lists of mappings.

Usage:
    python scripts/check_privacy.py
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SITES = ("landing", "docs")
ORIGIN_LISTS = ("connect", "img")


def parse_scalar(text: str) -> object:
    """Reads one YAML scalar or inline list."""
    text = re.sub(r"\s+#.*$", "", text).strip()
    if text == "[]":
        return []
    if text.startswith("[") and text.endswith("]"):
        return [parse_scalar(part) for part in split_inline(text[1:-1])]
    if len(text) >= 2 and text[0] == text[-1] and text[0] in "'\"":
        return text[1:-1]
    if text in ("true", "false"):
        return text == "true"
    return text


def split_inline(text: str) -> list[str]:
    """Splits the inside of an inline list at commas that are not in quotes."""
    parts: list[str] = []
    current = ""
    quote = ""
    for char in text:
        if quote:
            current += char
            if char == quote:
                quote = ""
        elif char in "'\"":
            quote = char
            current += char
        elif char == ",":
            parts.append(current)
            current = ""
        else:
            current += char
    if current.strip():
        parts.append(current)
    return parts


def parse_yaml(text: str) -> dict[str, object]:
    """Reads a mapping of mappings, lists of scalars and lists of mappings, two spaces per level."""
    lines = [
        line.rstrip()
        for line in text.splitlines()
        if line.strip() and not line.lstrip().startswith("#")
    ]
    result, _ = parse_block(lines, 0, 0)
    return result


def parse_block(lines: list[str], start: int, indent: int) -> tuple[dict[str, object], int]:
    block: dict[str, object] = {}
    index = start
    while index < len(lines):
        line = lines[index]
        current = len(line) - len(line.lstrip())
        if current < indent:
            break
        if current > indent:
            raise ValueError(f"unexpected indent: {line!r}")
        key, _, rest = line.strip().partition(":")
        if rest.strip():
            block[key] = parse_scalar(rest)
            index += 1
            continue
        index += 1
        if index < len(lines) and lines[index].lstrip().startswith("- "):
            items, index = parse_list(lines, index, len(lines[index]) - len(lines[index].lstrip()))
            block[key] = items
        elif index < len(lines) and len(lines[index]) - len(lines[index].lstrip()) > indent:
            child, index = parse_block(lines, index, len(lines[index]) - len(lines[index].lstrip()))
            block[key] = child
        else:
            block[key] = None
    return block, index


def parse_list(lines: list[str], start: int, indent: int) -> tuple[list[object], int]:
    items: list[object] = []
    index = start
    while index < len(lines):
        line = lines[index]
        current = len(line) - len(line.lstrip())
        if current < indent or not line.lstrip().startswith("- "):
            break
        body = line.strip()[2:]
        if ":" in body and not body.startswith(("'", '"', "[")):
            entry: dict[str, object] = {}
            key, _, rest = body.partition(":")
            entry[key] = parse_scalar(rest)
            index += 1
            while index < len(lines):
                nxt = lines[index]
                if len(nxt) - len(nxt.lstrip()) != indent + 2 or nxt.lstrip().startswith("- "):
                    break
                k, _, v = nxt.strip().partition(":")
                entry[k] = parse_scalar(v)
                index += 1
            items.append(entry)
        else:
            items.append(parse_scalar(body))
            index += 1
    return items, index


def csp_origins(manifest: dict[str, object]) -> list[str]:
    """The sources that the manifest adds to the content security policy."""
    csp = manifest.get("csp")
    if not isinstance(csp, dict):
        return []
    origins: list[str] = []
    for name in ORIGIN_LISTS:
        value = csp.get(name)
        if isinstance(value, list):
            origins.extend(str(item) for item in value)
    return origins


def configured_keys(root: Path) -> dict[str, str]:
    """The storage keys the apps name, each with the file that names it."""
    keys: dict[str, str] = {}
    for config in sorted(root.glob("apps/*/nuxt.config.ts")):
        for match in re.finditer(r"cookieKey:\s*'([^']+)'", config.read_text()):
            keys[match.group(1)] = str(config.relative_to(root))
    for script in sorted(root.glob("apps/*/public/*.js")):
        pattern = r"(?:local|session)Storage\.(?:get|set|remove)Item\('([^']+)'"
        for match in re.finditer(pattern, script.read_text()):
            keys[match.group(1)] = str(script.relative_to(root))
    return keys


def key_listed(key: str, listed: list[str]) -> bool:
    """A listed key matches exactly, or as a pattern with a placeholder in angle brackets."""
    for entry in listed:
        pattern = (
            "^"
            + re.sub(r"<[^>]+>", ".+", re.escape(entry).replace("\\<", "<").replace("\\>", ">"))
            + "$"
        )
        if re.match(pattern, key):
            return True
    return False


def problems_for(
    report: dict[str, object], manifests: dict[str, dict[str, object]], keys: dict[str, str]
) -> list[str]:
    """Every difference between privacy.yaml and the sites."""
    problems: list[str] = []
    for field in ("hosting", "logs", "forms", "third_parties", "storage"):
        if field not in report:
            problems.append(f"privacy.yaml has no {field}")
    third_parties = report.get("third_parties")
    if not isinstance(third_parties, list):
        third_parties = []
        problems.append("privacy.yaml: third_parties is not a list")
    for site, manifest in sorted(manifests.items()):
        origins = csp_origins(manifest)
        if origins and not third_parties:
            problems.append(
                f"build/{site}/static-server.yaml names {', '.join(origins)} in its policy,"
                " and privacy.yaml has no third_parties entry"
            )
    storage = report.get("storage")
    if not isinstance(storage, list):
        storage = []
        problems.append("privacy.yaml: storage is not a list")
    listed = [str(entry.get("key", "")) for entry in storage if isinstance(entry, dict)]
    for entry in storage:
        if not isinstance(entry, dict):
            problems.append("privacy.yaml: a storage entry is no mapping")
            continue
        for field in ("key", "purpose", "duration", "necessary"):
            if field not in entry:
                problems.append(
                    f"privacy.yaml: storage entry {entry.get('key', '?')} has no {field}"
                )
    for key, source in sorted(keys.items()):
        if not key_listed(key, listed):
            problems.append(
                f"{source} names the storage key {key}, and privacy.yaml does not list it"
            )
    return problems


def main() -> int:
    report = parse_yaml((ROOT / "privacy.yaml").read_text())
    manifests = {
        site: parse_yaml((ROOT / "build" / site / "static-server.yaml").read_text())
        for site in SITES
    }
    problems = problems_for(report, manifests, configured_keys(ROOT))
    for problem in problems:
        print(f"check_privacy: {problem}", file=sys.stderr)
    if problems:
        return 1
    print("check_privacy: privacy.yaml matches the policies and the storage keys of both sites")
    return 0


if __name__ == "__main__":
    sys.exit(main())
