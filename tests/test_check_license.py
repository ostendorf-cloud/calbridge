# SPDX-License-Identifier: Elastic-2.0
"""Tests of the presence check, the fixing mode and the identifier check."""

import contextlib
import io
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))

import check_license_headers  # noqa: E402
import check_license_spdx  # noqa: E402
from test_license_files import make_repository  # noqa: E402

APACHE = "                                 Apache License\n   Version 2.0, January 2004\n"
HEADED = "# SPDX-License-Identifier: Apache-2.0\nx = 1\n"


def run(main, *argv: str, root: Path) -> tuple[int, str, str]:
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = main(list(argv), root=root)
    return code, out.getvalue(), err.getvalue()


class Headers(unittest.TestCase):
    def test_every_file_has_the_line(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE, "a.py": HEADED})
            code, out, _ = run(check_license_headers.main, root=root)
            self.assertEqual(code, 0)
            self.assertIn("1 file(s) carry", out)

    def test_a_file_without_the_line_fails_and_is_named(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE, "a.py": HEADED, "b/c.go": "package c\n"})
            code, _, err = run(check_license_headers.main, root=root)
            self.assertEqual(code, 1)
            self.assertIn("b/c.go: no SPDX-License-Identifier", err)
            self.assertNotIn("a.py", err)

    def test_the_check_changes_nothing(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE, "c.go": "package c\n"})
            run(check_license_headers.main, root=root)
            self.assertEqual((root / "c.go").read_text(encoding="utf-8"), "package c\n")

    def test_fix_adds_the_lines_and_the_check_then_passes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(
                root,
                {
                    "LICENSE": APACHE,
                    "c.go": "package c\n",
                    "run.py": "#!/usr/bin/env python3\nprint()\n",
                    "App.vue": '<script setup lang="ts"></script>\n',
                    "Containerfile": "# syntax=docker/dockerfile:1\nFROM scratch\n",
                    "done.py": HEADED,
                },
            )
            code, out, _ = run(check_license_headers.main, "--fix", root=root)
            self.assertEqual(code, 0)
            self.assertIn("4 of 5 file(s) got", out)
            self.assertEqual(
                (root / "c.go").read_text(encoding="utf-8"),
                "// SPDX-License-Identifier: Apache-2.0\n\npackage c\n",
            )
            self.assertTrue(
                (root / "run.py")
                .read_text(encoding="utf-8")
                .startswith("#!/usr/bin/env python3\n# SPDX")
            )
            self.assertTrue(
                (root / "Containerfile")
                .read_text(encoding="utf-8")
                .startswith("# syntax=docker/dockerfile:1\n# SPDX")
            )
            self.assertEqual((root / "done.py").read_text(encoding="utf-8"), HEADED)
            self.assertEqual(run(check_license_headers.main, root=root)[0], 0)
            code, out, _ = run(check_license_headers.main, "--fix", root=root)
            self.assertIn("0 of 5 file(s) got", out)

    def test_fix_uses_the_identifier_of_the_license(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": "Elastic License 2.0\n", "c.go": "package c\n"})
            run(check_license_headers.main, "--fix", root=root)
            self.assertIn("Elastic-2.0", (root / "c.go").read_text(encoding="utf-8"))

    def test_an_empty_set_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE, "data.json": "{}\n"})
            code, _, err = run(check_license_headers.main, root=root)
            self.assertEqual(code, 1)
            self.assertIn("nothing was checked", err)

    def test_a_missing_or_unknown_license_is_a_usage_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"a.py": HEADED})
            self.assertEqual(run(check_license_headers.main, root=root)[0], 2)
            (root / "LICENSE").write_text("Something else\n", encoding="utf-8")
            self.assertEqual(run(check_license_headers.main, "--fix", root=root)[0], 2)

    def test_wrong_arguments(self):
        with tempfile.TemporaryDirectory() as directory:
            code, _, err = run(check_license_headers.main, "--all", root=Path(directory))
            self.assertEqual(code, 2)
            self.assertIn("usage", err)


class Spdx(unittest.TestCase):
    def test_every_file_names_the_license(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE, "a.py": HEADED})
            code, out, _ = run(check_license_spdx.main, root=root)
            self.assertEqual(code, 0)
            self.assertIn("Apache-2.0", out)

    def test_a_file_that_names_another_license_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(
                root,
                {"LICENSE": APACHE, "a.py": HEADED, "b.py": "# SPDX-License-Identifier: MIT\n"},
            )
            code, _, err = run(check_license_spdx.main, root=root)
            self.assertEqual(code, 1)
            self.assertIn("b.py: names 'MIT', LICENSE is Apache-2.0", err)

    def test_a_file_without_the_line_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE, "a.py": "x = 1\n"})
            code, _, err = run(check_license_spdx.main, root=root)
            self.assertEqual(code, 1)
            self.assertIn("a.py: no SPDX-License-Identifier", err)

    def test_an_empty_set_fails(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": APACHE})
            self.assertEqual(run(check_license_spdx.main, root=root)[0], 1)

    def test_an_unknown_license_is_an_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"LICENSE": "Something else\n", "a.py": HEADED})
            code, _, err = run(check_license_spdx.main, root=root)
            self.assertEqual(code, 2)
            self.assertIn("not recognized", err)


if __name__ == "__main__":
    unittest.main()
