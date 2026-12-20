# SPDX-License-Identifier: Elastic-2.0
"""Tests of the wording check: the patterns, what is not prose, markers and the exit codes."""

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

import check_wording  # noqa: E402

# The exempt paths differ per repository. The tests use their own list.
TEST_EXEMPT = ("docs/patterns.md", "notes/", "apps/*/legacy.md")
PATCH_EXEMPT = mock.patch.object(check_wording, "EXEMPT_PATHS", TEST_EXEMPT)


def make_repository(root: Path, files: dict[str, str]) -> None:
    subprocess.run(["git", "init", "--quiet"], cwd=root, check=True)
    for name, content in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8", newline="")


def found(line: str, **options: bool) -> list[str]:
    return [text for _, text, _ in check_wording.find_in_line(line, **options)]


class English(unittest.TestCase):
    def test_one_finding_per_group(self):
        cases = {
            "A seamless setup.": "seamless",
            "It is a robust tool.": "robust",
            "We leverage the cache.": "leverage",
            "Simply run the command.": "Simply",
            "The build is very fast.": "very",
            "Run it in order to test.": "in order to",
            "In conclusion, it works.": "In conclusion",
            "Moreover, it caches the result.": "Moreover,",
            "It is not just a linter but a formatter.": "not just a linter but",
            "It isn't just a linter.": "isn't just",
            "It's not a tool, it's a platform.": "It's not a tool, it's",
            "The file serves as a cache.": "serves as a",
            "The cache plays a key role.": "plays a key role",
            "It caches the result, ensuring fast builds.": ", ensuring",
            "Studies show that it helps.": "Studies show",
            "This may potentially fail.": "may potentially",
            "The best part: it learns.": "The best part:",
            "I hope this helps.": "I hope this helps",
        }
        for line, expected in cases.items():
            with self.subTest(line):
                self.assertEqual(found(line), [expected])

    def test_plain_text_has_no_finding(self):
        lines = (
            "The check reads every Markdown file and prints one line per finding.",
            "A state has text or an icon, not only a color.",
            "The file is served as text.",
            "The option lets you skip a step.",
            "Run it just before the release.",
            "The label was easy to misread.",
            "Use a just-in-time compiler.",
            "The result is a list of files.",
            "A build takes 40 seconds, not 4 minutes.",
        )
        for line in lines:
            with self.subTest(line):
                self.assertEqual(found(line), [])

    def test_a_connective_inside_a_sentence_is_fine(self):
        self.assertEqual(found("The overall result and the notably long list."), [])

    def test_column_is_one_based(self):
        self.assertEqual(check_wording.find_in_line("A very long line.")[0][0], 3)


class German(unittest.TestCase):
    def test_one_finding_per_group(self):
        cases = {
            "Eine nahtlose Einrichtung.": "nahtlose",
            "Das geht ganz einfach.": "ganz einfach",
            "Der Build ist sehr schnell.": "sehr",
            "Heutzutage nutzt man Container.": "Heutzutage",
            "Zusammenfassend passt das.": "Zusammenfassend",
            "Darüber hinaus speichert es das Ergebnis.": "Darüber hinaus",
            "Es ist nicht nur ein Linter, sondern ein Formatter.": "nicht nur ein Linter, sondern",
            "Das macht Sinn.": "macht Sinn",
            "Die Version erschien in 2026.": "in 2026",
            "Studien zeigen den Effekt.": "Studien zeigen",
            "Das kann möglicherweise scheitern.": "kann möglicherweise",
        }
        for line, expected in cases.items():
            with self.subTest(line):
                self.assertEqual(found(line, german=True), [expected])

    def test_formal_address_inside_a_sentence(self):
        self.assertEqual(found("Hier können Sie den Token ändern.", german=True), ["Sie"])
        self.assertEqual(found("Ändern Sie Ihre Angaben.", german=True), ["Sie", "Ihre"])

    def test_a_pronoun_at_the_start_of_a_sentence_is_fine(self):
        lines = (
            "Die Regeln sind kurz. Sie werden erst dann geladen.",
            "Sie sagt, was der Skill tut.",
            "- Ihr Wert ist leer.",
            "Die Beschreibung: Sie entscheidet.",
        )
        for line in lines:
            with self.subTest(line):
                self.assertEqual(found(line, german=True), [])

    def test_plain_german_has_no_finding(self):
        lines = (
            "Ein Zustand hat Text oder ein Symbol, nicht nur eine Farbe.",
            "Gib den Pfad absolut an.",
            "Du installierst die Skills mit einem Befehl.",
        )
        for line in lines:
            with self.subTest(line):
                self.assertEqual(found(line, german=True), [])

    def test_english_lists_do_not_run_on_german(self):
        self.assertEqual(found("Die Option robust ist very wichtig.", german=True), ["robust"])


class Punctuation(unittest.TestCase):
    def test_dashes(self):
        self.assertEqual(found("It builds — and it tests."), ["—"])
        self.assertEqual(found("It builds – and it tests."), ["–"])
        self.assertEqual(found("It builds - and it tests."), ["-"])

    def test_a_hyphen_in_a_word_a_list_or_a_range_is_fine(self):
        self.assertEqual(found("- A self-hosted runner"), [])
        self.assertEqual(found("Pages 4–8 of the Apache-2.0 text"), [])
        self.assertEqual(found("| - | - |"), [])

    def test_semicolon_and_exclamation_mark(self):
        self.assertEqual(found("It builds; it tests."), [";"])
        self.assertEqual(found("It works!"), ["!"])

    def test_markup_is_not_punctuation(self):
        lines = (
            "![The mark](mark.svg)",
            "> [!NOTE]",
            "Use &amp; in HTML.",
            "<!-- a comment; with a mark! -->",
            "Set `a; b!` in the file.",
        )
        for line in lines:
            with self.subTest(line):
                self.assertEqual(found(line), [])

    def test_bold_labels_in_a_list(self):
        self.assertEqual(found("- **Fast:** builds in seconds"), ["- **Fast:**"])
        self.assertEqual(found("1. **Fast**: builds in seconds"), ["1. **Fast**:"])
        self.assertEqual(found("- **Create project** opens the form"), [])

    def test_chat_leftovers(self):
        self.assertEqual(found("See the source oaicite here."), ["oaicite"])


class Emoji(unittest.TestCase):
    def test_an_emoji_is_a_finding(self):
        self.assertEqual(found("Ship it 🚀"), ["🚀"])
        self.assertEqual(found("## ✨ Features"), ["✨"])

    def test_a_readme_keeps_them_in_headings_and_links(self):
        self.assertEqual(found("## ✨ What it is", readme=True), [])
        self.assertEqual(found("**[📚 Documentation](docs)**", readme=True), [])
        self.assertEqual(found("- 🚀 fast", readme=True), ["🚀"])

    def test_an_arrow_and_a_check_mark_are_no_emoji(self):
        self.assertEqual(found("a → b ✓"), [])


class Headings(unittest.TestCase):
    def test_punctuation_at_the_end(self):
        self.assertEqual(found("## Install the tool."), ["Install the tool."])
        self.assertEqual(found("## Install the tool:"), ["Install the tool:"])
        self.assertEqual(found("## How does it work?"), [])

    def test_title_case(self):
        self.assertEqual(found("## Getting Started With Local Development")[0][:7], "Getting")
        self.assertEqual(found("# Install With Docker Compose"), [])
        self.assertEqual(found("## How an agent uses a skill"), [])
        self.assertEqual(found("## Install the GitHub App"), [])

    def test_german_nouns_are_not_title_case(self):
        self.assertEqual(found("## Die Checks der Dokumentation Ausführen", german=True), [])


class NotProse(unittest.TestCase):
    def test_code_links_and_quotes_are_not_read(self):
        lines = (
            "Run `task very-robust` now.",
            "See [the page](https://example.com/seamless/robust).",
            "See https://example.com/seamless for the page.",
            'Never write "seamless" or "very".',
            "Schreib nie „nahtlos“.",
            '<img alt="robust" src="a.svg">',
        )
        for line in lines:
            with self.subTest(line):
                self.assertEqual(found(line), [])

    def test_code_blocks_are_not_read(self):
        text = "Fine.\n```sh\necho very robust!\n```\nA robust end.\n"
        problems = check_wording.scan_text("a.md", text)
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith('a.md:5:3: "robust"'))

    def test_front_matter_values_are_read_and_keys_are_not(self):
        text = "---\ntitle: A robust tool\nrobust: true\n---\nFine.\n"
        problems = check_wording.scan_text("a.md", text)
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith('a.md:2:10: "robust"'))

    def test_a_locale_file_reads_the_value_and_not_the_key(self):
        text = '{\n  "robust": "A robust tool",\n  "very": {\n    "a": "ok"\n  }\n}\n'
        problems = check_wording.scan_text("apps/web/i18n/locales/en-US.json", text)
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith('apps/web/i18n/locales/en-US.json:2:16: "robust"'))

    def test_a_locale_value_is_read_inside_its_quotes(self):
        text = '{\n  "a": "It works!",\n  "b": "{count} very long | {count} fine"\n}\n'
        problems = check_wording.scan_text("locales/en.json", text)
        self.assertEqual([p.split('"')[1] for p in problems], ["!", "very"])

    def test_a_yaml_locale_file(self):
        problems = check_wording.scan_text("lang/en.yaml", "title: A robust tool\n")
        self.assertEqual(len(problems), 1)


class Markers(unittest.TestCase):
    def test_a_marker_with_a_reason_exempts_the_line(self):
        marker = "wording-ok: quotation of the vendor"
        self.assertEqual(found(f"A robust tool. <!-- {marker} -->"), [])

    def test_a_marker_without_a_reason_does_not_exempt(self):
        self.assertEqual(found("A robust tool. <!-- wording-ok: -->"), ["robust"])
        problems = check_wording.scan_text("a.md", "Fine. <!-- wording-ok: -->\n")
        self.assertEqual(problems, ["a.md:1: wording-ok needs a reason"])


class Paths(unittest.TestCase):
    def setUp(self):
        PATCH_EXEMPT.start()
        self.addCleanup(PATCH_EXEMPT.stop)

    def test_exempt_paths(self):
        self.assertTrue(check_wording.exempt("docs/patterns.md"))
        self.assertTrue(check_wording.exempt("notes/a/b.md"))
        self.assertTrue(check_wording.exempt("apps/web/legacy.md"))
        self.assertFalse(check_wording.exempt("docs/index.md"))

    def test_prose_files(self):
        self.assertTrue(check_wording.is_prose("docs/index.md"))
        self.assertTrue(check_wording.is_prose("apps/web/i18n/locales/de-DE.json"))
        self.assertTrue(check_wording.is_prose("lang/en.yaml"))
        self.assertFalse(check_wording.is_prose("package.json"))
        self.assertFalse(check_wording.is_prose("scripts/check_wording.py"))
        self.assertFalse(check_wording.is_prose("Taskfile.yaml"))

    def test_german_paths(self):
        self.assertTrue(check_wording.is_german("docs/de/index.md"))
        self.assertTrue(check_wording.is_german("apps/web/i18n/locales/de-DE.json"))
        self.assertTrue(check_wording.is_german("locales/de.json"))
        self.assertFalse(check_wording.is_german("docs/index.md"))
        self.assertFalse(check_wording.is_german("docs/deploy.md"))
        self.assertFalse(check_wording.is_german("locales/en-US.json"))

    def test_skipped_files(self):
        self.assertTrue(check_wording.skipped("CHANGELOG.md", "x"))
        self.assertTrue(check_wording.skipped("CODE_OF_CONDUCT.md", "x"))
        self.assertTrue(check_wording.skipped("a/LICENSE.md", "x"))
        self.assertTrue(check_wording.skipped("a/node_modules/b/README.md", "x"))
        self.assertTrue(check_wording.skipped("a.md", "<!-- Code generated. DO NOT EDIT. -->\n"))
        self.assertFalse(check_wording.skipped("a.md", "Fine.\n"))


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
                code = check_wording.main([], root=root)
            return code, out.getvalue(), err.getvalue()

    def test_clean_repository(self):
        code, out, _ = self.run_main({"README.md": "The check reads every file.\n"})
        self.assertEqual(code, 0)
        self.assertIn("1 file(s)", out)

    def test_a_finding_reports_file_line_column_and_advice(self):
        code, _, err = self.run_main({"README.md": "Fine.\nA robust tool.\n"})
        self.assertEqual(code, 1)
        self.assertIn('README.md:2:3: "robust": say what it does', err)
        self.assertIn("1 finding(s)", err)

    def test_german_pages_use_the_german_lists(self):
        files = {"docs/de/a.md": "Ein robust Werkzeug, very gut.\n", "docs/a.md": "Fine.\n"}
        code, _, err = self.run_main(files)
        self.assertEqual(code, 1)
        self.assertIn("sag, was es tut", err)
        self.assertNotIn("very", err)

    def test_code_is_not_read(self):
        files = {"README.md": "Fine.\n", "main.py": "# a very robust script!\n"}
        code, _, _ = self.run_main(files)
        self.assertEqual(code, 0)

    def test_an_exempt_path_is_not_read(self):
        code, _, _ = self.run_main({"notes/a.md": "A robust tool.\n", "README.md": "Fine.\n"})
        self.assertEqual(code, 0)

    def test_nothing_to_read_fails(self):
        code, _, err = self.run_main({"notes/a.md": "A robust tool.\n", "main.py": "x = 1\n"})
        self.assertEqual(code, 1)
        self.assertIn("nothing was checked", err)

    def test_an_argument_is_a_usage_error(self):
        self.assertEqual(check_wording.main(["--fix"]), 2)

    def test_the_script_has_no_fix_mode(self):
        source = (ROOT / "scripts" / "check_wording.py").read_text(encoding="utf-8")
        self.assertNotIn("write_text", source)


if __name__ == "__main__":
    unittest.main()
