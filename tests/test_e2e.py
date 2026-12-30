# SPDX-License-Identifier: Elastic-2.0
"""Tests of the end to end runner, with the container engine and the browser replaced."""

import ssl
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import e2e  # noqa: E402


class FakeSteps:
    def __init__(self, up: int = 0, ready: bool = True, test: int = 0) -> None:
        self.calls: list[str] = []
        self._up = up
        self._ready = ready
        self._test = test

    def up(self) -> int:
        self.calls.append("up")
        return self._up

    def ready(self) -> bool:
        self.calls.append("ready")
        return self._ready

    def test(self) -> int:
        self.calls.append("test")
        return self._test

    def logs(self) -> None:
        self.calls.append("logs")

    def down(self) -> None:
        self.calls.append("down")

    def steps(self) -> e2e.Steps:
        return e2e.Steps(self.up, self.ready, self.test, self.logs, self.down)


def run(fake: FakeSteps) -> int:
    now = [0.0]

    def sleep(seconds: float) -> None:
        now[0] += seconds

    return e2e.run_e2e(fake.steps(), timeout=4, interval=2, clock=lambda: now[0], sleep=sleep)


class RunTest(unittest.TestCase):
    def test_runs_the_tests_and_stops_the_project(self) -> None:
        fake = FakeSteps()
        self.assertEqual(run(fake), 0)
        self.assertEqual(fake.calls, ["up", "ready", "test", "down"])

    def test_a_failed_up_stops_the_project(self) -> None:
        fake = FakeSteps(up=1)
        self.assertEqual(run(fake), 1)
        self.assertEqual(fake.calls, ["up", "logs", "down"])

    def test_a_stack_that_never_gets_ready_fails_after_the_timeout(self) -> None:
        fake = FakeSteps(ready=False)
        self.assertEqual(run(fake), 1)
        self.assertEqual(fake.calls[0], "up")
        self.assertNotIn("test", fake.calls)
        self.assertEqual(fake.calls[-2:], ["logs", "down"])

    def test_failing_tests_show_the_logs_and_keep_their_exit_code(self) -> None:
        fake = FakeSteps(test=3)
        self.assertEqual(run(fake), 3)
        self.assertEqual(fake.calls, ["up", "ready", "test", "logs", "down"])


class EnvironmentTest(unittest.TestCase):
    def test_names_the_addresses_of_the_run(self) -> None:
        env = e2e.environment({"PATH": "/bin"}, list(range(1, 10)), "p", "docker compose")
        self.assertEqual(env["VERSION"], "1.2.3")
        self.assertEqual(env["E2E_RELEASE_TAG"], "v1.2.3")
        self.assertEqual(env["API_PORT"], "1")
        self.assertEqual(env["APP_PORT"], "2")
        self.assertEqual(env["MICROSOFT_STUB_PORT"], "4")
        self.assertEqual(env["E2E_API_URL"], "http://localhost:1")
        self.assertEqual(env["E2E_APP_URL"], "https://localhost:8")
        self.assertEqual(env["OIDC_STUB_ISSUER"], "https://issuer.test:8443")
        self.assertEqual(env["ISSUER_TLS_PORT"], "9")
        self.assertEqual(env["E2E_COMPOSE"], "docker compose")
        self.assertEqual(env["E2E_PROJECT"], "p")
        self.assertEqual(env["PATH"], "/bin")

    def test_temporary_trust_ends_with_the_run(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            env = e2e.tls_environment(Path(directory))
            cert = Path(env["NODE_EXTRA_CA_CERTS"])
            ssl.create_default_context(cafile=str(cert))
            self.assertEqual(len(env["E2E_SPKI"]), 44)
        self.assertFalse(cert.exists())

    def test_free_ports_are_distinct(self) -> None:
        ports = e2e.free_ports(5)
        self.assertEqual(len(set(ports)), 5)


if __name__ == "__main__":
    unittest.main()
