# SPDX-License-Identifier: Elastic-2.0
"""Tests of the spelling check: the table, identifiers, markers, exemptions and the exit codes."""

import contextlib
import io
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_spelling  # noqa: E402

# The exempt paths differ per repository. The tests use their own list.
TEST_EXEMPT = ("docs/de/", "apps/*/i18n/locales/de-*", "scripts/check_spelling.py")
PATCH_EXEMPT = mock.patch.object(check_spelling, "EXEMPT_PATHS", TEST_EXEMPT)


def make_repository(root: Path, files: dict[str, str]) -> None:
    subprocess.run(["git", "init", "--quiet"], cwd=root, check=True)
    for name, content in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8", newline="")


def suggestions(line: str) -> list[tuple[str, str]]:
    result = check_spelling.find_in_line(line)
    return [(found, suggested) for _, found, suggested in result]


class Table(unittest.TestCase):
    def test_the_forms_of_the_owner_decision(self):
        cases = {
            "licence": "license",
            "organisation": "organization",
            "behaviour": "behavior",
            "colour": "color",
            "centre": "center",
            "favour": "favor",
            "honour": "honor",
            "labelled": "labeled",
            "cancelled": "canceled",
            "organise": "organize",
            "recognise": "recognize",
            "analyse": "analyze",
            "programme": "program",
            "catalogue": "catalog",
            "grey": "gray",
            "defence": "defense",
            "artefact": "artifact",
            "fulfil": "fulfill",
        }
        for british, american in cases.items():
            with self.subTest(british):
                self.assertEqual(check_spelling.BRITISH[british], american)

    def test_inflections(self):
        cases = {
            "colours": "colors",
            "coloured": "colored",
            "colouring": "coloring",
            "colourful": "colorful",
            "organised": "organized",
            "organising": "organizing",
            "organisation": "organization",
            "organisations": "organizations",
            "organiser": "organizer",
            "analysed": "analyzed",
            "analysing": "analyzing",
            "licences": "licenses",
            "centred": "centered",
            "cancelling": "canceling",
            "travellers": "travelers",
            "fulfilment": "fulfillment",
            "catalogues": "catalogs",
        }
        for british, american in cases.items():
            with self.subTest(british):
                self.assertEqual(check_spelling.BRITISH[british], american)

    def test_correct_american_forms_are_not_in_the_table(self):
        words = ("color", "organization", "license", "analyses")
        for word in words + ("canceled", "cancellation"):
            with self.subTest(word):
                self.assertNotIn(word, check_spelling.BRITISH)

    def test_no_entry_maps_a_word_to_itself(self):
        for british, american in check_spelling.BRITISH.items():
            self.assertNotEqual(british, american)


class Lines(unittest.TestCase):
    def test_the_case_of_the_word_is_kept(self):
        self.assertEqual(suggestions("Colour"), [("Colour", "Color")])
        self.assertEqual(suggestions("COLOUR"), [("COLOUR", "COLOR")])
        self.assertEqual(suggestions("colour"), [("colour", "color")])

    def test_identifiers_are_split(self):
        self.assertEqual(suggestions("LicenceSection"), [("Licence", "License")])
        self.assertEqual(suggestions("getColour()"), [("Colour", "Color")])
        self.assertEqual(suggestions("licence_file"), [("licence", "license")])
        self.assertEqual(suggestions("organise-all"), [("organise", "organize")])
        self.assertEqual(suggestions("LICENCE_KEY"), [("LICENCE", "LICENSE")])

    def test_a_longer_word_is_not_a_match(self):
        found = suggestions("colourless greyhound")
        self.assertEqual(found, [("colourless", "colorless")])

    def test_american_text_has_no_finding(self):
        self.assertEqual(suggestions("The color and the license of the team."), [])

    def test_column_is_one_based(self):
        self.assertEqual(check_spelling.find_in_line("ab colour")[0][0], 4)

    def test_a_marker_with_a_reason_exempts_the_line(self):
        self.assertEqual(suggestions("colour: red  # spelling-ok: key of the API"), [])
        marker = "spelling-ok: name of a library"
        self.assertEqual(suggestions(f"<!-- {marker} --> colour"), [])
        self.assertEqual(suggestions(f"colour <!-- {marker} -->"), [])

    def test_a_marker_exempts_the_whole_line(self):
        self.assertEqual(suggestions("colour # spelling-ok: the key is colour"), [])

    def test_a_marker_without_a_reason_does_not_exempt(self):
        self.assertEqual(suggestions("colour # spelling-ok:"), [("colour", "color")])
        problems = check_spelling.scan_text("a.py", "x = 1  # spelling-ok:\n")
        self.assertEqual(problems, ["a.py:1: spelling-ok needs a reason"])


class Json(unittest.TestCase):
    def test_the_key_is_not_checked_but_the_value_is(self):
        text = '{\n  "licence": "The licence",\n  "colour": {\n    "a": "ok"\n  }\n}\n'
        problems = check_spelling.scan_text("en.json", text)
        self.assertEqual(problems, ['en.json:2:19: "licence" -> "license"'])

    def test_the_key_of_a_translation_call_is_not_checked(self):
        self.assertEqual(suggestions("{{ t('licence.title') }}"), [])
        self.assertEqual(suggestions('$t("licence.title")'), [])
        found = suggestions("{{ t('licence.title') }} colour")
        self.assertEqual(found, [("colour", "color")])

    def test_the_function_of_github_actions_is_not_checked(self):
        self.assertEqual(suggestions("if: ${{ !cancelled() }}"), [])
        found = suggestions("let cancelled = false")
        self.assertEqual(found, [("cancelled", "canceled")])

    def test_other_files_check_the_key(self):
        problems = check_spelling.scan_text("en.yaml", "licence: x\n")
        self.assertEqual(problems, ['en.yaml:1:1: "licence" -> "license"'])


class Paths(unittest.TestCase):
    def setUp(self):
        PATCH_EXEMPT.start()
        self.addCleanup(PATCH_EXEMPT.stop)

    def test_exempt_paths(self):
        self.assertTrue(check_spelling.exempt("docs/de/index.md"))
        self.assertTrue(check_spelling.exempt("apps/web/i18n/locales/de-DE.json"))
        self.assertTrue(check_spelling.exempt("scripts/check_spelling.py"))
        self.assertFalse(check_spelling.exempt("docs/index.md"))
        self.assertFalse(check_spelling.exempt("docs/develop/index.md"))
        self.assertFalse(check_spelling.exempt("apps/web/i18n/locales/en.json"))

    def test_skipped_files(self):
        self.assertTrue(check_spelling.skipped("pnpm-lock.yaml", "x"))
        self.assertTrue(check_spelling.skipped("a/LICENSE", "x"))
        self.assertTrue(check_spelling.skipped("a/LICENSE.md", "x"))
        self.assertTrue(check_spelling.skipped("a/node_modules/b/c.js", "x"))
        header = "// Code generated by x. DO NOT EDIT.\n"
        self.assertTrue(check_spelling.skipped("a.go", header))
        self.assertFalse(check_spelling.skipped("a.go", "package a\n"))


class Run(unittest.TestCase):
    def setUp(self):
        PATCH_EXEMPT.start()
        self.addCleanup(PATCH_EXEMPT.stop)

    def run_main(self, files: dict[str, str]) -> tuple[int, str, str]:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, files)
            out, err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                code = check_spelling.main([], root=root)
            return code, out.getvalue(), err.getvalue()

    def test_clean_repository(self):
        code, out, _ = self.run_main({"README.md": "The color of the license.\n"})
        self.assertEqual(code, 0)
        self.assertIn("1 file(s)", out)

    def test_a_finding_reports_file_line_and_suggestion(self):
        code, _, err = self.run_main({"README.md": "ok\nThe colour.\n"})
        self.assertEqual(code, 1)
        self.assertIn('README.md:2:5: "colour" -> "color"', err)

    def test_an_exempt_german_page_is_not_read(self):
        code, _, _ = self.run_main({"docs/de/a.md": "colour\n", "README.md": "fine\n"})
        self.assertEqual(code, 0)

    def test_nothing_to_read_fails(self):
        code, _, err = self.run_main({"docs/de/a.md": "colour\n"})
        self.assertEqual(code, 1)
        self.assertIn("nothing was checked", err)

    def test_an_argument_is_a_usage_error(self):
        self.assertEqual(check_spelling.main(["--fix"]), 2)

    def test_the_script_has_no_fix_mode(self):
        source = (ROOT / "scripts" / "check_spelling.py").read_text(encoding="utf-8")
        self.assertNotIn("write_text", source)


if __name__ == "__main__":
    unittest.main()
