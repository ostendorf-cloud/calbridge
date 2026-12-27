# SPDX-License-Identifier: Elastic-2.0
"""Tests of the release steps, with every command replaced by a recorder."""

import json
import re
import subprocess
import sys
import tempfile
import unittest
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import release  # noqa: E402

DIGEST = "sha256:" + "a" * 64
NOW = datetime(2026, 12, 20, 12, 0, 0, tzinfo=UTC)
CHART = 'apiVersion: v2\nversion: 1.2.3\nappVersion: "1.2.3"\n'
REPO = "o/calbridge"
WORKFLOW = (ROOT / ".github" / "workflows" / "release.yaml").read_text(encoding="utf-8")
# What the pinned Helm prints for a version that a public chart on ghcr does not have.
HELM_NOT_FOUND = (
    'Error: failed to perform "FetchReference" on source: '
    "ghcr.io/stefanprodan/charts/podinfo:99.99.99: not found\n"
)


def job(name: str) -> str:
    """The text of one job of the release workflow."""
    found = re.search(rf"^  {name}:\n(.*?)(?=^  \S|\Z)", WORKFLOW, re.M | re.S)
    assert found, name
    return found.group(1)


class Recorder:
    """Stands in for the command runner. A rule maps the start of a command to an answer."""

    def __init__(self, rules: Mapping[str, str | Exception] | None = None) -> None:
        self.rules = dict(rules or {})
        self.commands: list[list[str]] = []

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None = None, stdin: str | None = None
    ) -> str:
        self.commands.append(list(command))
        text = " ".join(command)
        for start, answer in self.rules.items():
            if text.startswith(start):
                if isinstance(answer, Exception):
                    raise answer
                return answer
        return ""

    def starting(self, start: str) -> list[list[str]]:
        return [c for c in self.commands if " ".join(c).startswith(start)]


def failure(output: str) -> subprocess.CalledProcessError:
    return subprocess.CalledProcessError(1, ["x"], output=output)


class VersionTest(unittest.TestCase):
    def test_reads_the_version_of_a_tag(self) -> None:
        self.assertEqual(release.version_from_tag("v1.2.3"), "1.2.3")
        self.assertEqual(release.version_from_tag("v1.2.3-rc.1"), "1.2.3-rc.1")

    def test_refuses_anything_else(self) -> None:
        for tag in ("", "1.2.3", "v1.2", "v1.2.3.4", "latest", "v1.2.3 ", "refs/tags/v1.2.3"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.version_from_tag(tag)

    def test_only_a_stable_version_moves_latest(self) -> None:
        self.assertTrue(release.is_stable("1.2.3"))
        self.assertFalse(release.is_stable("1.2.3-beta.1"))
        ref = "ghcr.io/o/calbridge-api"
        self.assertEqual(release.image_tags(ref, "1.2.3"), [f"{ref}:1.2.3", f"{ref}:latest"])
        self.assertEqual(release.image_tags(ref, "1.2.3-rc.1"), [f"{ref}:1.2.3-rc.1"])


class RegistryPathTest(unittest.TestCase):
    def test_the_path_is_lower_case(self) -> None:
        self.assertEqual(
            release.registry_path("Ostendorf-Cloud", "calbridge-api"),
            "ghcr.io/ostendorf-cloud/calbridge-api",
        )

    def test_an_empty_owner_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.registry_path("", "calbridge-api")


class WorkflowGuardTest(unittest.TestCase):
    def test_publishing_runs_only_in_the_release_workflow(self) -> None:
        release.require_workflow({"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "release"})
        for env in (
            {},
            {"GITHUB_ACTIONS": "true"},
            {"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "check"},
        ):
            with self.subTest(env=env), self.assertRaises(ValueError):
                release.require_workflow(env)

    def test_the_signer_is_the_release_workflow_on_main(self) -> None:
        self.assertEqual(
            release.signer_identity("ostendorf-cloud/calbridge"),
            "https://github.com/ostendorf-cloud/calbridge/.github/workflows/release.yaml@refs/heads/main",
        )
        with self.assertRaises(ValueError):
            release.signer_identity("not a repository")


class BuildCommandTest(unittest.TestCase):
    def test_a_build_without_publish_pushes_nothing(self) -> None:
        command = release.build_command("api", "1.2.3", "r" * 40, "o", "2026", "", False)
        self.assertNotIn("--push", command)
        self.assertNotIn("--sbom", " ".join(command))
        self.assertIn("build/api/Containerfile", command)
        self.assertIn("VERSION=1.2.3", command)
        self.assertEqual(command[command.index("--platform") + 1], "linux/amd64")
        self.assertEqual(command[-1], ".")

    def test_the_sites_build_from_their_own_containerfile_into_their_own_package(self) -> None:
        self.assertEqual(release.IMAGES, ("api", "app", "landing", "docs"))
        for name in ("app", "landing", "docs"):
            command = release.build_command(name, "1.2.3", "r" * 40, "O", "2026", "", False)
            self.assertIn(f"build/{name}/Containerfile", command)
            self.assertIn(f"ghcr.io/o/calbridge-{name}:1.2.3", command)

    def test_a_published_build_pushes_with_an_sbom_and_both_tags(self) -> None:
        command = release.build_command("api", "1.2.3", "r" * 40, "O", "2026", "/tmp/m.json", True)
        self.assertIn("--push", command)
        self.assertIn("--metadata-file", command)
        self.assertTrue(
            any(c.startswith("generator=docker/buildkit-syft-scanner") for c in command)
        )
        self.assertIn("ghcr.io/o/calbridge-api:1.2.3", command)
        self.assertIn("ghcr.io/o/calbridge-api:latest", command)

    def test_digest_from_metadata(self) -> None:
        self.assertEqual(
            release.digest_from_metadata(json.dumps({"containerimage.digest": DIGEST})), DIGEST
        )
        with self.assertRaises(ValueError):
            release.digest_from_metadata("{}")


class ReleaseImageTest(unittest.TestCase):
    def call(self, run: Recorder, publish: bool) -> None:
        release.release_image(run, "api", "v1.2.3", "o", "o/calbridge", "r" * 40, publish, NOW)

    def test_without_publish_it_only_builds(self) -> None:
        run = Recorder()
        self.call(run, False)
        self.assertEqual(len(run.commands), 1)
        self.assertEqual(run.commands[0][:3], ["docker", "buildx", "build"])

    def test_an_image_in_the_registry_is_signed_when_it_has_no_signature_and_never_rebuilt(
        self,
    ) -> None:
        run = Recorder(
            {
                "docker buildx imagetools inspect": DIGEST,
                "cosign verify": failure("no signatures found"),
            }
        )
        self.call(run, True)
        self.assertEqual(run.starting("docker buildx build"), [])
        signed = run.starting("cosign sign")
        self.assertEqual(len(signed), 1)
        self.assertEqual(signed[0][-1], f"ghcr.io/o/calbridge-api@{DIGEST}")

    def test_an_image_that_is_signed_already_is_left_alone(self) -> None:
        run = Recorder({"docker buildx imagetools inspect": DIGEST})
        self.call(run, True)
        self.assertEqual(run.starting("docker buildx build"), [])
        self.assertEqual(run.starting("cosign sign"), [])

    def test_an_unknown_error_of_the_signature_lookup_stops_the_run(self) -> None:
        run = Recorder(
            {"docker buildx imagetools inspect": DIGEST, "cosign verify": failure("network down")}
        )
        with self.assertRaises(subprocess.CalledProcessError):
            self.call(run, True)
        self.assertEqual(run.starting("cosign sign"), [])

    def test_an_image_that_is_not_there_is_built_and_signed(self) -> None:
        class Builder(Recorder):
            def __call__(self, command, env=None, stdin=None):  # type: ignore[no-untyped-def]
                text = " ".join(command)
                if text.startswith("docker buildx imagetools inspect"):
                    raise failure("manifest unknown")
                if text.startswith("docker buildx build"):
                    metadata = command[command.index("--metadata-file") + 1]
                    Path(metadata).write_text(json.dumps({"containerimage.digest": DIGEST}))
                if text.startswith("cosign verify"):
                    raise failure("no signatures found")
                return super().__call__(command, env, stdin)

        run = Builder()
        self.call(run, True)
        self.assertEqual(len(run.starting("docker buildx build")), 1)
        self.assertEqual(run.starting("cosign sign")[0][-1], f"ghcr.io/o/calbridge-api@{DIGEST}")

    def test_a_lookup_without_exactly_one_digest_builds_and_signs_nothing(self) -> None:
        for output in (
            "",
            "WARNING: no digest here\n",
            f"{DIGEST}\n{DIGEST}\n",
            DIGEST[:-1] + "\n",
            DIGEST + "a\n",
        ):
            run = Recorder({"docker buildx imagetools inspect": output})
            with self.subTest(output=output):
                with self.assertRaises(ValueError):
                    self.call(run, True)
                self.assertEqual(len(run.commands), 1)


class VerifyTagTest(unittest.TestCase):
    def test_a_tag_on_main_with_a_matching_chart_passes(self) -> None:
        run = Recorder({"git show": CHART})
        release.verify_tag(run, "v1.2.3")
        self.assertEqual(
            run.starting("git show"),
            [["git", "show", "refs/tags/v1.2.3:charts/calbridge/Chart.yaml"]],
        )

    def test_a_tag_whose_chart_has_another_version_is_refused(self) -> None:
        for chart in (
            'version: 1.2.2\nappVersion: "1.2.3"\n',
            'version: 1.2.3\nappVersion: "1.2.2"\n',
        ):
            with self.subTest(chart=chart), self.assertRaisesRegex(ValueError, "the tag is 1.2.3"):
                release.verify_tag(Recorder({"git show": chart}), "v1.2.3")

    def test_a_tag_off_main_is_refused(self) -> None:
        run = Recorder({"git merge-base": failure("")})
        with self.assertRaisesRegex(ValueError, "not an ancestor of main"):
            release.verify_tag(run, "v1.2.3")

    def test_a_bad_tag_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.verify_tag(Recorder(), "main")

    def test_a_manual_run_needs_the_release(self) -> None:
        found = {"gh release list": "v1.2.2\nv1.2.3\n", "git show": CHART}
        release.verify_tag(Recorder(found), "v1.2.3", True)
        with self.assertRaisesRegex(ValueError, "no GitHub release"):
            release.verify_tag(Recorder({"gh release list": "v1.2.2\n"}), "v1.2.3", True)


class Pushes(Recorder):
    """A recorder whose first pushes of the chart fail."""

    def __init__(self, failures: int, rules: Mapping[str, str | Exception]) -> None:
        super().__init__(rules)
        self.failures = failures

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None = None, stdin: str | None = None
    ) -> str:
        answer = super().__call__(command, env, stdin)
        if command[:2] == ["helm", "push"] and self.failures:
            self.failures -= 1
            raise failure("not found")
        return answer


class ChartTest(unittest.TestCase):
    NEW = {
        "helm pull": failure(HELM_NOT_FOUND),
        "cosign verify": failure("no signatures found"),
        "helm push": f"Pushed: x\nDigest: {DIGEST}\n",
    }

    def chart_file(self, text: str = CHART) -> Path:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        path = Path(tmp.name) / "charts" / "calbridge" / "Chart.yaml"
        path.parent.mkdir(parents=True)
        path.write_text(text)
        return path

    def call(self, run: Recorder, publish: bool = True, **kwargs: object) -> None:
        kwargs.setdefault("chart_path", self.chart_file())
        kwargs.setdefault("sleep", lambda _seconds: None)
        release.release_chart(run, "v1.2.3", "Owner", REPO, publish, **kwargs)  # type: ignore[arg-type]

    def test_the_answer_of_helm_to_a_missing_version_counts_as_absent(self) -> None:
        with self.assertRaises(release.Missing):
            release.lookup(Recorder({"helm": failure(HELM_NOT_FOUND)}), ["helm"])

    def test_the_versions_of_the_chart_must_match_the_tag(self) -> None:
        release.check_chart_versions(CHART, "1.2.3")
        with self.assertRaises(ValueError):
            release.check_chart_versions(CHART, "1.2.4")
        run = Recorder()
        with self.assertRaises(ValueError):
            self.call(run, chart_path=self.chart_file('version: 0.0.0\nappVersion: "0.0.0"\n'))
        self.assertEqual(run.commands, [])

    def test_the_chart_of_the_repository_has_both_versions(self) -> None:
        version, app_version = release.chart_versions(release.chart_file().read_text())
        self.assertEqual(version, app_version)

    def test_without_publish_the_chart_is_only_packaged(self) -> None:
        run = Recorder()
        self.call(run, False)
        self.assertEqual(len(run.commands), 1)
        self.assertEqual(run.commands[0][:2], ["helm", "package"])

    def test_a_new_chart_is_pushed_and_signed(self) -> None:
        run = Recorder(self.NEW)
        self.call(run)
        push = run.starting("helm push")
        self.assertEqual(len(push), 1)
        self.assertEqual(Path(push[0][2]).name, "calbridge-1.2.3.tgz")
        self.assertEqual(push[0][3], "oci://ghcr.io/owner/charts")
        self.assertEqual(
            run.starting("cosign sign"),
            [["cosign", "sign", "--yes", f"ghcr.io/owner/charts/calbridge@{DIGEST}"]],
        )

    def test_the_first_chart_of_a_package_that_does_not_exist_is_pushed(self) -> None:
        denied = failure("response status code 403: denied: requested access is denied")
        run = Recorder({**self.NEW, "helm pull": denied, "gh api": failure("HTTP 404")})
        self.call(run)
        self.assertEqual(len(run.starting("helm push")), 1)
        self.assertEqual(
            run.starting("gh api")[0][2], "orgs/owner/packages/container/charts%2Fcalbridge"
        )

    def test_a_denied_answer_for_an_existing_package_pushes_nothing(self) -> None:
        run = Recorder({**self.NEW, "helm pull": failure("403: denied")})
        with self.assertRaises(subprocess.CalledProcessError):
            self.call(run)
        self.assertEqual(run.starting("helm push"), [])

    def test_an_unclear_lookup_pushes_nothing(self) -> None:
        run = Recorder({**self.NEW, "helm pull": failure("connection refused")})
        with self.assertRaises(subprocess.CalledProcessError):
            self.call(run)
        self.assertEqual(run.starting("helm push"), [])

    def test_a_refused_first_push_is_tried_again_after_a_wait(self) -> None:
        run = Pushes(1, self.NEW)
        sleeps: list[float] = []
        self.call(run, sleep=sleeps.append)
        self.assertEqual(len(run.starting("helm push")), 2)
        self.assertEqual(sleeps, [release.CHART_PUSH_WAIT_SECONDS])
        self.assertEqual(len(run.starting("cosign sign")), 1)

    def test_a_push_that_is_refused_every_time_fails_the_run(self) -> None:
        run = Pushes(99, self.NEW)
        with self.assertRaises(subprocess.CalledProcessError):
            self.call(run)
        self.assertEqual(len(run.starting("helm push")), release.CHART_PUSH_ATTEMPTS)
        self.assertEqual(run.starting("cosign sign"), [])

    def test_a_published_chart_is_never_pushed_again(self) -> None:
        run = Recorder({"helm pull": f"Digest: {DIGEST}", "cosign verify": "ok"})
        self.call(run)
        self.assertEqual(run.starting("helm push"), [])
        self.assertEqual(run.starting("cosign sign"), [])

    def test_a_published_chart_without_a_signature_is_only_signed(self) -> None:
        run = Recorder({**self.NEW, "helm pull": f"Digest: {DIGEST}"})
        self.call(run)
        self.assertEqual(run.starting("helm push"), [])
        self.assertEqual(len(run.starting("cosign sign")), 1)

    def test_an_answer_without_exactly_one_digest_signs_nothing(self) -> None:
        for output in ("", f"Digest: {DIGEST}\nDigest: {DIGEST}\n"):
            run = Recorder({"helm pull": output})
            with self.subTest(output=output), self.assertRaises(ValueError):
                self.call(run)
            self.assertEqual(run.starting("cosign"), [])


class WorkflowTest(unittest.TestCase):
    def test_the_matrix_is_every_image(self) -> None:
        found = re.search(r"image: \[([^\]]+)\]", job("images"))
        assert found
        self.assertEqual(tuple(found.group(1).split(", ")), release.IMAGES)

    def test_the_chart_comes_after_the_images(self) -> None:
        self.assertIn("needs: [release, images]\n", job("chart"))
        self.assertIn("needs.images.result == 'success'", job("chart"))
        self.assertIn("install_args: python task helm cosign gh\n", job("chart"))

    def test_publish_needs_the_images_and_the_chart(self) -> None:
        self.assertIn("needs: [release, images, chart]\n", job("publish"))
        self.assertIn(
            "needs.images.result == 'success' && needs.chart.result == 'success'", job("publish")
        )


class PublishReleaseTest(unittest.TestCase):
    def test_the_draft_becomes_public(self) -> None:
        run = Recorder()
        release.publish_release(run, "v1.2.3")
        self.assertEqual(run.commands, [["gh", "release", "edit", "v1.2.3", "--draft=false"]])


class LookupTest(unittest.TestCase):
    def test_denied_counts_as_absent_only_when_the_package_does_not_exist(self) -> None:
        denied = {"docker buildx imagetools inspect": failure("denied: permission_denied")}
        absent = Recorder({**denied, "gh api": failure("HTTP 404 Not Found")})
        self.assertIsNone(release.published_digest(absent, "o", "calbridge-api", "1.2.3"))
        present = Recorder(denied)
        with self.assertRaises(subprocess.CalledProcessError):
            release.published_digest(present, "o", "calbridge-api", "1.2.3")

    def test_only_not_found_counts_as_absent(self) -> None:
        for output in (
            "ERROR: ghcr.io/ostendorf-cloud/calbridge-api:0.1.0: not found",
            "ERROR: ghcr.io/o/calbridge-api:1.0.0-rc.1: not found",
            "gh: Package not found. (HTTP 404)",
            "MANIFEST_UNKNOWN: manifest unknown",
            "name unknown",
        ):
            with self.subTest(output=output), self.assertRaises(release.Missing):
                release.lookup(Recorder({"x": failure(output)}), ["x"])

    def test_any_other_error_stops_the_run(self) -> None:
        for output in (
            "connection refused",
            "ERROR: ghcr.io/o/calbridge-api:1.2.404: connection reset by peer",
            'exec: "docker-credential-x": executable file not found in $PATH',
            "sh: docker: not found",
            f"ERROR: ghcr.io/o/calbridge-api@{DIGEST}: not found",
        ):
            with self.subTest(output=output), self.assertRaises(subprocess.CalledProcessError):
                release.lookup(Recorder({"x": failure(output)}), ["x"])


if __name__ == "__main__":
    unittest.main()
