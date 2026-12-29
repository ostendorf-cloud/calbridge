# SPDX-License-Identifier: Elastic-2.0
"""Starts the built image the way it ships and waits until it is healthy.

Runs the Compose profile `app` in a project of its own on free ports, waits until the health
check of the API image succeeds inside its container, until `/readyz` answers on the host,
until the answers carry the security headers and until an invitation can be made with the
command of the image, until the web app, the landing page and the docs site are healthy and
until their pages answer 200 with a Content-Security-Policy header and the imprint names the
operator of Compose. Then it stops everything and
removes the volumes. It runs next to `task dev` and `task up`.

Usage:
    python scripts/image_run.py "<compose command>"
"""

from __future__ import annotations

import os
import re
import shlex
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass
from html.parser import HTMLParser

from release import version_from_tag

RELEASE_TAG = "v1.2.3"

TIMEOUT_SECONDS = 180.0
INTERVAL_SECONDS = 2.0


def compose_command(compose: str, project: str) -> list[str]:
    """Returns the Compose command with the project and the profile of the check."""
    return [*shlex.split(compose), "--project-name", project, "--profile", "app"]


def free_port() -> int:
    """Asks the system for a port nothing listens on."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def wait_until(
    check: Callable[[], bool],
    timeout: float,
    interval: float,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
) -> bool:
    """Calls check until it returns True or the timeout passed."""
    deadline = clock() + timeout
    while True:
        if check():
            return True
        if clock() >= deadline:
            return False
        sleep(interval)


# What an answer of the API has to show: (header, a part of its value).
API_HEADERS = (
    ("Content-Security-Policy", "frame-ancestors 'none'"),
    ("X-Content-Type-Options", "nosniff"),
    ("Referrer-Policy", "same-origin"),
    ("Strict-Transport-Security", "max-age="),
)

# What the API answers: (path, status, a part of the body).
API_PAGES = (
    ("/healthz", 200, '"ok"'),
    ("/readyz", 200, '"ready"'),
    ("/no-such-path", 404, '"not_found"'),
)

Fetch = Callable[[str], tuple[int, dict[str, str], str]]


def api_problems(fetch: Fetch) -> list[str]:
    """Calls the API and returns what is wrong with its answers, empty when all is well."""
    problems: list[str] = []
    for path, want_status, body_part in API_PAGES:
        try:
            status, headers, body = fetch(path)
        except OSError as error:
            problems.append(f"{path}: {error}")
            continue
        lowered = {key.lower(): value for key, value in headers.items()}
        if status != want_status:
            problems.append(f"{path}: status {status}, want {want_status}")
        if body_part not in body:
            problems.append(f"{path}: the body lacks {body_part}")
        for name, part in API_HEADERS:
            if part not in lowered.get(name.lower(), ""):
                problems.append(f"{path}: the header {name} lacks {part}")
        if "x-request-id" not in lowered:
            problems.append(f"{path}: no X-Request-ID header")
    return problems


# The pages of the sites that must answer 200 with a policy. The landing page has a path for
# each language. The docs site has no page below /en-US, because English is its default language
# without a prefix, so its pages are the first page of Getting started in each language.
SITE_PAGES = {
    # The web app is a single page app: a page of each language, and its settings.
    "app": ("/en-US/sign-in", "/de-DE/sign-in", "/config.json"),
    "landing": ("/en-US", "/de-DE", "/en-US/imprint", "/de-DE/privacy"),
    "docs": (
        "/getting-started/what-calbridge-does",
        "/de-DE/getting-started/what-calbridge-does",
    ),
}

FetchSite = Callable[[str, str], tuple[int, dict[str, str], str]]


# A part of the body a page has to hold. Compose gives the landing page an invented operator.
SITE_BODIES = {("landing", "/en-US/imprint"): "Example Operator"}


class FooterRelease(HTMLParser):
    """Read the visible tag inside a footer link, ignoring the screen reader label."""

    def __init__(self) -> None:
        super().__init__()
        self.footer = False
        self.link = False
        self.label = False
        self.text = ""
        self.matches = 0

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        attributes = dict(attrs)
        if tag == "footer":
            self.footer = True
        elif tag == "a" and self.footer:
            url = f"https://github.com/ostendorf-cloud/calbridge/releases/tag/{RELEASE_TAG}"
            self.link = attributes.get("href") == url
            self.text = ""
        elif tag == "span" and self.link:
            self.label = "sr-only" in (attributes.get("class") or "").split()

    def handle_data(self, data: str) -> None:
        if self.link and not self.label:
            self.text += data

    def handle_endtag(self, tag: str) -> None:
        if tag == "span":
            self.label = False
        elif tag == "a":
            if self.link and self.text.strip() == RELEASE_TAG:
                self.matches += 1
            self.link = False
        elif tag == "footer":
            self.footer = False


def site_problems(fetch: FetchSite) -> list[str]:
    """Loads the pages of both sites and returns what is wrong, empty when all is well."""
    problems: list[str] = []
    for site, paths in SITE_PAGES.items():
        for path in paths:
            try:
                status, headers, body = fetch(site, path)
            except OSError as error:
                problems.append(f"{site} {path}: {error}")
                continue
            lowered = {key.lower(): value for key, value in headers.items()}
            if status != 200:
                problems.append(f"{site} {path}: status {status}, want 200")
            if "default-src" not in lowered.get("content-security-policy", ""):
                problems.append(f"{site} {path}: no Content-Security-Policy header")
            if site != "app" and status == 200:
                release = FooterRelease()
                release.feed(body)
                if release.matches != 1:
                    problems.append(f"{site} {path}: expected one footer link to {RELEASE_TAG}")
            want = SITE_BODIES.get((site, path), "")
            if want not in body:
                problems.append(f"{site} {path}: the body lacks {want}")
    return problems


def invite_problems(output: str, app_url: str) -> list[str]:
    """Checks what `invite create` printed: one line, the link, and nothing else."""
    lines = output.strip().splitlines()
    link = re.compile(r"^" + re.escape(app_url) + r"/invite#[A-Za-z0-9_-]{43}$")
    if len(lines) != 1 or not link.fullmatch(lines[0]):
        return [f"invite create printed {output.strip()!r}, not one link of the app"]
    return []


@dataclass
class Steps:
    """What the check does. The tests replace them."""

    up: Callable[[], int]
    healthy: Callable[[], bool]
    ready: Callable[[], bool]
    invite: Callable[[], bool]
    sites_healthy: Callable[[], bool]
    sites: Callable[[], bool]
    logs: Callable[[], object]
    down: Callable[[], object]


def check_image(
    steps: Steps,
    timeout: float = TIMEOUT_SECONDS,
    interval: float = INTERVAL_SECONDS,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
) -> int:
    """Runs the steps and always stops the project. Returns the exit code."""
    try:
        if steps.up() != 0:
            print("image_run: compose up failed", file=sys.stderr)
            steps.logs()
            return 1
        healthy = wait_until(steps.healthy, timeout, interval, clock, sleep)
        if not healthy or not wait_until(steps.ready, timeout, interval, clock, sleep):
            print("image_run: the server did not become healthy", file=sys.stderr)
            steps.logs()
            return 1
        if not steps.invite():
            print("image_run: the invite command did not work", file=sys.stderr)
            steps.logs()
            return 1
        if (
            not wait_until(steps.sites_healthy, timeout, interval, clock, sleep)
            or not steps.sites()
        ):
            print("image_run: the landing page or the docs site did not work", file=sys.stderr)
            steps.logs()
            return 1
        print("image_run: the images are healthy and ready")
        return 0
    finally:
        steps.down()


def real_steps(compose: str) -> Steps:
    """The steps against a real container engine, on free ports."""
    base = compose_command(compose, f"calbridge-image-run-{os.getpid()}")
    api_port = free_port()
    landing_port = free_port()
    docs_port = free_port()
    app_port = free_port()
    app_url = f"http://localhost:{app_port}"
    site_ports = {"app": app_port, "landing": landing_port, "docs": docs_port}
    env = {
        **os.environ,
        "VERSION": version_from_tag(RELEASE_TAG),
        "API_PORT": str(api_port),
        "METRICS_PORT": str(free_port()),
        "POSTGRES_PORT": str(free_port()),
        "APP_PORT": str(app_port),
        "MAIL_PORT": str(free_port()),
        "GOOGLE_STUB_PORT": str(free_port()),
        "MICROSOFT_STUB_PORT": str(free_port()),
        "LANDING_PORT": str(landing_port),
        "DOCS_PORT": str(docs_port),
    }

    def run(arguments: list[str]) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [*base, *arguments], check=False, capture_output=True, text=True, env=env
        )

    def fetch(path: str) -> tuple[int, dict[str, str], str]:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{api_port}{path}", timeout=3) as r:  # noqa: S310
                return r.status, dict(r.headers), r.read().decode()
        except urllib.error.HTTPError as error:
            return error.code, dict(error.headers), error.read().decode()

    def fetch_site(site: str, path: str) -> tuple[int, dict[str, str], str]:
        try:
            with urllib.request.urlopen(  # noqa: S310
                f"http://127.0.0.1:{site_ports[site]}{path}", timeout=3
            ) as r:
                return r.status, dict(r.headers), r.read().decode()
        except urllib.error.HTTPError as error:
            return error.code, dict(error.headers), error.read().decode()

    def sites_healthy() -> bool:
        return all(
            run(["exec", "-T", site, "/static-server", "healthcheck"]).returncode == 0
            for site in site_ports
        )

    def sites() -> bool:
        problems = site_problems(fetch_site)
        for problem in problems:
            print(f"image_run: {problem}", file=sys.stderr)
        return not problems

    def ready() -> bool:
        problems = api_problems(fetch)
        for problem in problems:
            print(f"image_run: {problem}", file=sys.stderr)
        return not problems

    def invite() -> bool:
        created = run(
            [
                "exec",
                "-T",
                "api",
                "/calbridge-server",
                "invite",
                "create",
                "--email",
                "a@example.org",
            ]
        )
        problems = (
            invite_problems(created.stdout, app_url)
            if created.returncode == 0
            else [created.stderr]
        )
        listed = run(["exec", "-T", "api", "/calbridge-server", "invite", "list"])
        if listed.returncode != 0 or "a@example.org" not in listed.stdout:
            problems.append(f"invite list printed {listed.stdout!r}")
        token = created.stdout.strip().rsplit("#", 1)[-1]
        if token and token in listed.stdout:
            problems.append("invite list printed a token")
        for problem in problems:
            print(f"image_run: {problem}", file=sys.stderr)
        return not problems

    return Steps(
        up=lambda: (
            subprocess.run([*base, "up", "--build", "--detach"], check=False, env=env).returncode
        ),
        # The health check of the image, run inside the container.
        healthy=lambda: (
            run(["exec", "-T", "api", "/calbridge-server", "healthcheck"]).returncode == 0
        ),
        ready=ready,
        invite=invite,
        sites_healthy=sites_healthy,
        sites=sites,
        logs=lambda: subprocess.run([*base, "logs"], check=False, env=env),
        down=lambda: subprocess.run([*base, "down", "--volumes"], check=False, env=env),
    )


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: image_run.py <compose command>", file=sys.stderr)
        return 2
    return check_image(real_steps(argv[1]))


if __name__ == "__main__":
    sys.exit(main(sys.argv))
