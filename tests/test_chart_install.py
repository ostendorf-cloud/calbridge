# SPDX-License-Identifier: Elastic-2.0
"""Tests of the chart install check, with every command replaced."""

import base64
import io
import json
import sys
import tempfile
import unittest
from collections.abc import Sequence
from contextlib import redirect_stderr
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_install  # noqa: E402


class Recorder:
    """Records commands. A capture answers with what the step looks for."""

    def __init__(
        self, failing: str | None = None, phase: str = "Succeeded", blocked: bool = True
    ) -> None:
        self.commands: list[list[str]] = []
        self.written: dict[str, str] = {}
        self.pauses: list[float] = []
        self.fed: list[str] = []
        self.failing = failing
        self.phase = phase
        self.blocked = blocked

    def __call__(self, command: Sequence[str]) -> int:
        self.commands.append(list(command))
        if self.failing and self.failing in command:
            return 1
        if any(word.endswith("-blocked") for word in command):
            return 1 if self.blocked else 0
        return 0

    def capture(self, command: Sequence[str]) -> tuple[int, str]:
        self.commands.append(list(command))
        if "--raw" in command:
            # An answer that holds the text every address is checked for.
            return 0, " ".join(text for _, _, text in chart_install.ADDRESSES)
        if "invite" in command:
            return 0, "http://localhost:3000/invite#token"
        if "cat" in command:
            return 0, "server: https://127.0.0.1:6443"
        return 0, self.phase

    def write(self, path: str, text: str) -> None:
        self.written[path] = text

    def feed(self, command: Sequence[str], path: str) -> int:
        self.fed.append(self.written[path])
        return self(command)

    def go(self, engine: str = "docker", compose_path: Path = chart_install.COMPOSE) -> int:
        return chart_install.run_install(
            engine,
            "c1",
            "/tmp/x",
            40000,
            self,
            self.capture,
            self.write,
            self.feed,
            self.pauses.append,
            compose_path,
        )

    def flat(self) -> list[str]:
        return [" ".join(c) for c in self.commands]


class EngineTest(unittest.TestCase):
    def test_the_engine_is_the_first_word(self) -> None:
        self.assertEqual(chart_install.engine_of("podman compose"), "podman")
        self.assertEqual(chart_install.engine_of("docker compose"), "docker")


class SaveCommandTest(unittest.TestCase):
    def test_docker_saves_one_platform(self) -> None:
        self.assertEqual(
            chart_install.save_command("docker", "img", "a.tar", "x86_64"),
            ["docker", "save", "--output", "a.tar", "--platform", "linux/amd64", "img"],
        )
        self.assertIn("linux/arm64", chart_install.save_command("docker", "i", "a", "aarch64"))

    def test_podman_has_no_platform_flag(self) -> None:
        self.assertEqual(
            chart_install.save_command("podman", "img", "a.tar", "arm64"),
            ["podman", "save", "--output", "a.tar", "img"],
        )


class ClusterTest(unittest.TestCase):
    def test_k3s_is_pinned_by_tag_and_digest(self) -> None:
        self.assertRegex(
            chart_install.K3S_IMAGE, r"^rancher/k3s:v[\d.]+-k3s\d@sha256:[0-9a-f]{64}$"
        )

    def test_the_cluster_keeps_the_network_policy_controller(self) -> None:
        command = " ".join(chart_install.cluster_command("docker", "c1", 40000))
        self.assertIn("--privileged", command)
        self.assertIn("127.0.0.1:40000:6443", command)
        self.assertNotIn("disable-network-policy", command)
        self.assertNotIn("flannel-backend=none", command)

    def test_the_chart_is_in_the_repository(self) -> None:
        self.assertTrue((chart_install.CHART / "Chart.yaml").is_file())
        self.assertTrue((chart_install.CHART / "ci" / "backing-fixture.yaml").is_file())
        self.assertTrue((chart_install.POSTGRES_INIT / "01-api-role.sql").is_file())

    def test_the_database_is_the_one_of_compose(self) -> None:
        compose = (ROOT / "compose.yaml").read_text(encoding="utf-8")
        source = chart_install.postgres_source()
        self.assertRegex(source, r"^docker\.io/library/postgres:[\w.-]+@sha256:[a-f0-9]{64}$")
        self.assertIn(f"image: {source.removeprefix('docker.io/library/')}\n", compose)


class ComposeTest(unittest.TestCase):
    def setUp(self) -> None:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "compose.yaml"

    def test_only_the_database_pull_and_tag_follow_compose(self) -> None:
        for engine in ("docker", "podman"):
            plans = []
            for tag, digit in (("old", "a"), ("new", "b")):
                pin = f"postgres:{tag}@sha256:{digit * 64}"
                path = self.path.with_name(f"{tag}.yaml")
                path.write_text(f"services:\n  postgres:\n    image: {pin}\n", encoding="utf-8")
                recorder = Recorder()
                with patch("chart_install.secrets.token_bytes", return_value=bytes(32)):
                    self.assertEqual(recorder.go(engine, path), 0)
                source = f"docker.io/library/{pin}"
                commands = recorder.commands
                self.assertIn([engine, "pull", source], commands)
                self.assertIn(
                    [engine, "tag", source, "localhost/calbridge-ci-postgres:local"], commands
                )
                plans.append([[arg.replace(source, "SOURCE") for arg in cmd] for cmd in commands])
            self.assertEqual(*plans)

    def test_direct_children_and_qualification(self) -> None:
        for repo, prefix, quote in (
            ("owner/db", "docker.io/", "'"),
            ("registry.example/db", "", '"'),
            ("localhost/db", "", ""),
            ("host:5000/team/db", "", ""),
        ):
            pin = f"{repo}:v1.2-test@sha256:{'0' * 64}"
            self.path.write_text(
                f"""image: unrelated
other:
  services:
    postgres:
      image: unrelated
services: # services
    api:
        image: unrelated
    postgres:
        build:
            image: unrelated

        # Database from Compose
        image: {quote}{pin}{quote} # pinned
    worker:
        image: unrelated
""",
                encoding="utf-8",
            )
            self.assertEqual(chart_install.postgres_source(self.path), prefix + pin)

    def test_invalid_input_never_starts_diagnosis_or_cleanup(self) -> None:
        block = "services:\n  postgres:\n"
        image = "    image: "
        digest = "a" * 64
        valid = block + image + f"db:t@sha256:{digest}\n"
        cases = [
            ("other:\n", 0),
            ("services:\n", 1),
            (block, 2),
            (valid + "services:\n", 4),
            (valid + "  postgres:\n", 4),
            (valid + image + "other", 4),
            (block + "    build:\n      image: other", 2),
        ]
        for ref in (
            "db",
            "host:5000/db",
            "db:",
            ":tag",
            "db:-tag",
            "bad repo:t",
            "owner//db:t",
            "db:t:extra",
            "'db:t",
            "db:t#bad",
        ):
            cases.append((block + image + ref + "@sha256:" + digest, 3))
        for suffix in (
            "",
            "@sha512:" + digest,
            *("@sha256:" + d for d in (digest[:-1], digest + "a", "A" * 64, "g" * 64)),
        ):
            cases.append((block + image + "db:t" + suffix, 3))
        for text, line in cases:
            with self.subTest(text=text):
                self.path.write_text(text, encoding="utf-8")
                recorder = Recorder()
                with self.assertRaises(chart_install.ComposeError) as raised:
                    recorder.go(compose_path=self.path)
                location = f"{self.path}:{line}:" if line else f"{self.path}:"
                self.assertIn(location, str(raised.exception))
                self.assertEqual(recorder.commands, [])

    def test_cli_reports_missing_unreadable_or_invalid_input_once(self) -> None:
        for data in (None, b"\xff", b"services: {}"):
            if data is not None:
                self.path.write_bytes(data)
            with (
                redirect_stderr(io.StringIO()) as stderr,
                patch("chart_install.subprocess.run") as run,
            ):
                self.assertEqual(chart_install.main(["chart_install.py", "docker"], self.path), 1)
            run.assert_not_called()
            self.assertIn(str(self.path), stderr.getvalue())
            self.assertEqual(len(stderr.getvalue().splitlines()), 1)


def set_values(arguments: list[str]) -> dict[str, str]:
    pairs = zip(arguments, arguments[1:], strict=False)
    return dict(v.split("=", 1) for flag, v in pairs if flag in ("--set", "--set-json"))


class InstallArgumentsTest(unittest.TestCase):
    def test_points_the_chart_at_the_local_images_and_never_pulls(self) -> None:
        values = set_values(chart_install.install_arguments())
        for component in ("api", "app", "landing", "docs"):
            self.assertTrue(values[f"{component}.imageRepository"].startswith("localhost/"))
            self.assertEqual(values[f"{component}.imageTag"], "local")
            self.assertEqual(values[f"{component}.imagePullPolicy"], "Never")

    def test_switches_on_the_network_policies_and_ingresses(self) -> None:
        values = set_values(chart_install.install_arguments())
        self.assertEqual(values["networkPolicyEnabled"], "true")
        self.assertEqual(values["api.ingressEnabled"], "true")
        for component in ("app", "landing", "docs"):
            self.assertEqual(values[f"{component}.ingressEnabled"], "true")

    def test_installs_both_sites_with_the_operator_that_the_imprint_is_read_for(self) -> None:
        values = set_values(chart_install.install_arguments())
        self.assertEqual(values["landing.enabled"], "true")
        self.assertEqual(values["docs.enabled"], "true")
        self.assertEqual(values["operator.name"], chart_install.OPERATOR)
        self.assertIn(
            (chart_install.LANDING, "/en-US/imprint/", chart_install.OPERATOR),
            chart_install.ADDRESSES,
        )

    def test_the_browser_uses_the_app_origin_for_the_api(self) -> None:
        values = set_values(chart_install.install_arguments())
        self.assertIn(
            (chart_install.WEB, "/config.json", values["appUrl"]), chart_install.ADDRESSES
        )

    def test_the_policy_admits_the_own_namespace_only(self) -> None:
        values = set_values(chart_install.install_arguments())
        self.assertEqual(json.loads(values["networkPolicyIngressFrom"]), [{"podSelector": {}}])

    def test_the_database_and_the_stubs_are_the_backing_namespace(self) -> None:
        values = set_values(chart_install.install_arguments())
        for key in ("networkPolicyDatabaseTo", "networkPolicyExtraEgress"):
            self.assertIn(
                f'"kubernetes.io/metadata.name":"{chart_install.BACKING}"', values[key], key
            )
        ports = json.loads(values["networkPolicyExtraEgress"])[0]["ports"]
        self.assertEqual([port["port"] for port in ports], [8090, 8091])

    def test_the_stubs_replace_the_providers_with_the_addresses_of_the_fixture(self) -> None:
        values = set_values(chart_install.install_arguments())
        env = {e["name"]: e["value"] for e in json.loads(values["api.extraEnv"])}
        self.assertNotIn("CALBRIDGE_GOOGLE_ISSUER", env)
        self.assertEqual(env["CALBRIDGE_MICROSOFT_LOGIN_URL"], chart_install.MICROSOFT_URL)
        fixture = (chart_install.CHART / "ci" / "backing-fixture.yaml").read_text(encoding="utf-8")
        self.assertIn(f"value: {chart_install.GOOGLE_URL}\n", fixture)
        self.assertIn(f"value: {env['CALBRIDGE_MICROSOFT_GRAPH_URL']}\n", fixture)
        self.assertIn(f"value: {values['apiUrl']}/v1/connect/microsoft/callback\n", fixture)
        self.assertIn("/auth/v1/accounts", chart_install.REAL_USE)


class SecretsTest(unittest.TestCase):
    def test_the_encryption_key_is_new_in_every_run(self) -> None:
        first = chart_install.new_secrets()["calbridge-keys"].removeprefix("keys=install:")
        second = chart_install.new_secrets()["calbridge-keys"].removeprefix("keys=install:")
        self.assertNotEqual(first, second)
        self.assertEqual(len(base64.b64decode(first)), 32)

    def test_each_database_url_has_its_own_role(self) -> None:
        secrets = chart_install.new_secrets()
        self.assertIn("//calbridge_api:", secrets["calbridge-database"])
        self.assertIn("//calbridge:", secrets["calbridge-database-owner"])


class RunInstallTest(unittest.TestCase):
    def test_runs_every_step_and_removes_the_cluster(self) -> None:
        run = Recorder()
        self.assertEqual(run.go(), 0)
        self.assertEqual(sum(c.startswith("helm test") for c in run.flat()), 3)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])

    def test_the_kubeconfig_points_at_the_published_port(self) -> None:
        run = Recorder()
        run.go()
        self.assertEqual(run.written["/tmp/x/kubeconfig"], "server: https://127.0.0.1:40000")

    def test_imports_the_image_before_the_install(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        imports = [i for i, c in enumerate(flat) if " images import " in c]
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        self.assertEqual(len(imports), 8)
        self.assertLess(max(imports), install)

    def test_saves_only_names_that_a_step_before_has_tagged(self) -> None:
        # Compose names what it builds without a registry. Docker does not add localhost/ to
        # such a name, so an image that no step tagged does not exist under that name.
        compose = (ROOT / "compose.yaml").read_text(encoding="utf-8")
        run = Recorder()
        run.go()
        tagged: set[str] = set()
        for command in run.commands:
            if command[1] == "tag":
                source, target = command[2], command[3]
                if "@sha256:" not in source:
                    self.assertIn(f"image: {source}\n", compose)
                tagged.add(target)
            elif command[1] == "save":
                self.assertIn(command[-1], tagged)

    def test_installs_with_the_flags_that_roll_back_a_failure(self) -> None:
        run = Recorder()
        run.go()
        install = next(c for c in run.flat() if c.startswith("helm install"))
        for flag in ("--wait", "--wait-for-jobs", "--rollback-on-failure"):
            self.assertIn(flag, install)

    def test_waits_for_the_cluster_with_pauses(self) -> None:
        class Late(Recorder):
            def capture(self, command: Sequence[str]) -> tuple[int, str]:
                if "cat" in command and not self.pauses:
                    self.commands.append(list(command))
                    return 1, ""
                return super().capture(command)

        run = Late()
        self.assertEqual(run.go(), 0)
        self.assertEqual(run.pauses[:1], [2])

    def test_a_failed_install_prints_the_diagnosis_and_removes_the_cluster(self) -> None:
        run = Recorder(failing="install")
        self.assertEqual(run.go(), 1)
        flat = run.flat()
        self.assertFalse(any(c.startswith("helm test") for c in flat))
        for needle in (
            "describe pods",
            "get events",
            "component=api",
            "component=migrate",
            "--namespace calbridge-backing logs",
            "get pods,networkpolicies --all-namespaces",
        ):
            self.assertTrue(any(needle in c for c in flat), needle)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])


class PolicyTest(unittest.TestCase):
    def test_a_pod_of_the_own_namespace_is_admitted_and_another_is_blocked(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        allowed = next(c for c in flat if "policy-allowed" in c)
        blocked = next(c for c in flat if "policy-blocked" in c)
        self.assertIn("--namespace calbridge ", allowed)
        self.assertIn("--namespace default", blocked)
        self.assertIn("http://calbridge-api.calbridge:8080/healthz", blocked)

    def test_the_policy_is_proven_after_the_install_and_before_the_tests(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        probe = next(i for i, c in enumerate(flat) if "policy-blocked" in c)
        first_test = next(i for i, c in enumerate(flat) if c.startswith("helm test"))
        self.assertLess(install, probe)
        self.assertLess(probe, first_test)

    def test_a_policy_that_blocks_nothing_fails_the_check(self) -> None:
        run = Recorder(blocked=False)
        self.assertEqual(run.go(), 1)
        self.assertFalse(any(c.startswith("helm test") for c in run.flat()))
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])

    def test_the_egress_pods_differ_in_the_labels_of_the_api_only(self) -> None:
        run = Recorder()
        run.go()
        allowed = next(c for c in run.commands if "egress-allowed" in c)
        blocked = next(c for c in run.commands if "egress-blocked" in c)
        self.assertNotIn("--labels", allowed)
        index = blocked.index("--labels")
        self.assertEqual(blocked[index + 1], chart_install.API_LABELS)
        rest = blocked[:index] + blocked[index + 2 :]
        self.assertEqual([w.replace("-blocked", "-allowed") for w in rest], allowed)

    def test_the_database_admits_the_namespace_of_the_chart_only(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        self.assertIn("--namespace calbridge ", next(c for c in flat if "database-allowed" in c))
        self.assertIn("--namespace default", next(c for c in flat if "database-blocked" in c))


class RealUseTest(unittest.TestCase):
    def test_runs_after_the_install_and_before_the_upgrades(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        use = next(i for i, c in enumerate(flat) if " run real-use " in c)
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        upgrade = next(i for i, c in enumerate(flat) if c.startswith("helm upgrade"))
        self.assertLess(install, use)
        self.assertLess(use, upgrade)

    def test_sends_the_host_that_the_server_answers_to(self) -> None:
        values = set_values(chart_install.install_arguments())
        self.assertIn(f"api={values['apiUrl']}\n", chart_install.REAL_USE)

    def test_waits_for_the_api_before_spending_the_invitation(self) -> None:
        probe, health, signup = chart_install.REAL_USE.partition('"$api/healthz"')
        self.assertTrue(health)
        self.assertIn("--retry-all-errors", probe.splitlines()[-1])
        self.assertIn('"$api/auth/v1/accounts"', signup)

    def test_the_link_of_the_invitation_goes_to_the_pod_on_standard_input(self) -> None:
        run = Recorder()
        run.go()
        self.assertEqual(run.fed, ["http://localhost:3000/invite#token"])
        self.assertFalse(any("#token" in c for c in run.flat()))
        self.assertIn("read -r link\n", chart_install.REAL_USE)
        for line in chart_install.REAL_USE.splitlines():
            if line.lstrip().startswith(("echo", "cat")):
                self.assertNotRegex(line, r"\$\{?(link|token|authorize)")

    def test_waits_for_a_calendar_that_the_microsoft_stub_holds(self) -> None:
        stub = (ROOT / "internal" / "microsoftstub" / "stub.go").read_text(encoding="utf-8")
        self.assertIn(f'"name": "{chart_install.CALENDAR}"', stub)

    def test_a_failed_use_fails_the_check(self) -> None:
        run = Recorder(failing="real-use")
        self.assertEqual(run.go(), 1)
        self.assertFalse(any(c.startswith("helm upgrade") for c in run.flat()))


class AddressesTest(unittest.TestCase):
    def test_loads_every_address_through_the_service(self) -> None:
        run = Recorder()
        run.go()
        loads = [c for c in run.flat() if "get --raw" in c]
        self.assertEqual(len(loads), len(chart_install.ADDRESSES))
        for service, path, _ in chart_install.ADDRESSES:
            self.assertTrue(any(f"services/{service}:http/proxy{path}" in c for c in loads), path)

    def test_a_page_without_the_text_fails_the_check(self) -> None:
        class Silent(Recorder):
            def capture(self, command: Sequence[str]) -> tuple[int, str]:
                if "--raw" in command:
                    self.commands.append(list(command))
                    return 0, ""
                return super().capture(command)

        run = Silent()
        self.assertEqual(run.go(), 1)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])


class UpgradeAndTestPodTest(unittest.TestCase):
    def test_upgrades_twice_and_tests_after_each(self) -> None:
        run = Recorder()
        run.go()
        upgrades = [c for c in run.flat() if c.startswith("helm upgrade")]
        self.assertEqual(len(upgrades), 2)
        self.assertIn("api.logLevel=debug", upgrades[0])
        for component in ("api", "app", "landing", "docs"):
            self.assertIn(f"{component}.hardeningEnabled=false", upgrades[1])
        for upgrade in upgrades:
            self.assertIn("--wait", upgrade)

    def test_a_test_that_never_ran_fails_the_check(self) -> None:
        run = Recorder(phase="")
        self.assertEqual(run.go(), 1)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])
        self.assertFalse(any(c.startswith("helm upgrade") for c in run.flat()))

    def test_a_test_pod_that_failed_fails_the_check(self) -> None:
        self.assertEqual(Recorder(phase="Failed").go(), 1)


class MainTest(unittest.TestCase):
    def test_wrong_usage_returns_two(self) -> None:
        self.assertEqual(chart_install.main(["chart_install.py"]), 2)


if __name__ == "__main__":
    unittest.main()
