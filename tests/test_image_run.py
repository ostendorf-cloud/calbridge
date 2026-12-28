# SPDX-License-Identifier: Elastic-2.0
"""Tests of the image run check, with the container engine replaced."""

import socket
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import image_run  # noqa: E402

GOOD_HEADERS = {
    "Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
    "Strict-Transport-Security": "max-age=63072000; includeSubDomains",
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "same-origin",
    "X-Request-ID": "abc",
}
TOKEN = "A" * 43


class FakeClock:
    def __init__(self) -> None:
        self.now = 0.0
        self.sleeps: list[float] = []

    def clock(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self.now += seconds


class FakeSteps:
    """Records the calls of check_image."""

    def __init__(
        self,
        up: int = 0,
        healthy: bool = True,
        ready: bool = True,
        invite: bool = True,
        sites_healthy: bool = True,
        sites: bool = True,
    ) -> None:
        self.calls: list[str] = []
        self._up, self._healthy, self._ready, self._invite = up, healthy, ready, invite
        self._sites_healthy, self._sites = sites_healthy, sites

    def steps(self) -> image_run.Steps:
        return image_run.Steps(
            up=self.up,
            healthy=lambda: self.record("healthy", self._healthy),
            ready=lambda: self.record("ready", self._ready),
            invite=lambda: self.record("invite", self._invite),
            sites_healthy=lambda: self.record("sites_healthy", self._sites_healthy),
            sites=lambda: self.record("sites", self._sites),
            logs=lambda: self.calls.append("logs"),
            down=lambda: self.calls.append("down"),
        )

    def up(self) -> int:
        self.calls.append("up")
        return self._up

    def record(self, name: str, value: bool) -> bool:
        self.calls.append(name)
        return value


class WaitUntilTest(unittest.TestCase):
    def test_returns_true_when_the_check_passes_later(self) -> None:
        fake = FakeClock()
        answers = iter([False, False, True])
        result = image_run.wait_until(lambda: next(answers), 10, 2, fake.clock, fake.sleep)
        self.assertTrue(result)
        self.assertEqual(fake.sleeps, [2, 2])

    def test_returns_false_after_the_timeout(self) -> None:
        fake = FakeClock()
        result = image_run.wait_until(lambda: False, 5, 2, fake.clock, fake.sleep)
        self.assertFalse(result)
        self.assertGreaterEqual(fake.now, 5)

    def test_checks_once_when_it_passes_at_once(self) -> None:
        fake = FakeClock()
        calls = []
        image_run.wait_until(lambda: calls.append(1) or True, 5, 2, fake.clock, fake.sleep)
        self.assertEqual(len(calls), 1)
        self.assertEqual(fake.sleeps, [])


class CheckImageTest(unittest.TestCase):
    def run_check(self, fake: FakeSteps) -> int:
        clock = FakeClock()
        return image_run.check_image(fake.steps(), 6, 2, clock.clock, clock.sleep)

    def test_success_stops_the_project(self) -> None:
        fake = FakeSteps()
        self.assertEqual(self.run_check(fake), 0)
        self.assertEqual(
            fake.calls, ["up", "healthy", "ready", "invite", "sites_healthy", "sites", "down"]
        )

    def test_failed_up_stops_the_project_and_never_waits(self) -> None:
        fake = FakeSteps(up=1)
        self.assertEqual(self.run_check(fake), 1)
        self.assertEqual(fake.calls, ["up", "logs", "down"])

    def test_never_healthy_prints_the_logs_and_stops_the_project(self) -> None:
        fake = FakeSteps(healthy=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertIn("logs", fake.calls)
        self.assertEqual(fake.calls[-1], "down")
        self.assertNotIn("ready", fake.calls)

    def test_healthy_but_never_ready_fails(self) -> None:
        fake = FakeSteps(ready=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertNotIn("invite", fake.calls)
        self.assertEqual(fake.calls[-1], "down")

    def test_sites_that_never_become_healthy_fail_and_stop_the_project(self) -> None:
        fake = FakeSteps(sites_healthy=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertNotIn("sites", fake.calls)
        self.assertIn("logs", fake.calls)
        self.assertEqual(fake.calls[-1], "down")

    def test_a_site_that_answers_wrong_fails_and_stops_the_project(self) -> None:
        fake = FakeSteps(sites=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertIn("logs", fake.calls)
        self.assertEqual(fake.calls[-1], "down")

    def test_a_broken_invite_command_fails_and_stops_the_project(self) -> None:
        fake = FakeSteps(invite=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertIn("logs", fake.calls)
        self.assertEqual(fake.calls[-1], "down")


def fetcher(answers: dict[str, tuple[int, dict[str, str], str]]) -> image_run.Fetch:
    def fetch(path: str) -> tuple[int, dict[str, str], str]:
        if path not in answers:
            raise ConnectionRefusedError(path)
        return answers[path]

    return fetch


def good_answers() -> dict[str, tuple[int, dict[str, str], str]]:
    return {
        "/healthz": (200, GOOD_HEADERS, '{"status":"ok"}'),
        "/readyz": (200, GOOD_HEADERS, '{"status":"ready"}'),
        "/no-such-path": (404, GOOD_HEADERS, '{"code":"not_found"}'),
    }


POLICY = {"Content-Security-Policy": "default-src 'none'; script-src 'self'"}


def site_fetcher(
    answers: dict[tuple[str, str], tuple[int, dict[str, str], str]],
) -> image_run.FetchSite:
    def fetch(site: str, path: str) -> tuple[int, dict[str, str], str]:
        if (site, path) not in answers:
            raise ConnectionRefusedError(path)
        return answers[(site, path)]

    return fetch


FOOTER = (
    '<footer><a href="https://github.com/ostendorf-cloud/calbridge/releases/tag/v1.2.3">'
    '<span class="sr-only">Version 1.2.3</span><span aria-hidden="true">v1.2.3</span></a></footer>'
)


def good_site_answers() -> dict[tuple[str, str], tuple[int, dict[str, str], str]]:
    return {
        (site, path): (200, POLICY, image_run.SITE_BODIES.get((site, path), "") + FOOTER)
        for site, paths in image_run.SITE_PAGES.items()
        for path in paths
    }


class SiteProblemsTest(unittest.TestCase):
    def test_compose_builds_the_fixture_version(self) -> None:
        with patch("image_run.subprocess.run") as run:
            image_run.real_steps("docker compose").up()
            self.assertEqual(run.call_args.kwargs["env"]["VERSION"], "1.2.3")

    def test_release_must_be_a_footer_link_with_the_exact_tag_and_destination(self) -> None:
        for body in (
            "",
            f"<script>{FOOTER}</script>",
            FOOTER.replace("footer", "main"),
            FOOTER.replace(">v1.2.3", ">v1.2.4"),
            FOOTER.replace("/v1.2.3", "/v1.2.30"),
            FOOTER + FOOTER,
        ):
            with self.subTest(body=body):
                answers = good_site_answers()
                answers[("landing", "/de-DE")] = (200, POLICY, body)
                answers[("docs", "/getting-started/what-calbridge-does")] = (200, POLICY, body)
                self.assertEqual(len(image_run.site_problems(site_fetcher(answers))), 2)

    def test_both_languages_of_both_sites_are_checked(self) -> None:
        self.assertEqual(image_run.site_problems(site_fetcher(good_site_answers())), [])
        pages = good_site_answers()
        self.assertEqual(
            {path for site, path in pages if site == "landing"},
            {"/en-US", "/de-DE", "/en-US/imprint", "/de-DE/privacy"},
        )
        self.assertEqual(len([key for key in pages if key[0] == "docs"]), 2)

    def test_a_page_that_is_not_found_is_a_problem(self) -> None:
        answers = good_site_answers()
        answers[("landing", "/de-DE")] = (404, POLICY, "")
        problems = image_run.site_problems(site_fetcher(answers))
        self.assertEqual(len(problems), 1)
        self.assertIn("landing /de-DE", problems[0])

    def test_an_imprint_without_the_operator_is_a_problem(self) -> None:
        answers = good_site_answers()
        answers[("landing", "/en-US/imprint")] = (200, POLICY, FOOTER)
        problems = image_run.site_problems(site_fetcher(answers))
        self.assertEqual(problems, ["landing /en-US/imprint: the body lacks Example Operator"])

    def test_a_page_without_a_policy_is_a_problem(self) -> None:
        answers = good_site_answers()
        key = ("docs", "/de-DE/getting-started/what-calbridge-does")
        answers[key] = (200, {}, FOOTER)
        problems = image_run.site_problems(site_fetcher(answers))
        self.assertEqual(len(problems), 1)
        self.assertIn("Content-Security-Policy", problems[0])

    def test_a_site_that_does_not_answer_is_a_problem(self) -> None:
        answers = good_site_answers()
        del answers[("landing", "/en-US")]
        self.assertEqual(len(image_run.site_problems(site_fetcher(answers))), 1)


class ApiProblemsTest(unittest.TestCase):
    def test_a_good_api_has_no_problems(self) -> None:
        self.assertEqual(image_run.api_problems(fetcher(good_answers())), [])

    def test_a_wrong_status_is_reported(self) -> None:
        answers = good_answers()
        answers["/readyz"] = (503, GOOD_HEADERS, '{"status":"ready"}')
        problems = image_run.api_problems(fetcher(answers))
        self.assertEqual(len(problems), 1)
        self.assertIn("/readyz: status 503", problems[0])

    def test_a_missing_header_is_reported(self) -> None:
        answers = good_answers()
        headers = {k: v for k, v in GOOD_HEADERS.items() if k != "X-Content-Type-Options"}
        answers["/healthz"] = (200, headers, '{"status":"ok"}')
        problems = image_run.api_problems(fetcher(answers))
        self.assertEqual(len(problems), 1)
        self.assertIn("X-Content-Type-Options", problems[0])

    def test_a_missing_request_id_is_reported(self) -> None:
        answers = good_answers()
        headers = {k: v for k, v in GOOD_HEADERS.items() if k != "X-Request-ID"}
        answers["/healthz"] = (200, headers, '{"status":"ok"}')
        self.assertEqual(len(image_run.api_problems(fetcher(answers))), 1)

    def test_an_unknown_path_that_answers_200_is_reported(self) -> None:
        answers = good_answers()
        answers["/no-such-path"] = (200, GOOD_HEADERS, '{"code":"not_found"}')
        self.assertEqual(len(image_run.api_problems(fetcher(answers))), 1)

    def test_a_connection_error_is_reported(self) -> None:
        problems = image_run.api_problems(fetcher({}))
        self.assertEqual(len(problems), 3)
        self.assertIn("/healthz", problems[0])


class InviteProblemsTest(unittest.TestCase):
    def test_one_link_is_fine(self) -> None:
        self.assertEqual(
            image_run.invite_problems(
                f"http://localhost:3000/invite#{TOKEN}\n", "http://localhost:3000"
            ),
            [],
        )

    def test_other_output_is_reported(self) -> None:
        for output in (
            "",
            "created\n",
            f"http://localhost:3000/invite#{TOKEN}\nextra\n",
            f"https://app.example.com/invite/{TOKEN}\n",
            "http://localhost:3000/invite#short\n",
        ):
            with self.subTest(output=output):
                self.assertEqual(len(image_run.invite_problems(output, "http://localhost:3000")), 1)


class ComposeCommandTest(unittest.TestCase):
    def test_splits_the_command_and_adds_project_and_profile(self) -> None:
        self.assertEqual(
            image_run.compose_command("docker compose", "p1"),
            ["docker", "compose", "--project-name", "p1", "--profile", "app"],
        )


class FreePortTest(unittest.TestCase):
    def test_returns_a_port_that_can_be_bound(self) -> None:
        port = image_run.free_port()
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
            sock.bind(("127.0.0.1", port))


if __name__ == "__main__":
    unittest.main()
