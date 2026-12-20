# SPDX-License-Identifier: Elastic-2.0
"""Tests of the commit range check, on a repository in a temporary directory."""

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_commits  # noqa: E402

IDENTITY = [
    "-c",
    "user.name=Jane Doe",
    "-c",
    "user.email=jane@example.com",
    "-c",
    "commit.gpgsign=false",
    "-c",
    "core.hooksPath=/dev/null",
]


def git(root: Path, *arguments: str) -> None:
    subprocess.run(["git", *IDENTITY, *arguments], cwd=root, check=True, capture_output=True)


def commit(root: Path, message: str) -> None:
    git(root, "commit", "--allow-empty", "-m", message)


class Range(unittest.TestCase):
    def repository(self, directory: str) -> Path:
        root = Path(directory)
        git(root, "init", "-b", "main")
        commit(root, "docs: start\n\nSigned-off-by: Jane Doe <jane@example.com>")
        git(root, "branch", "base")
        return root

    def test_a_good_commit_has_no_problem(self):
        with tempfile.TemporaryDirectory() as directory:
            root = self.repository(directory)
            commit(root, "feat: add a thing\n\nSigned-off-by: Jane Doe <jane@example.com>")
            for rule in check_commits.RULES.values():
                self.assertEqual(check_commits.check_range(root, "base", "HEAD", rule), [])

    def test_a_bad_subject_is_named_with_its_hash(self):
        with tempfile.TemporaryDirectory() as directory:
            root = self.repository(directory)
            commit(root, "add a thing\n\nSigned-off-by: Jane Doe <jane@example.com>")
            subjects = check_commits.check_range(
                root, "base", "HEAD", check_commits.RULES["subjects"]
            )
            signoff = check_commits.check_range(
                root, "base", "HEAD", check_commits.RULES["signoff"]
            )
        self.assertEqual(len(subjects), 1)
        self.assertIn("Conventional Commit", subjects[0])
        self.assertEqual(signoff, [])

    def test_a_commit_without_a_sign_off_fails_only_the_sign_off_rule(self):
        with tempfile.TemporaryDirectory() as directory:
            root = self.repository(directory)
            commit(root, "feat: add a thing")
            signoff = check_commits.check_range(
                root, "base", "HEAD", check_commits.RULES["signoff"]
            )
            subjects = check_commits.check_range(
                root, "base", "HEAD", check_commits.RULES["subjects"]
            )
        self.assertEqual(len(signoff), 1)
        self.assertIn("Signed-off-by", signoff[0])
        self.assertEqual(subjects, [])

    def test_an_unknown_base_is_a_finding(self):
        with tempfile.TemporaryDirectory() as directory:
            root = self.repository(directory)
            problems = check_commits.check_range(
                root, "no-such-ref", "HEAD", check_commits.RULES["subjects"]
            )
        self.assertEqual(len(problems), 1)
        self.assertIn("cannot read the range", problems[0])


if __name__ == "__main__":
    unittest.main()
