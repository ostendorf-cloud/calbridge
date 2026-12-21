# SPDX-License-Identifier: Elastic-2.0
"""Tests of the privacy report check."""

import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_privacy  # noqa: E402

REPORT = """
hosting:
  provider: Example
  country: DE
logs:
  fields: [time, path]
  retention_days: 7
forms: []
third_parties: []
storage:
  - key: theme
    purpose: Remember the color mode
    duration: 1 year
    necessary: true
  - key: content_collection_<collection>
    purpose: Keep the index
    duration: Until cleared
    necessary: true
"""


class ParseTest(unittest.TestCase):
    def test_reads_lists_and_mappings(self) -> None:
        report = check_privacy.parse_yaml(REPORT)
        self.assertEqual(report["hosting"], {"provider": "Example", "country": "DE"})
        self.assertEqual(report["logs"], {"fields": ["time", "path"], "retention_days": "7"})
        self.assertEqual(report["forms"], [])
        storage = report["storage"]
        assert isinstance(storage, list)
        self.assertEqual(len(storage), 2)
        self.assertEqual(
            storage[0],
            {
                "key": "theme",
                "purpose": "Remember the color mode",
                "duration": "1 year",
                "necessary": True,
            },
        )

    def test_reads_the_origins_of_a_policy(self) -> None:
        manifest = check_privacy.parse_yaml(
            'csp:\n  connect: ["${api_url}", "https://a.example.com"]\n  wasm: true\n'
        )
        self.assertEqual(
            check_privacy.csp_origins(manifest), ["${api_url}", "https://a.example.com"]
        )
        self.assertEqual(check_privacy.csp_origins({}), [])


class ProblemsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.report = check_privacy.parse_yaml(REPORT)

    def test_accepts_a_report_that_matches(self) -> None:
        keys = {"theme": "apps/a/public/x.js", "content_collection_docs": "apps/b/nuxt.config.ts"}
        self.assertEqual(check_privacy.problems_for(self.report, {"landing": {}}, keys), [])

    def test_fails_on_an_origin_without_a_third_party(self) -> None:
        manifest = check_privacy.parse_yaml('csp:\n  img: ["https://cdn.example.com"]\n')
        problems = check_privacy.problems_for(self.report, {"landing": manifest}, {})
        self.assertEqual(len(problems), 1)
        self.assertIn("https://cdn.example.com", problems[0])

    def test_accepts_an_origin_with_a_third_party(self) -> None:
        report = dict(self.report, third_parties=[{"name": "CDN"}])
        manifest = check_privacy.parse_yaml('csp:\n  img: ["https://cdn.example.com"]\n')
        self.assertEqual(check_privacy.problems_for(report, {"landing": manifest}, {}), [])

    def test_fails_on_a_key_that_is_not_listed(self) -> None:
        problems = check_privacy.problems_for(self.report, {}, {"locale": "apps/a/nuxt.config.ts"})
        self.assertEqual(len(problems), 1)
        self.assertIn("locale", problems[0])

    def test_fails_on_a_missing_field(self) -> None:
        problems = check_privacy.problems_for({"hosting": {}}, {}, {})
        self.assertTrue(any("no forms" in problem for problem in problems))

    def test_fails_on_an_incomplete_storage_entry(self) -> None:
        report = dict(self.report, storage=[{"key": "theme"}])
        problems = check_privacy.problems_for(report, {}, {})
        self.assertEqual(len(problems), 3)


class ConfiguredKeysTest(unittest.TestCase):
    def test_reads_the_cookie_and_the_script_keys(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "apps/landing/public").mkdir(parents=True)
            (root / "apps/landing/nuxt.config.ts").write_text("cookieKey: 'site_locale',\n")
            (root / "apps/landing/public/t.js").write_text("window.localStorage.getItem('mode')\n")
            keys = check_privacy.configured_keys(root)
        self.assertEqual(set(keys), {"site_locale", "mode"})


class KeyListedTest(unittest.TestCase):
    def test_matches_a_placeholder(self) -> None:
        self.assertTrue(
            check_privacy.key_listed("content_collection_docs", ["content_collection_<collection>"])
        )
        self.assertFalse(check_privacy.key_listed("other", ["content_collection_<collection>"]))


class RepositoryTest(unittest.TestCase):
    def test_the_report_of_this_repository_passes(self) -> None:
        self.assertEqual(check_privacy.main(), 0)


if __name__ == "__main__":
    unittest.main()
