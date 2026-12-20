# SPDX-License-Identifier: Elastic-2.0
"""Checks a commit message against the commit rules.

check() returns one line per problem. check_subject() and check_signoff() are its two
halves. scripts/check_commits.py runs them over a range of commits.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

SUBJECT_LIMIT = 72

EMPTY = "the message is empty"

TYPES = (
    "feat",
    "fix",
    "docs",
    "test",
    "refactor",
    "perf",
    "build",
    "ci",
    "chore",
    "revert",
)

SUBJECT = re.compile(r"^(?:" + "|".join(TYPES) + r")(?:\([a-z0-9._/-]+\))?!?: \S.*$")

# Subjects git writes itself keep their form.
GENERATED_PREFIXES = ("Merge ", "fixup! ", "squash! ", "amend! ")

SIGN_OFF = re.compile(r"^Signed-off-by: .+ <.+@.+>$", re.MULTILINE)

ATTRIBUTION = re.compile(
    r"^co-authored-by:.*(?:claude|anthropic|copilot|codex|openai|cursor|gemini)",
    re.IGNORECASE | re.MULTILINE,
)

GENERATED_BY = re.compile(
    r"^\W*generated (?:with|by) \[?(?:claude|codex|copilot|cursor|gemini|chatgpt)\b"
    r"|noreply@anthropic\.com|claude\.ai/code|claude\.com/claude-code",
    re.IGNORECASE | re.MULTILINE,
)

SCISSORS = "# ------------------------ >8 ------------------------"


def strip_comments(raw: str) -> str:
    """Returns the message without comment lines and the scissors section."""
    lines = []
    for line in raw.splitlines():
        if line == SCISSORS:
            break
        if line.startswith("#"):
            continue
        lines.append(line)
    return "\n".join(lines)


def check_signoff(raw: str) -> list[str]:
    """Returns the problem of a message without a Signed-off-by line, if any."""
    if SIGN_OFF.search(strip_comments(raw)):
        return []
    return ["the Signed-off-by line is missing, commit with -s"]


def check(raw: str) -> list[str]:
    """Returns every problem of a commit message, the sign-off included."""
    problems = check_subject(raw)
    if problems == [EMPTY]:
        return problems
    return problems + check_signoff(raw)


def check_subject(raw: str) -> list[str]:
    """Returns the problems of a commit message except the sign-off."""
    message = strip_comments(raw)
    subject = next((line for line in message.splitlines() if line.strip()), "")
    if not subject:
        return [EMPTY]

    problems = []
    lines = message.strip("\n").splitlines()
    if len(lines) > 1 and lines[1].strip():
        problems.append("the line after the subject is not empty")
    if not subject.startswith(GENERATED_PREFIXES):
        if not SUBJECT.match(subject):
            problems.append(
                "the subject is not a Conventional Commit: <type>(<scope>): <what changed>"
            )
        if len(subject) > SUBJECT_LIMIT:
            problems.append(
                f"the subject has {len(subject)} characters, at most {SUBJECT_LIMIT} are allowed"
            )
        if subject.endswith("."):
            problems.append("the subject ends with a full stop")

    if ATTRIBUTION.search(message):
        problems.append("the message carries an attribution trailer for an AI tool")
    if GENERATED_BY.search(message):
        problems.append("the message carries a generated-by marker or a link to an AI product")
    return problems


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("commit-msg: expected the path of the message file", file=sys.stderr)
        return 2
    try:
        raw = Path(argv[1]).read_text(encoding="utf-8", errors="replace")
    except OSError as error:
        print(f"commit-msg: cannot read the message file: {error}", file=sys.stderr)
        return 2
    problems = check(raw)
    for problem in problems:
        print(f"commit-msg: {problem}", file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
