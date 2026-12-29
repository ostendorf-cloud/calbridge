# SPDX-License-Identifier: Elastic-2.0
"""Runs the browser tests of the web app against the images, the way they ship.

Starts the Compose profile `app` in a project of its own on free ports: PostgreSQL, the API, the
Google stub, the Microsoft stub and the web app. Waits until the API and the app answer, then
runs Playwright with the addresses and the Compose command in the environment, and always stops
the project and removes its volumes. It runs next to `task dev` and `task up`.

Usage:
    python scripts/e2e.py "<compose command>"
"""

from __future__ import annotations

import os
import shlex
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass

from release import version_from_tag

RELEASE_TAG = "v1.2.3"

TIMEOUT_SECONDS = 240.0
INTERVAL_SECONDS = 2.0
PORT_NAMES = (
    "API_PORT",
    "APP_PORT",
    "GOOGLE_STUB_PORT",
    "MICROSOFT_STUB_PORT",
    "METRICS_PORT",
    "POSTGRES_PORT",
    "MAIL_PORT",
)


def free_ports(count: int) -> list[int]:
    """Asks the system for ports nothing listens on. All sockets stay open until all are known."""
    sockets = [socket.socket(socket.AF_INET, socket.SOCK_STREAM) for _ in range(count)]
    try:
        for sock in sockets:
            sock.bind(("127.0.0.1", 0))
        return [int(sock.getsockname()[1]) for sock in sockets]
    finally:
        for sock in sockets:
            sock.close()


def environment(
    base: dict[str, str], ports: list[int], project: str, compose: str
) -> dict[str, str]:
    """The environment of Compose and of Playwright for one run."""
    values = dict(zip(PORT_NAMES, (str(port) for port in ports), strict=True))
    return {
        **base,
        **values,
        "VERSION": version_from_tag(RELEASE_TAG),
        "E2E_RELEASE_TAG": RELEASE_TAG,
        "E2E_APP_URL": f"http://localhost:{values['APP_PORT']}",
        "E2E_API_URL": f"http://localhost:{values['API_PORT']}",
        "E2E_MICROSOFT_STUB_URL": f"http://localhost:{values['MICROSOFT_STUB_PORT']}",
        # The shortest interval, so a test sees a copy soon.
        "SYNC_INTERVAL": "1m",
        "E2E_COMPOSE": compose,
        "E2E_PROJECT": project,
    }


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


@dataclass
class Steps:
    """What the check does. The tests replace them."""

    up: Callable[[], int]
    ready: Callable[[], bool]
    test: Callable[[], int]
    logs: Callable[[], object]
    down: Callable[[], object]


def run_e2e(
    steps: Steps,
    timeout: float = TIMEOUT_SECONDS,
    interval: float = INTERVAL_SECONDS,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
) -> int:
    """Runs the steps and always stops the project. Returns the exit code."""
    try:
        if steps.up() != 0:
            print("e2e: compose up failed", file=sys.stderr)
            steps.logs()
            return 1
        if not wait_until(steps.ready, timeout, interval, clock, sleep):
            print("e2e: the stack did not become ready", file=sys.stderr)
            steps.logs()
            return 1
        code = steps.test()
        if code != 0:
            steps.logs()
        return code
    finally:
        steps.down()


def real_steps(compose: str) -> Steps:
    """The steps against a real container engine, on free ports."""
    project = f"calbridge-e2e-{os.getpid()}"
    base = [*shlex.split(compose), "--project-name", project, "--profile", "app"]
    env = environment(dict(os.environ), free_ports(len(PORT_NAMES)), project, compose)

    def answers(url: str) -> bool:
        try:
            with urllib.request.urlopen(url, timeout=3) as response:  # noqa: S310
                return bool(response.status == 200)
        except urllib.error.URLError, OSError:
            return False

    return Steps(
        up=lambda: (
            subprocess.run([*base, "up", "--build", "--detach"], check=False, env=env).returncode
        ),
        ready=lambda: (
            answers(f"{env['E2E_API_URL']}/readyz") and answers(f"{env['E2E_APP_URL']}/config.json")
        ),
        test=lambda: (
            subprocess.run(
                ["pnpm", "--filter", "@calbridge/app", "exec", "playwright", "test"],
                check=False,
                env=env,
            ).returncode
        ),
        logs=lambda: subprocess.run([*base, "logs"], check=False, env=env),
        down=lambda: subprocess.run([*base, "down", "--volumes"], check=False, env=env),
    )


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: e2e.py <compose command>", file=sys.stderr)
        return 2
    return run_e2e(real_steps(argv[1]))


if __name__ == "__main__":
    sys.exit(main(sys.argv))
