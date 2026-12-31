# SPDX-License-Identifier: Elastic-2.0
"""Tests of the release steps, with every command replaced by a recorder."""

import json
import os
import re
import subprocess
import sys
import tempfile
import unittest
from collections.abc import Mapping, Sequence
from contextlib import redirect_stderr
from datetime import UTC, datetime
from functools import partial
from io import StringIO
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import release  # noqa: E402

DIGEST = "sha256:" + "a" * 64
AMD64_DIGEST = "sha256:" + "b" * 64
ARM64_DIGEST = "sha256:" + "c" * 64
INDEX = json.dumps(
    {
        "manifests": [
            {"platform": {"os": "linux", "architecture": "amd64"}},
            {"platform": {"os": "linux", "architecture": "arm64", "variant": "v8"}},
            {"platform": {"os": "unknown", "architecture": "unknown"}},
            {"annotations": {"vnd.docker.reference.type": "attestation-manifest"}},
        ]
    }
)
IMAGE_REF = "ghcr.io/o/calbridge-api"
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
        command = release.build_command("api", "1.2.3", "r" * 40, "o", "2026")
        self.assertNotIn("--push", command)
        self.assertNotIn("--sbom", " ".join(command))
        self.assertIn("build/api/Containerfile", command)
        self.assertIn("VERSION=1.2.3", command)
        self.assertEqual(command[command.index("--platform") + 1], "linux/amd64,linux/arm64")
        self.assertEqual(command[-1], ".")

    def test_the_sites_build_from_their_own_containerfile_into_their_own_package(self) -> None:
        self.assertEqual(release.IMAGES, ("api", "app", "landing", "docs"))
        for name in ("app", "landing", "docs"):
            command = release.build_command(name, "1.2.3", "r" * 40, "O", "2026")
            self.assertIn(f"build/{name}/Containerfile", command)
            self.assertIn(f"ghcr.io/o/calbridge-{name}:1.2.3", command)

    def test_a_platform_build_pushes_only_by_digest_with_attestations(self) -> None:
        command = release.build_command(
            "api", "1.2.3", "r" * 40, "O", "2026", "linux/arm64", Path("/tmp/m.json")
        )
        self.assertIn("--metadata-file", command)
        self.assertIn("--sbom", command)
        self.assertIn("--provenance", command)
        self.assertIn(
            f"type=image,name={IMAGE_REF},push-by-digest=true,name-canonical=true,push=true",
            command,
        )
        self.assertNotIn("--tag", command)
        self.assertEqual(command[command.index("--platform") + 1], "linux/arm64")

    def test_a_trial_exports_locally_with_attestations(self) -> None:
        command = release.build_command("api", "1.2.3", "r" * 40, "O", "2026", "linux/arm64")
        self.assertIn("type=oci,dest=/dev/null", command)
        self.assertIn("--sbom", command)
        self.assertIn("--provenance", command)
        self.assertNotIn("push=true", " ".join(command))

    def test_digest_from_metadata(self) -> None:
        self.assertEqual(
            release.digest_from_metadata(json.dumps({"containerimage.digest": DIGEST})), DIGEST
        )
        with self.assertRaises(ValueError):
            release.digest_from_metadata("{}")


class ReleaseImageTest(unittest.TestCase):
    def test_without_publish_it_only_builds(self) -> None:
        run = Recorder()
        release.release_image(run, "api", "v1.2.3", "o", "r" * 40, False, NOW)
        self.assertEqual(len(run.commands), 1)
        self.assertEqual(run.commands[0][:3], ["docker", "buildx", "build"])

    def test_missing_platform_build_writes_its_digest(self) -> None:
        class Builder(Recorder):
            def __call__(
                self,
                command: Sequence[str],
                env: Mapping[str, str] | None = None,
                stdin: str | None = None,
            ) -> str:
                if command[:3] == ["docker", "buildx", "build"]:
                    metadata = Path(command[command.index("--metadata-file") + 1])
                    metadata.write_text(json.dumps({"containerimage.digest": ARM64_DIGEST}))
                return super().__call__(command, env, stdin)

        run = Builder({"docker buildx imagetools inspect": failure("manifest unknown")})
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            release.release_image(
                run, "api", "v1.2.3", "o", "r" * 40, True, NOW, "linux/arm64", directory
            )
            self.assertEqual((directory / "api-arm64").read_text(), ARM64_DIGEST)
        self.assertEqual(len(run.starting("docker buildx build")), 1)
        self.assertEqual(run.starting("cosign"), [])

    def test_an_existing_version_is_not_rebuilt(self) -> None:
        run = Recorder({"docker buildx imagetools inspect": DIGEST})
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            release.release_image(
                run, "api", "v1.2.3", "o", "r" * 40, True, NOW, "linux/arm64", directory
            )
            self.assertEqual((directory / "api-arm64").read_text(), "")
        self.assertEqual(run.starting("docker buildx build"), [])


class ReleaseImageManifestTest(unittest.TestCase):
    def assert_invalid_index(self, run: Recorder, reference: str, directory: Path) -> None:
        env = {
            "GITHUB_ACTIONS": "true",
            "GITHUB_WORKFLOW": "release",
            "GITHUB_REPOSITORY": REPO,
            "RELEASE_TAG": "v1.2.3",
            "REPO_OWNER": "o",
        }
        stderr = StringIO()
        manifest = partial(release.release_image_manifest, directory=directory)
        with (
            patch.dict(os.environ, env),
            patch.object(release, "subprocess_runner", run),
            patch.object(release, "release_image_manifest", manifest),
            redirect_stderr(stderr),
        ):
            self.assertEqual(release.main(["release.py", "image-manifest", "api"]), 1)
        self.assertEqual(stderr.getvalue(), f"release: {reference} has a malformed image index\n")
        self.assertEqual(run.starting("docker buildx imagetools create --tag"), [])
        self.assertEqual(run.starting("cosign"), [])

    def test_malformed_dry_run_index_stops_before_tagging(self) -> None:
        run = Recorder(
            {
                "docker buildx imagetools create --dry-run": '{"manifests":null}',
                "docker buildx imagetools inspect": failure("manifest unknown"),
            }
        )
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            (directory / "api-amd64").write_text(AMD64_DIGEST, encoding="utf-8")
            (directory / "api-arm64").write_text(ARM64_DIGEST, encoding="utf-8")
            self.assert_invalid_index(run, f"{IMAGE_REF}:1.2.3", directory)

    def test_malformed_registry_index_stops_before_signing(self) -> None:
        for output in (
            "{",
            "[]",
            "{}",
            '{"manifests":[null]}',
            '{"manifests":[{"platform":"linux/arm64"}]}',
            '{"manifests":[{"platform":{"os":"linux","architecture":64}}]}',
        ):
            with self.subTest(output=output):
                run = Recorder(
                    {
                        "docker buildx imagetools inspect --raw": output,
                        "docker buildx imagetools inspect": DIGEST,
                    }
                )
                self.assert_invalid_index(run, f"{IMAGE_REF}@{DIGEST}", release.DIGEST_DIR)

    def test_missing_platform_artifact_stops_before_creating_the_index(self) -> None:
        run = Recorder({"docker buildx imagetools inspect": failure("manifest unknown")})
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            (directory / "api-amd64").write_text(AMD64_DIGEST)
            with self.assertRaisesRegex(ValueError, "api-arm64 holds no image digest"):
                release.release_image_manifest(run, "api", "v1.2.3", "o", REPO, directory)
        self.assertEqual(run.starting("docker buildx imagetools create"), [])
        self.assertEqual(run.starting("cosign"), [])

    def test_existing_index_with_only_amd64_stops_before_signing(self) -> None:
        only_amd64 = '{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}}]}'
        run = Recorder(
            {
                "docker buildx imagetools inspect --raw": only_amd64,
                "docker buildx imagetools inspect": DIGEST,
            }
        )
        with self.assertRaisesRegex(ValueError, "missing release platforms: linux/arm64"):
            release.release_image_manifest(run, "api", "v1.2.3", "o", REPO)
        self.assertEqual(run.starting("docker buildx imagetools create"), [])
        self.assertEqual(run.starting("cosign"), [])

    def test_an_existing_index_is_verified_and_signed_only_if_missing(self) -> None:
        for signed in (True, False):
            with self.subTest(signed=signed):
                run = Recorder(
                    {
                        "docker buildx imagetools inspect --raw": INDEX,
                        "docker buildx imagetools inspect": DIGEST,
                        "cosign verify": "" if signed else failure("no signatures found"),
                    }
                )
                release.release_image_manifest(run, "api", "v1.2.3", "o", REPO)
                self.assertEqual(run.starting("docker buildx imagetools create"), [])
                self.assertEqual(
                    run.starting("cosign sign"),
                    [] if signed else [["cosign", "sign", "--yes", f"{IMAGE_REF}@{DIGEST}"]],
                )

    def test_the_index_joins_both_digests_and_keeps_stable_tags(self) -> None:
        class Registry(Recorder):
            def __call__(
                self,
                command: Sequence[str],
                env: Mapping[str, str] | None = None,
                stdin: str | None = None,
            ) -> str:
                result = super().__call__(command, env, stdin)
                if command[:4] == ["docker", "buildx", "imagetools", "inspect"]:
                    if "--raw" in command:
                        return INDEX
                    if not self.starting("docker buildx imagetools create --tag"):
                        raise failure("manifest unknown")
                    return DIGEST
                return result

        run = Registry(
            {
                "docker buildx imagetools create --dry-run": INDEX,
                "cosign verify": failure("no signatures found"),
            }
        )
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            (directory / "api-amd64").write_text(AMD64_DIGEST)
            (directory / "api-arm64").write_text(ARM64_DIGEST)
            release.release_image_manifest(run, "api", "v1.2.3", "o", REPO, directory)

        create = run.starting("docker buildx imagetools create --tag")[0]
        self.assertEqual(
            create[4:],
            [
                "--tag",
                f"{IMAGE_REF}:1.2.3",
                "--tag",
                f"{IMAGE_REF}:latest",
                f"{IMAGE_REF}@{AMD64_DIGEST}",
                f"{IMAGE_REF}@{ARM64_DIGEST}",
            ],
        )
        self.assertEqual(run.starting("cosign sign")[0][-1], f"{IMAGE_REF}@{DIGEST}")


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
    def test_the_matrices_cover_every_image_and_build_on_native_runners(self) -> None:
        for name in ("image-platform", "image-manifest"):
            found = re.search(r"image: \[([^\]]+)\]", job(name))
            assert found
            self.assertEqual(tuple(found.group(1).split(", ")), release.IMAGES)
        runners = re.findall(
            r"arch: (\w+), platform: (\S+), runner: (\S+) }", job("image-platform")
        )
        self.assertEqual(
            runners,
            [
                ("amd64", "linux/amd64", "ubuntu-latest"),
                ("arm64", "linux/arm64", "ubuntu-24.04-arm"),
            ],
        )
        self.assertEqual(tuple(platform for _, platform, _ in runners), release.IMAGE_PLATFORMS)

    def test_trial_reuses_the_matrix_and_cannot_reach_the_publish_jobs(self) -> None:
        self.assertIn("strategy: *image-strategy", job("image-trial"))
        self.assertNotIn("PUBLISH=true", job("image-trial"))
        for name in ("preflight", "release-exists"):
            self.assertIn("!inputs.trial", job(name))
        self.assertIn("needs.preflight.result == 'success'", job("image-platform"))

    def test_the_chart_comes_after_the_verified_index(self) -> None:
        self.assertIn("needs: [release, image-platform]", job("image-manifest"))
        self.assertIn("needs.image-platform.result == 'success'", job("image-manifest"))
        self.assertIn("needs: [release, image-manifest]", job("chart"))
        self.assertIn("needs.image-manifest.result == 'success'", job("chart"))

    def test_publish_needs_the_indexes_and_the_chart(self) -> None:
        self.assertIn("needs: [release, image-manifest, chart]", job("publish"))
        self.assertIn(
            "needs.image-manifest.result == 'success' && needs.chart.result == 'success'",
            job("publish"),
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
