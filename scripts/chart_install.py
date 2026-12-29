# SPDX-License-Identifier: Elastic-2.0
"""Installs the chart into a throwaway k3s cluster with the images built from the branch.

The cluster is k3s in one container. It is k3s and not kind on purpose: k3s enforces NetworkPolicy
with kube-router, and a new pod waits about two seconds before kube-router lets it through a
policy. The default network of kind (kindnet) enforces no policy at all, so a start-up that fails
in that gap passes on kind.

The check loads the images that the task built and starts PostgreSQL and the Google and Microsoft
stubs from `ci/backing-fixture.yaml` in a namespace of their own. It creates the Secrets and
installs the chart with every component, the NetworkPolicies and the Ingresses on, and an invented
operator. The install runs with `--wait`, `--wait-for-jobs` and `--rollback-on-failure` (the new
name of `--atomic` in Helm 4).

The check then proves:

- Ingress: a pod of the own namespace reaches the API and a pod of another namespace does not.
- Egress: a pod with the labels of the API cannot reach the web app, a pod without them can.
- The policy of the database: it admits the own namespace only.
- Real use: it makes an invitation with the command of the image, uses a test mailbox proof,
  connects a calendar account at the Microsoft stub and finds one of its calendars.

It runs `helm test`, loads the probes of the API, the settings of the web app, the imprint of the
landing page and the probe of the documentation site through the Services, and upgrades twice, with
a changed log level and with the container hardening switched off. `helm test` runs after each
upgrade. A test that did not run, or did not pass, fails the check. The cluster is deleted at the
end, also after a failure. A failure prints the pods, the events and the logs of the API, of the
migration and of the backing services.

Usage:
    python scripts/chart_install.py "<compose command>"

The container engine is the first word of the Compose command.
"""

from __future__ import annotations

import base64
import json
import os
import platform
import re
import secrets
import shlex
import socket
import subprocess
import sys
import tempfile
import time
from collections.abc import Callable, Sequence
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHART = ROOT / "charts" / "calbridge"
POSTGRES_INIT = ROOT / "build" / "postgres" / "initdb"
NAMESPACE = "calbridge"
BACKING = "calbridge-backing"
RELEASE = "calbridge"
API = f"{RELEASE}-api"
WEB = f"{RELEASE}-app"
LANDING = f"{RELEASE}-landing"
DOCS = f"{RELEASE}-docs"
# The cluster image, by tag and digest. The tag is the Kubernetes version of `kubectl` in mise.toml.
K3S_IMAGE = (
    "rancher/k3s:v1.37.4-k3s1@"
    "sha256:df13d70f3ae9f8b4fc60516ef6c78d6f7da7367e41016611ed9a7f2e9b804f9a"
)
# Compose builds these images. The engines name them differently (Podman adds localhost/), so the
# check tags each as localhost/<name>:local and loads that name into the cluster.
BUILT_IMAGES = (
    "calbridge-api:local",
    "calbridge-app:local",
    "calbridge-landing:local",
    "calbridge-docs:local",
    "calbridge-google-stub:local",
    "calbridge-microsoft-stub:local",
)
IMAGE, WEB_IMAGE, LANDING_IMAGE, DOCS_IMAGE, GOOGLE_IMAGE, MICROSOFT_IMAGE = (
    f"localhost/{built}" for built in BUILT_IMAGES
)
# Compose supplies the database pin. The cluster always uses this local tag.
COMPOSE = ROOT / "compose.yaml"
POSTGRES_IMAGE = "localhost/calbridge-ci-postgres:local"
CURL_SOURCE = (
    "docker.io/curlimages/curl:8.24.0@sha256:"
    "7e4453d5b75226300a567e6b7b865d8c0da503d1550bbf5cd57849d69c8d9d4c"
)
CURL_IMAGE = "localhost/calbridge-ci-curl:local"
# The public address of the API in this installation. The server answers requests for its host only.
PUBLIC_HOST = "localhost:8080"
APP_URL = "http://localhost:3000"
# The addresses of the stubs as pods of the own namespace reach them.
GOOGLE_URL = f"http://google-stub.{BACKING}:8090"
MICROSOFT_URL = f"http://microsoft-stub.{BACKING}:8091"
# The address the invitation is made for, and the one typed at both stubs.
EMAIL = "user@example.com"
# A calendar of the Microsoft stub. It appears only when the connect went all the way.
CALENDAR = "Holidays"
# The labels that the policy of the API selects.
API_LABELS = (
    f"app.kubernetes.io/name={RELEASE},app.kubernetes.io/instance={RELEASE},"
    "app.kubernetes.io/component=api"
)

# Reads the link of an invitation from standard input, uses a test mailbox proof, connects a
# calendar account at the Microsoft stub and looks for one of its calendars. The link is never
# printed: its token signs a person up.
REAL_USE = f"""
set -eu
read -r link
token=${{link#*#}}
api=http://{PUBLIC_HOST}
req() {{
  curl --silent --show-error --connect-timeout 5 --max-time 30 \
    --connect-to {PUBLIC_HOST}:{API}:8080 --connect-to localhost:3000:{API}:8080 \
    --cookie /tmp/jar --cookie-jar /tmp/jar "$@"
}}
# A new pod and a new Service need a moment, so the calls try again after a fixed pause.
redirect() {{
  req --retry 15 --retry-delay 2 --retry-all-errors \
    --output /dev/null --write-out '%{{redirect_url}}' "$@"
}}
# A stub shows a form. Its fields are the query of the address, plus the e-mail address.
approve() {{
  redirect --data "${{1#*\\?}}" --data-urlencode "email={EMAIL}" "${{1%%\\?*}}"
}}
# Wait for this pod to reach the API before sending the single-use invitation.
req --fail --retry 5 --retry-delay 2 --retry-all-errors --retry-max-time 30 \
  --output /dev/null "$api/healthz"
req --fail --output /dev/null -H 'Origin: {APP_URL}' -H 'Content-Type: application/json' \
  --data '{{"email":"{EMAIL}","password":"calendar test signup",'\
'"invited_signup":{{"token":"'"$token"'","confirmation":"{"A" * 43}"}}}}' \
  "$api/auth/v1/accounts"
req --fail --output /dev/null "$api/v1/me"
echo "signed in"
authorize=$(redirect "$api/v1/connect/microsoft/start")
callback=$(approve "$authorize")
result=$(redirect "$callback")
result=$(redirect "$result")
echo "connected: $result"
req --fail --output /tmp/grants "$api/v1/grants"
cat /tmp/grants
echo
grep -q '{CALENDAR}' /tmp/grants
"""


# The pods of an ingress, egress or database proof wait first, because kube-router needs a moment
# before a new pod is bound by its policy, and then try for the same bounded time.
def reach(url: str) -> str:
    """A script that ends with 0 when the address answers."""
    return f"""
sleep 5
exec curl --silent --show-error --fail --output /dev/null --connect-timeout 2 --max-time 5 \
  --retry 5 --retry-delay 2 --retry-all-errors --retry-max-time 30 {url}
"""


REACH_API = reach(f"http://{API}.{NAMESPACE}:8080/healthz")
REACH_WEB = reach(f"http://{WEB}:3000/healthz")
REACH_DATABASE = f"""
sleep 5
for try in 1 2 3 4 5; do
  pg_isready -h postgres.{BACKING} -t 3 && exit 0
  sleep 2
done
exit 1
"""


def database_url(role: str) -> str:
    """The roles of compose.yaml and build/postgres/initdb, whose passwords are their names."""
    return f"postgres://{role}:{role}@postgres.{BACKING}:5432/calbridge?sslmode=disable"


def new_secrets() -> dict[str, str]:
    """The Secrets of the throwaway installation. The encryption key is new in every run."""
    key = base64.b64encode(secrets.token_bytes(32)).decode("ascii")
    return {
        "calbridge-database": f"url={database_url('calbridge_api')}",
        "calbridge-database-owner": f"url={database_url('calbridge')}",
        "calbridge-google": "clientSecret=calbridge-local-secret",
        "calbridge-microsoft": "clientSecret=calbridge-local-microsoft-secret",
        "calbridge-keys": f"keys=install:{key}",
    }


Runner = Callable[[Sequence[str]], int]
Capture = Callable[[Sequence[str]], tuple[int, str]]
Writer = Callable[[str, str], None]
Feeder = Callable[[Sequence[str], str], int]


@dataclass(frozen=True)
class Step:
    """One command. With expect the output of the command must equal it, with contains it must
    hold it. With blocked the command must fail. With retries a failing command runs again after
    a pause. With write_to the output goes to that file, after the text of replace (old, new) is
    swapped. With read_from that file is the standard input of the command."""

    label: str
    command: list[str]
    expect: str | None = None
    contains: str | None = None
    blocked: bool = False
    retries: int = 0
    write_to: str | None = None
    replace: tuple[str, str] | None = None
    read_from: str | None = None


# The invented operator of the legal pages. The imprint shows the name.
OPERATOR = "Example Operator"
# The Service, the path below it and the text the answer must hold.
ADDRESSES = (
    (API, "/healthz", "ok"),
    (API, "/readyz", "ready"),
    (WEB, "/config.json", APP_URL),
    (LANDING, "/en-US/imprint/", OPERATOR),
    (DOCS, "/healthz", "ok"),
)


def engine_of(compose: str) -> str:
    """Returns the container engine, the first word of the Compose command."""
    return shlex.split(compose)[0]


def save_command(engine: str, image: str, archive: str, machine: str) -> list[str]:
    """Saves one image to an archive. Docker saves only the platform of the cluster: an image
    pulled by digest has no content for the other platforms, and the import would fail."""
    command = [engine, "save", "--output", archive]
    if engine == "docker":
        arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(
            machine.lower(), machine
        )
        command += ["--platform", f"linux/{arch}"]
    return [*command, image]


def cluster_name(pid: int) -> str:
    return f"{RELEASE}-chart-{pid}"


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def install_arguments() -> list[str]:
    """The values that point the chart at the local images and the stubs, and switch on the
    NetworkPolicies and the Ingresses. The policy admits the pods of the own namespace, and the
    database and the stubs are the backing namespace."""
    values = {
        "api.imageRepository": IMAGE.rsplit(":", 1)[0],
        "api.imageTag": "local",
        "api.imagePullPolicy": "Never",
        "app.imageRepository": WEB_IMAGE.rsplit(":", 1)[0],
        "app.imageTag": "local",
        "app.imagePullPolicy": "Never",
        "landing.enabled": "true",
        "landing.imageRepository": LANDING_IMAGE.rsplit(":", 1)[0],
        "landing.imageTag": "local",
        "landing.imagePullPolicy": "Never",
        "docs.enabled": "true",
        "docs.imageRepository": DOCS_IMAGE.rsplit(":", 1)[0],
        "docs.imageTag": "local",
        "docs.imagePullPolicy": "Never",
        "operator.name": OPERATOR,
        "operator.street": "Example Street 1",
        # Not digits only: --set would read a number, and the schema wants text.
        "operator.postalCode": "AB1 2CD",
        "operator.city": "Example City",
        "operator.email": "legal@example.com",
        "networkPolicyEnabled": "true",
        "api.ingressEnabled": "true",
        "api.ingressHost": "example.test",
        "app.ingressEnabled": "true",
        "app.ingressHost": "app.example.test",
        "landing.ingressEnabled": "true",
        "landing.ingressHost": "landing.example.test",
        "docs.ingressEnabled": "true",
        "docs.ingressHost": "docs.example.test",
        "apiUrl": f"http://{PUBLIC_HOST}",
        "appUrl": APP_URL,
        "api.databaseUrlSecretName": "calbridge-database",
        "api.encryptionKeysSecretName": "calbridge-keys",
        "api.encryptionKeyId": "install",
        "api.microsoftClientId": "calbridge-local-microsoft",
        "api.microsoftClientSecretName": "calbridge-microsoft",
        "migrate.databaseUrlSecretName": "calbridge-database-owner",
    }
    arguments: list[str] = []
    for key, value in values.items():
        arguments += ["--set", f"{key}={value}"]
    # The addresses that replace a provider are no values of the chart: they are for stand-ins.
    stubs = {
        "CALBRIDGE_MICROSOFT_AUTH_URL": f"{MICROSOFT_URL}/common/oauth2/v2.0/authorize",
        "CALBRIDGE_MICROSOFT_LOGIN_URL": MICROSOFT_URL,
        "CALBRIDGE_MICROSOFT_GRAPH_URL": f"{MICROSOFT_URL}/v1.0",
    }
    backing = [{"namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": BACKING}}}]
    ports = [{"port": port, "protocol": "TCP"} for port in (8090, 8091)]
    sets = {
        "api.extraEnv": [{"name": name, "value": value} for name, value in stubs.items()],
        # A pod selector without a namespace selector means the namespace of the policy.
        "networkPolicyIngressFrom": [{"podSelector": {}}],
        "networkPolicyDatabaseTo": backing,
        "networkPolicyExtraEgress": [{"to": backing, "ports": ports}],
    }
    for key, setting in sets.items():
        arguments += ["--set-json", f"{key}={json.dumps(setting, separators=(',', ':'))}"]
    return arguments


def cluster_command(engine: str, name: str, port: int) -> list[str]:
    """Starts k3s. Traefik, the load balancer and the metrics server are off: the check needs none
    of them. The network policy controller, the storage class and the DNS stay on."""
    return [
        engine, "run", "--detach", "--name", name, "--privileged",
        "--tmpfs", "/run", "--tmpfs", "/var/run",
        "--publish", f"127.0.0.1:{port}:6443",
        K3S_IMAGE, "server",
        "--disable=traefik", "--disable=servicelb", "--disable=metrics-server",
        "--tls-san=127.0.0.1", "--write-kubeconfig-mode=644",
    ]  # fmt: skip


def shell_command(
    kubeconfig: str,
    name: str,
    namespace: str,
    image: str,
    script: str,
    labels: str | None = None,
) -> list[str]:
    """A pod that runs a shell script, prints what it says and ends with its exit code."""
    label = ["--labels", labels] if labels else []
    return [
        "kubectl", "--kubeconfig", kubeconfig, "run", name, "--namespace", namespace, *label,
        "--rm", "--stdin", "--restart=Never", "--image", image, "--image-pull-policy=Never",
        "--command", "--", "sh", "-c", script,
    ]  # fmt: skip


def image_steps(engine: str, name: str, archive_dir: str, image: str) -> list[Step]:
    """Loads one image of the host into the cluster."""
    file = image.split("/")[-1].split(":")[0] + ".tar"
    archive = str(Path(archive_dir) / file)
    return [
        Step(f"save {image}", save_command(engine, image, archive, platform.machine())),
        Step(f"copy {image}", [engine, "cp", archive, f"{name}:/tmp/{file}"]),
        Step(
            f"import {image}",
            [engine, "exec", name, "ctr", "--namespace", "k8s.io", "images", "import",
             f"/tmp/{file}"],
        ),
    ]  # fmt: skip


class ComposeError(ValueError):
    """The Compose database image cannot be read or used."""


def compose_child(
    path: Path, lines: list[tuple[int, str]], key: str, parent: int = 0
) -> tuple[int, str, list[tuple[int, str]]]:
    """Find one direct child in a block mapping and isolate its indented lines."""
    indent = len(lines[0][1]) - len(lines[0][1].lstrip()) if parent and lines else 0
    found = None
    children: list[tuple[int, str]] = []
    collecting = False
    for number, line in lines:
        if len(line) - len(line.lstrip()) > indent:
            if collecting:
                children.append((number, line))
            continue
        collecting = False
        name, separator, value = line.strip().partition(":")
        if not separator or name.rstrip() not in (key, f'"{key}"', f"'{key}'"):
            continue
        if found:
            raise ComposeError(f"{path}:{number}: duplicate {key}")
        if value and not value.startswith(" "):
            raise ComposeError(f"{path}:{number}: expected a space after {key}:")
        found = (number, value.strip())
        collecting = True
    if not found:
        location = f"{path}:{parent}" if parent else str(path)
        raise ComposeError(f"{location}: missing {key}")
    return *found, children


def qualify_image(image: str) -> str:
    """Require a tagged digest and make Docker Hub names explicit for Podman."""
    component = r"[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*"
    label = r"[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?"
    registry = rf"{label}(?:\.{label})*(?::[0-9]+)?"
    first, slash, _ = image.partition("/")
    explicit = slash and (first == "localhost" or "." in first or ":" in first)
    prefix = rf"{registry}/" if explicit else ""
    if not re.fullmatch(
        rf"{prefix}{component}(?:/{component})*:\w[\w.-]{{0,127}}@sha256:[a-f0-9]{{64}}",
        image,
        re.ASCII,
    ):
        raise ValueError("expected repository:tag@sha256: followed by 64 lowercase hex digits")
    if explicit:
        return image
    return ("docker.io/" if slash else "docker.io/library/") + image


def postgres_source(path: Path = COMPOSE) -> str:
    """Read only the services.postgres.image block path in Compose."""
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as error:
        raise ComposeError(f"{path}: cannot read Compose file: {error}") from error

    lines = []
    for number, raw in enumerate(text.splitlines(), 1):
        line = re.sub(r"(?:^|\s)#.*$", "", raw).rstrip()
        if line:
            lines.append((number, line))

    parent = 0
    for key in ("services", "postgres"):
        parent, value, lines = compose_child(path, lines, key, parent)
        if value:
            raise ComposeError(f"{path}:{parent}: expected a block mapping for {key}")
    number, image, children = compose_child(path, lines, "image", parent)
    if children:
        raise ComposeError(f"{path}:{number}: expected a single-line image")
    if len(image) >= 2 and image[0] in ("'", '"') and image[-1] == image[0]:
        image = image[1:-1]
    try:
        return qualify_image(image)
    except ValueError as error:
        raise ComposeError(f"{path}:{number}: invalid postgres image: {error}") from error


def setup_steps(
    engine: str, name: str, archive_dir: str, port: int, compose_path: Path = COMPOSE
) -> list[Step]:
    """The cluster, the images, the namespaces, the Secrets and the backing services."""
    source = postgres_source(compose_path)
    kubeconfig = str(Path(archive_dir) / "kubeconfig")
    kubectl = ["kubectl", "--kubeconfig", kubeconfig]
    namespaced = [*kubectl, "--namespace", NAMESPACE]
    backing = [*kubectl, "--namespace", BACKING]
    images: list[Step] = [
        *(
            Step(f"tag localhost/{built}", [engine, "tag", built, f"localhost/{built}"])
            for built in BUILT_IMAGES
        ),
        Step("pull the database", [engine, "pull", source]),
        Step("tag the database", [engine, "tag", source, POSTGRES_IMAGE]),
        Step("pull curl", [engine, "pull", CURL_SOURCE]),
        Step("tag curl", [engine, "tag", CURL_SOURCE, CURL_IMAGE]),
    ]
    for image in (*(f"localhost/{built}" for built in BUILT_IMAGES), POSTGRES_IMAGE, CURL_IMAGE):
        images += image_steps(engine, name, archive_dir, image)
    secret_steps = [
        Step(
            f"create the Secret {secret}",
            [*namespaced, "create", "secret", "generic", secret, f"--from-literal={literal}"],
        )
        for secret, literal in new_secrets().items()
    ]
    return [
        Step("start the cluster", cluster_command(engine, name, port)),
        Step(
            "read the kubeconfig",
            [engine, "exec", name, "cat", "/etc/rancher/k3s/k3s.yaml"],
            retries=60,
            write_to=kubeconfig,
            replace=("https://127.0.0.1:6443", f"https://127.0.0.1:{port}"),
        ),
        Step(
            "wait for the node",
            [*kubectl, "wait", "--for=condition=Ready", "node", "--all", "--timeout=10s"],
            retries=30,
        ),
        *images,
        Step("create the namespace", [*kubectl, "create", "namespace", NAMESPACE]),
        Step("create the backing namespace", [*kubectl, "create", "namespace", BACKING]),
        *secret_steps,
        Step(
            "create the files of the database",
            [*backing, "create", "configmap", "postgres-init",
             f"--from-file={POSTGRES_INIT / '01-api-role.sql'}"],
        ),
        Step(
            "start the backing services",
            [*backing, "apply", "--filename", str(CHART / "ci" / "backing-fixture.yaml")],
        ),
        Step(
            "wait for the backing services",
            [*backing, "wait", "--for=condition=Ready", "pod/postgres", "pod/google-stub",
             "pod/microsoft-stub", "--timeout=180s"],
        ),
    ]  # fmt: skip


def real_use_steps(kubeconfig: str) -> list[Step]:
    """Uses the installation as a person does, through the policy of the API: the database with
    the role of the server, the invitation, the sign-in, the providers and the encryption key."""
    link = str(Path(kubeconfig).parent / "invitation")
    exec_api = ["kubectl", "--kubeconfig", kubeconfig, "--namespace", NAMESPACE, "exec"]
    return [
        Step(
            "make an invitation",
            [*exec_api, f"deployment/{API}", "--", "/calbridge-server", "invite", "create",
             "--email", EMAIL],
            write_to=link,
        ),
        # Only the disposable cluster uses a fixed confirmation instead of a mail server.
        Step(
            "provide the mailbox confirmation in the fixture",
            ["kubectl", "--kubeconfig", kubeconfig, "--namespace", BACKING, "exec", "postgres",
             "--", "psql", "-U", "calbridge", "-d", "calbridge", "-v", "ON_ERROR_STOP=1",
             "-c", "UPDATE accounts_go.invitations SET confirmation_hash="
             "sha256(convert_to(repeat('A',43),'UTF8')),"
             "confirmation_expires_at=now()+interval '10 minutes' "
             f"WHERE email_key='{EMAIL}' AND uses=0"],
        ),
        Step(
            "sign in, connect a calendar account and find its calendar",
            shell_command(kubeconfig, "real-use", NAMESPACE, CURL_IMAGE, REAL_USE),
            read_from=link,
        ),
    ]  # fmt: skip


def address_steps(kubeconfig: str) -> list[Step]:
    """Loads the probes and the settings of the web app through the Services."""
    steps_: list[Step] = []
    for service, path, text in ADDRESSES:
        raw = f"/api/v1/namespaces/{NAMESPACE}/services/{service}:http/proxy{path}"
        steps_.append(
            Step(
                f"load {path}",
                ["kubectl", "--kubeconfig", kubeconfig, "get", "--raw", raw],
                contains=text,
                retries=15,
            )
        )
    return steps_


def policy_steps(kubeconfig: str) -> list[Step]:
    """Proves both directions of the policy of the chart, and the one of the database. Each
    blocked pod has a control first, else a broken image would pass as blocked."""
    web = (kubeconfig, NAMESPACE, CURL_IMAGE, REACH_WEB)
    return [
        Step(
            "reach the API from a pod of its namespace",
            shell_command(kubeconfig, "policy-allowed", NAMESPACE, CURL_IMAGE, REACH_API),
            retries=2,
        ),
        Step(
            "see the policy block a pod of another namespace",
            shell_command(kubeconfig, "policy-blocked", "default", CURL_IMAGE, REACH_API),
            blocked=True,
        ),
        Step(
            "reach the web app from a pod without the labels of the API",
            shell_command(web[0], "egress-allowed", *web[1:]),
        ),
        Step(
            "see the policy keep a pod with the labels of the API from the web app",
            shell_command(web[0], "egress-blocked", *web[1:], labels=API_LABELS),
            blocked=True,
        ),
        Step(
            "reach the database from the namespace of the chart",
            shell_command(
                kubeconfig, "database-allowed", NAMESPACE, POSTGRES_IMAGE, REACH_DATABASE
            ),
        ),
        Step(
            "see the database refuse a pod of another namespace",
            shell_command(
                kubeconfig, "database-blocked", "default", POSTGRES_IMAGE, REACH_DATABASE
            ),
            blocked=True,
        ),
    ]


def hardening_off_arguments() -> list[str]:
    """Switches the hardening of every pod off, with contexts of the operator."""
    pod = '{"runAsNonRoot":true,"runAsUser":65532,"fsGroup":65532}'
    container = '{"readOnlyRootFilesystem":true}'
    arguments: list[str] = []
    for component in ("api", "app", "landing", "docs"):
        arguments += ["--set", f"{component}.hardeningEnabled=false"]
        arguments += ["--set-json", f"{component}.podSecurityContext={pod}"]
        arguments += ["--set-json", f"{component}.securityContext={container}"]
    return arguments


def helm_steps(kubeconfig: str) -> list[Step]:
    """Install, the policy proof, then two upgrades, each followed by the chart tests and a look
    at their pod."""
    kubectl = ["kubectl", "--kubeconfig", kubeconfig, "--namespace", NAMESPACE]
    base = ["--kubeconfig", kubeconfig, "--namespace", NAMESPACE]
    wait = ["--wait", "--wait-for-jobs", "--rollback-on-failure", "--timeout", "5m"]
    chart_test = ["helm", "test", RELEASE, *base, "--timeout", "3m", "--logs"]
    # The pod of the test hook stays after a pass, so a test that never ran is noticed.
    test_pod = [
        *kubectl,
        "get",
        "pods",
        "--selector",
        "app.kubernetes.io/component=test",
        "--output",
        "jsonpath={.items[*].status.phase}",
    ]
    upgrade = ["helm", "upgrade", RELEASE, str(CHART), *base, *wait, "--reuse-values"]
    return [
        Step(
            "install the chart",
            ["helm", "install", RELEASE, str(CHART), *base, *wait] + install_arguments(),
        ),
        *policy_steps(kubeconfig),
        Step("run the chart tests", chart_test),
        Step("see the chart test pod pass", test_pod, "Succeeded"),
        *address_steps(kubeconfig),
        *real_use_steps(kubeconfig),
        Step("upgrade with a changed log level", [*upgrade, "--set", "api.logLevel=debug"]),
        Step("run the chart tests after the upgrade", chart_test),
        Step("see the chart test pod pass after the upgrade", test_pod, "Succeeded"),
        Step(
            "upgrade with the hardening switched off",
            # Not ci/hardening-off-values.yaml: it renders on its own, so its addresses would
            # replace the ones of the test.
            [*upgrade, *hardening_off_arguments()],
        ),
        Step("run the chart tests with the hardening off", chart_test),
        Step("see the chart test pod pass with the hardening off", test_pod, "Succeeded"),
    ]


def steps(
    engine: str, name: str, archive_dir: str, port: int, compose_path: Path = COMPOSE
) -> list[Step]:
    kubeconfig = str(Path(archive_dir) / "kubeconfig")
    return [*setup_steps(engine, name, archive_dir, port, compose_path), *helm_steps(kubeconfig)]


def diagnose_commands(engine: str, name: str, archive_dir: str) -> list[list[str]]:
    """What a person needs after a failure: the pods, the events, the description of the pods and
    the logs of the API, of the migration and of the backing services."""
    kubeconfig = str(Path(archive_dir) / "kubeconfig")
    kubectl = ["kubectl", "--kubeconfig", kubeconfig]
    mine = [*kubectl, "--namespace", NAMESPACE]
    backing = [*kubectl, "--namespace", BACKING]
    logs = ["--prefix", "--all-containers", "--ignore-errors", "--tail=50"]
    return [
        [*kubectl, "get", "pods,networkpolicies", "--all-namespaces", "--output", "wide"],
        [*mine, "get", "events", "--sort-by", ".lastTimestamp"],
        [*mine, "logs", "--selector", "app.kubernetes.io/component=api", *logs],
        [*mine, "logs", "--selector", "app.kubernetes.io/component=migrate", *logs],
        *(
            [*backing, "logs", "--selector", f"app={app}", *logs]
            for app in ("postgres", "google-stub", "microsoft-stub")
        ),
        [*backing, "get", "events", "--sort-by", ".lastTimestamp"],
        [*mine, "describe", "pods"],
        ["helm", "history", RELEASE, "--kubeconfig", kubeconfig, "--namespace", NAMESPACE],
        [engine, "logs", "--tail", "40", name],
    ]  # fmt: skip


def run_step(
    step: Step,
    run: Runner,
    capture: Capture,
    write: Writer,
    pause: Callable[[float], None],
    feed: Feeder,
) -> bool:
    """Runs one step, again after a pause when it has retries. Returns whether it passed."""
    attempts = step.retries + 1
    ok = False
    for attempt in range(attempts):
        if attempt:
            pause(2)
        last = attempt == attempts - 1
        if step.read_from is not None:
            ok = feed(step.command, step.read_from) == 0
        elif step.write_to is not None:
            code, output = capture(step.command)
            ok = code == 0 and output != ""
            if ok:
                text = output
                if step.replace is not None:
                    text = text.replace(*step.replace)
                write(step.write_to, text)
        elif step.blocked:
            ok = run(step.command) != 0
            if ok is False and last:
                print(
                    "chart_install: the command succeeded, it should have failed", file=sys.stderr
                )
        elif step.contains is not None:
            code, output = capture(step.command)
            ok = code == 0 and step.contains in output
            if not ok and last:
                print(f"chart_install: {step.contains!r} is not in the answer", file=sys.stderr)
        elif step.expect is None:
            ok = run(step.command) == 0
        else:
            code, output = capture(step.command)
            ok = code == 0 and output.strip() == step.expect
            if not ok and last:
                print(
                    f"chart_install: expected {step.expect!r}, got {output.strip()!r}",
                    file=sys.stderr,
                )
        if ok:
            break
    return ok


def run_install(
    engine: str,
    name: str,
    archive_dir: str,
    port: int,
    run: Runner,
    capture: Capture,
    write: Writer,
    feed: Feeder,
    pause: Callable[[float], None] = time.sleep,
    compose_path: Path = COMPOSE,
) -> int:
    """Runs the plan and always deletes the cluster. Returns the exit code."""
    # Validate Compose before cleanup can remove a cluster we never started.
    plan = steps(engine, name, archive_dir, port, compose_path)
    try:
        for step in plan:
            if not run_step(step, run, capture, write, pause, feed):
                print(f"chart_install: failed to {step.label}", file=sys.stderr)
                for diagnose in diagnose_commands(engine, name, archive_dir):
                    print("== diagnosis:", " ".join(diagnose), flush=True)
                    run(diagnose)
                return 1
        print("chart_install: the chart installed, upgraded twice and its tests passed")
        return 0
    finally:
        run([engine, "rm", "--force", "--volumes", name])


def main(argv: list[str], compose_path: Path = COMPOSE) -> int:
    if len(argv) != 2:
        print("usage: chart_install.py <compose command>", file=sys.stderr)
        return 2
    engine = engine_of(argv[1])

    def run(command: Sequence[str]) -> int:
        print("+", " ".join(command), flush=True)
        return subprocess.run(list(command), check=False).returncode  # noqa: S603

    def capture(command: Sequence[str]) -> tuple[int, str]:
        result = subprocess.run(  # noqa: S603
            list(command), check=False, capture_output=True, text=True
        )
        return result.returncode, result.stdout

    def write(path: str, text: str) -> None:
        Path(path).write_text(text, encoding="utf-8")

    def feed(command: Sequence[str], path: str) -> int:
        print("+", " ".join(command), flush=True)
        with Path(path).open("rb") as source:
            return subprocess.run(  # noqa: S603
                list(command), check=False, stdin=source
            ).returncode

    with tempfile.TemporaryDirectory() as archive_dir:
        try:
            return run_install(
                engine,
                cluster_name(os.getpid()),
                archive_dir,
                free_port(),
                run,
                capture,
                write,
                feed,
                compose_path=compose_path,
            )
        except ComposeError as error:
            print(f"chart_install: {error}", file=sys.stderr)
            return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
