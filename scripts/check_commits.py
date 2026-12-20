# SPDX-License-Identifier: Elastic-2.0
"""Checks the commit messages of a range against one commit rule.

Usage:
    python scripts/check_commits.py subjects <base> <head>
    python scripts/check_commits.py signoff <base> <head>

"subjects" checks the Conventional Commit form and the other message rules. "signoff"
checks the Signed-off-by line. Merge commits are skipped.
"""

from __future__ import annotations

import subprocess
import sys
from collections.abc import Callable
from pathlib import Path

import commit_msg

ROOT = Path(__file__).resolve().parent.parent

RULES: dict[str, Callable[[str], list[str]]] = {
    "subjects": commit_msg.check_subject,
    "signoff": commit_msg.check_signoff,
}


def git(root: Path, *arguments: str) -> str:
    result = subprocess.run(
        ["git", *arguments], cwd=root, check=True, capture_output=True, text=True
    )
    return result.stdout


def check_range(root: Path, base: str, head: str, rule: Callable[[str], list[str]]) -> list[str]:
    """Returns one line per problem the rule finds in the commits of base..head."""
    try:
        commits = git(root, "rev-list", "--no-merges", f"{base}..{head}").split()
    except subprocess.CalledProcessError as error:
        return [f"cannot read the range {base}..{head}: {error.stderr.strip()}"]
    problems = []
    for commit in commits:
        message = git(root, "log", "-1", "--format=%B", commit)
        for problem in rule(message):
            problems.append(f"{commit[:12]}: {problem}")
    return problems


def main(argv: list[str]) -> int:
    if len(argv) != 4 or argv[1] not in RULES:
        print("usage: check_commits.py subjects|signoff <base> <head>", file=sys.stderr)
        return 2
    problems = check_range(ROOT, argv[2], argv[3], RULES[argv[1]])
    for problem in problems:
        print(f"check commit {argv[1]}: {problem}", file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
