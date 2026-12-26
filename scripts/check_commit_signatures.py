# SPDX-License-Identifier: Elastic-2.0
"""Checks that GitHub reports every commit of a pull request as verified.

Usage:
    python scripts/check_commit_signatures.py

The pull request comes from the environment GitHub Actions sets: GITHUB_EVENT_NAME,
GITHUB_EVENT_PATH, GITHUB_REPOSITORY and GITHUB_TOKEN, plus GITHUB_API_URL when set. Outside
a pull request run the check has nothing to do: it says so and exits 0, so `task check` needs
no token locally. In a pull request run it looks at the commits of the event: their number and
the head must match what the API lists. Exits 1 when a commit is not verified, 2 when it cannot
check: no token, no repository, an unreadable event or API, or other commits than the event's.
"""

from __future__ import annotations

import json
import os
import sys
import urllib.error
import urllib.request
from collections.abc import Callable, Mapping

PAGE = 100
# The most commits of a pull request that GitHub lists.
LIMIT = 250
Fetch = Callable[[str], list[dict]]


def fetch_page(url: str, token: str) -> list[dict]:
    request = urllib.request.Request(
        url,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/vnd.github+json",
            "X-GitHub-Api-Version": "2022-11-28",
        },
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)


def list_commits(api: str, repository: str, number: int, fetch: Fetch) -> list[dict]:
    """Returns every commit of the pull request, page by page."""
    commits: list[dict] = []
    page = 1
    while True:
        url = f"{api}/repos/{repository}/pulls/{number}/commits?per_page={PAGE}&page={page}"
        batch = fetch(url)
        commits.extend(batch)
        if len(batch) < PAGE:
            return commits
        page += 1


def unverified(commits: list[dict]) -> list[str]:
    """Returns one line per commit GitHub does not report as verified."""
    problems = []
    for entry in commits:
        verification = entry.get("commit", {}).get("verification") or {}
        if verification.get("verified") is True:
            continue
        reason = verification.get("reason", "unknown")
        problems.append(f"{entry.get('sha', '')[:12]}: not verified, GitHub says {reason}")
    return problems


def mismatch(commits: list[dict], head: str, count: int) -> str:
    """Why the listed commits are not those of the event, or an empty string."""
    if count > LIMIT:
        return (
            f"the pull request has {count} commits and GitHub lists only {LIMIT}: "
            "squash commits or split the pull request"
        )
    if len(commits) != count or head not in [entry.get("sha") for entry in commits]:
        return (
            f"GitHub lists {len(commits)} commits, the event has {count} with the head "
            f"{head[:12]}: the pull request changed, see the run of its newest commit or "
            "push again"
        )
    return ""


def read_event(path: str) -> tuple[int, str, int] | None:
    """The number, the head and the commit count of the pull request of the event, or None."""
    try:
        with open(path, encoding="utf-8") as handle:
            pull_request = json.load(handle)["pull_request"]
        return (
            int(pull_request["number"]),
            str(pull_request["head"]["sha"]),
            int(pull_request["commits"]),
        )
    except OSError, ValueError, KeyError, TypeError:
        return None


def cannot_check(reason: str) -> int:
    print(f"check commit signatures: {reason}", file=sys.stderr)
    return 2


def run(environment: Mapping[str, str], fetch: Fetch | None = None) -> int:
    if environment.get("GITHUB_EVENT_NAME") != "pull_request":
        print("check commit signatures: skipped, this is not a pull request run")
        return 0
    event = read_event(environment.get("GITHUB_EVENT_PATH", ""))
    if event is None:
        return cannot_check("cannot read the pull request from the event")
    number, head, count = event
    token = environment.get("GITHUB_TOKEN", "")
    repository = environment.get("GITHUB_REPOSITORY", "")
    if not token or not repository:
        return cannot_check("GITHUB_TOKEN or GITHUB_REPOSITORY is not set")
    api = environment.get("GITHUB_API_URL", "https://api.github.com").rstrip("/")
    if fetch is None:

        def fetch(url: str) -> list[dict]:
            return fetch_page(url, token)

    try:
        commits = list_commits(api, repository, number, fetch)
    except (urllib.error.URLError, ValueError) as error:
        return cannot_check(f"cannot read the commits: {error}")
    reason = mismatch(commits, head, count)
    if reason:
        return cannot_check(reason)
    problems = unverified(commits)
    for problem in problems:
        print(f"check commit signatures: {problem}", file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(run(os.environ))
