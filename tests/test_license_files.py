# SPDX-License-Identifier: Elastic-2.0
"""Tests of the file set and of the header text, on small trees in a temporary directory."""

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import license_files  # noqa: E402

ID = "Apache-2.0"


def make_repository(root: Path, files: dict[str, str]) -> None:
    subprocess.run(["git", "init", "--quiet"], cwd=root, check=True)
    for name, content in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8", newline="")


class Styles(unittest.TestCase):
    def test_the_comment_style_of_each_type(self):
        cases = {
            "main.go": "//",
            "a/b.ts": "//",
            "x.mjs": "//",
            "q.sql": "--",
            "s.py": "#",
            "w.yaml": "#",
            "main.css": "/*",
            "App.vue": "<!--",
            "_helpers.tpl": "{{/*",
            "build/api/Containerfile": "#",
            "hooks/git/commit-msg": "#",
            "charts/app/templates/deployment.yaml": "helm",
            "charts/app/values.yaml": "#",
            "charts/app/tests/x_test.yaml": "#",
        }
        for path, style in cases.items():
            with self.subTest(path=path):
                self.assertEqual(license_files.style_of(path), style)

    def test_types_without_a_header(self):
        for path in (
            "package.json",
            "pnpm-lock.yaml",
            "go.sum",
            "README.md",
            "logo.svg",
            "a.png",
            "NOTES.txt",
            "LICENSE",
            "docs/.navigation.yml",
            "internal/x/testdata/case.go",
            "node_modules/a/b.js",
        ):
            with self.subTest(path=path):
                self.assertIsNone(license_files.style_of(path))

    def test_an_exempt_path(self):
        with mock.patch.object(license_files, "EXEMPT_PATHS", ("app/ui", "api/spec.yaml")):
            self.assertIsNone(license_files.style_of("app/ui/button/index.ts"))
            self.assertIsNone(license_files.style_of("api/spec.yaml"))
            self.assertEqual(license_files.style_of("app/uix/a.ts"), "//")


class Headers(unittest.TestCase):
    def test_a_plain_file(self):
        self.assertEqual(
            license_files.with_header("x = 1\n", "#", ID),
            "# SPDX-License-Identifier: Apache-2.0\nx = 1\n",
        )

    def test_a_line_comment_gets_a_blank_line(self):
        text = license_files.with_header("package main\n", "//", ID)
        self.assertEqual(text, "// SPDX-License-Identifier: Apache-2.0\n\npackage main\n")

    def test_the_header_goes_after_a_shebang(self):
        text = license_files.with_header("#!/usr/bin/env python3\nprint()\n", "#", ID)
        self.assertEqual(
            text, "#!/usr/bin/env python3\n# SPDX-License-Identifier: Apache-2.0\nprint()\n"
        )

    def test_the_header_goes_after_a_coding_line(self):
        text = license_files.with_header("# -*- coding: utf-8 -*-\nx = 1\n", "#", ID)
        self.assertTrue(text.startswith("# -*- coding: utf-8 -*-\n# SPDX"))

    def test_the_header_goes_after_the_parser_directive_of_a_containerfile(self):
        text = license_files.with_header("# syntax=docker/dockerfile:1\nFROM scratch\n", "#", ID)
        self.assertEqual(
            text,
            "# syntax=docker/dockerfile:1\n# SPDX-License-Identifier: Apache-2.0\nFROM scratch\n",
        )

    def test_a_build_constraint_stays_a_constraint(self):
        text = license_files.with_header("//go:build linux\n\npackage x\n", "//", ID)
        self.assertEqual(
            text, "// SPDX-License-Identifier: Apache-2.0\n\n//go:build linux\n\npackage x\n"
        )

    def test_a_yaml_document_start(self):
        text = license_files.with_header("---\na: 1\n", "#", ID)
        self.assertEqual(text, "# SPDX-License-Identifier: Apache-2.0\n---\na: 1\n")

    def test_block_and_markup_styles(self):
        self.assertEqual(
            license_files.with_header("a {}\n", "/*", ID),
            "/* SPDX-License-Identifier: Apache-2.0 */\na {}\n",
        )
        self.assertEqual(
            license_files.with_header("<script setup></script>\n", "<!--", ID),
            "<!-- SPDX-License-Identifier: Apache-2.0 -->\n<script setup></script>\n",
        )

    def test_a_helm_template_header_renders_nothing(self):
        text = license_files.with_header("apiVersion: v1\n", "helm", ID)
        self.assertEqual(
            text, "{{- /* SPDX-License-Identifier: Apache-2.0 */ -}}\napiVersion: v1\n"
        )

    def test_a_helper_template(self):
        text = license_files.with_header('{{- define "x" -}}\n', "{{/*", ID)
        self.assertTrue(text.startswith("{{/* SPDX-License-Identifier: Apache-2.0 */}}\n"))

    def test_windows_line_endings_stay(self):
        text = license_files.with_header("a = 1\r\nb = 2\r\n", "#", ID)
        self.assertEqual(text, "# SPDX-License-Identifier: Apache-2.0\r\na = 1\r\nb = 2\r\n")

    def test_the_identifier_is_found_in_every_style(self):
        for style in ("#", "//", "--", "/*", "<!--", "{{/*", "helm"):
            with self.subTest(style=style):
                text = license_files.with_header("x\n", style, "Elastic-2.0")
                self.assertEqual(license_files.find_identifier(text), "Elastic-2.0")

    def test_no_identifier(self):
        self.assertIsNone(license_files.find_identifier("package main\n"))

    def test_an_identifier_below_the_first_lines_does_not_count(self):
        text = "\n" * 5 + "# SPDX-License-Identifier: MIT\n"
        self.assertIsNone(license_files.find_identifier(text))


class CoveredFiles(unittest.TestCase):
    def test_the_set(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(
                root,
                {
                    "main.go": "package main\n",
                    "api.gen.go": "// Code generated by x. DO NOT EDIT.\npackage api\n",
                    "empty.py": "",
                    "data.json": "{}\n",
                    "testdata/a.go": "package a\n",
                    "web/App.vue": "<template></template>\n",
                },
            )
            (root / ".gitignore").write_text("ignored.py\n", encoding="utf-8")
            (root / "ignored.py").write_text("x = 1\n", encoding="utf-8")
            self.assertEqual(license_files.covered_files(root), ["main.go", "web/App.vue"])

    def test_a_symlink_is_not_listed(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            make_repository(root, {"real.py": "x = 1\n"})
            (root / "link.py").symlink_to("real.py")
            self.assertEqual(license_files.covered_files(root), ["real.py"])


class Identify(unittest.TestCase):
    def test_known_licenses(self):
        apache = "                                 Apache License\n   Version 2.0, January 2004\n"
        self.assertEqual(license_files.identify(apache)[0], "Apache-2.0")
        self.assertEqual(
            license_files.identify("Elastic License 2.0\n\nURL: x\n")[0], "Elastic-2.0"
        )
        mit = (
            "MIT License\n\nPermission is hereby granted, free of charge, to any person obtaining"
            " a copy\nof this software.\n\nThe above copyright notice and this permission notice"
            " shall be included in all copies.\n"
        )
        self.assertEqual(license_files.identify(mit)[0], "MIT")

    def test_an_unknown_license_is_never_guessed(self):
        self.assertIsNone(license_files.identify("GNU GENERAL PUBLIC LICENSE\nVersion 3\n")[0])
        self.assertIsNone(license_files.identify("")[0])


if __name__ == "__main__":
    unittest.main()
