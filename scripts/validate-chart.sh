#!/usr/bin/env bash
# Validates charts/calbridge: a must-succeed set for its default values and every documented
# non-default combination, and a must-fail set proving every templates/validations.yaml and
# templates/httproute.yaml guard actually rejects the values it is meant to reject. Shared by
# task lint:helm and task validate:kubeconform so CI and a local run check the exact same
# combinations. Every combination, succeed and fail alike, also carries the baseline below:
# config.databaseUrl, config.databaseUser and existingSecret.name have no usable default and are
# required by values.schema.json, so even "default values" fails to render without them.
#
# Takes exactly one mode argument:
#   lint        - helm lint over the must-succeed set, then helm template over the must-fail
#                 set, one job per check (Taskfile's lint:helm / CI's helm-lint job)
#   kubeconform - helm template piped into kubeconform, its own job (CI's kubeconform job)
# kept as two modes of one script, not two near-duplicate scripts, so the combinations below
# live in exactly one place.
#
# The must-fail set is checked with helm template, never helm lint: a template's fail call is
# only logged by helm lint, which still reports "0 chart(s) failed" and exits zero, so a lint
# pass proves nothing about a guard built on fail. helm template propagates that fail as a
# non-zero exit, so each must-fail entry asserts both the non-zero exit and the exact message
# its guard names, which also catches a guard that starts failing for the wrong reason.
#
# kubeconform's own default schema location has no schema for a Gateway API HTTPRoute: it
# is a CustomResourceDefinition, not a built in Kubernetes type, so the default registry
# never carries it. The "-schema-location default" below keeps every built in resource on
# kubeconform's normal, self updating registry, and the second "-schema-location" adds
# Datree's CRDs-catalog (https://github.com/datreeio/CRDs-catalog) as a second lookup for
# anything the first one does not resolve, HTTPRoute included: this is kubeconform's own
# documented way to validate a custom resource, not "-ignore-missing-schemas", which would
# silently stop validating every resource this combination of locations cannot resolve,
# defeating the point of running kubeconform at all. Pinned to a commit rather than "main",
# so the schema this job validates against cannot change under CI; bump it by hand when the
# Gateway API HTTPRoute schema itself needs a newer one.
set -euo pipefail

mode="${1:?usage: validate-chart.sh <lint|kubeconform>}"

case "$mode" in
  lint|kubeconform) ;;
  *)
    echo "validate-chart: unknown mode '${mode}', expected 'lint' or 'kubeconform'" >&2
    exit 1
    ;;
esac

chart="charts/calbridge"

# config.databaseUrl, config.databaseUser, migrationJob.databaseUser and
# existingSecret.name have no usable default (see values.yaml) and are
# required by values.schema.json, so every combination below needs them
# set, the default values combination included. landing.config.appUrl is
# the landing server's own equivalent: no usable default either, and
# required the same way, and so are the five landing.config.operator fields. The postal code
# carries a letter on purpose: helm --set reads a bare digit string as a number, which the
# schema rejects, and a leading zero would be lost.
baseline="existingSecret.name=calbridge-secrets,config.databaseUrl=postgres://postgres.example.svc:5432/calbridge?sslmode=require,config.databaseUser=calbridge_app,migrationJob.databaseUser=calbridge_migrator,landing.config.appUrl=https://app.calbridge.example.com,landing.config.operator.name=Example Operator,landing.config.operator.street=Example Street 1,landing.config.operator.postalCode=D-10115,landing.config.operator.city=Example City,landing.config.operator.email=legal@calbridge.example.org"

# What an enabled route needs on top of baseline. The render fails without it:
# the trusted proxy range of the application or the MCP server, and the ingress controller
# peer of the workload's NetworkPolicy. The landing server has no trusted proxy setting.
# The backslashes keep --set from splitting the label key at its dots.
# app_np and mcp_np are the policy half alone, for the must-fail entries that test the trusted
# proxy guard with the policy source in place.
app_np="networkPolicy.ingressController.from[0].podSelector.matchLabels.app\.kubernetes\.io/name=ingress-nginx"
mcp_np="mcp.networkPolicy.ingressController.from[0].podSelector.matchLabels.app\.kubernetes\.io/name=ingress-nginx"
app_route="config.trustedProxyCIDRs=10.0.0.0/8,${app_np}"
landing_route="landing.networkPolicy.ingressController.from[0].podSelector.matchLabels.app\.kubernetes\.io/name=ingress-nginx"
mcp_route="mcp.config.trustedProxyCIDRs=10.0.0.0/8,${mcp_np}"

names=(
  "default values"
  "ingress enabled"
  "httproute enabled"
  "startup probe enabled"
  "service account disabled"
  "landing ingress enabled"
  "landing httproute enabled"
  "landing startup probe enabled"
  "landing service account disabled"
  "application ingress and landing httproute together"
  "registration closed"
  "reconcile interval set"
  "two sign-in providers with a label"
  "sign-in provider with its own redirect URL and secret key"
  "google calendar connection"
  "google push webhook configured"
  "microsoft calendar connection"
  "microsoft push webhook configured"
  "mcp server enabled"
  "mcp ingress enabled"
  "mcp httproute enabled"
  "mcp startup probe enabled"
  "mcp service account disabled"
  "mcp failed attempt limit changed"
  "mcp public url configured"
  "trusted proxy with a single address and an IPv6 range"
  "network policies disabled"
  "network policy with a named database, no internet egress and extra rules"
  "service monitors enabled with an interval and extra labels"
)

# Each entry is one combination's --set arguments, matching the corresponding
# charts/calbridge/tests/*_test.yaml suite's "set:" block, always layered on
# top of baseline above.
sets=(
  "${baseline}"
  "${baseline},${app_route},ingress.enabled=true,ingress.className=nginx,ingress.hosts[0].host=calbridge.example.org,ingress.hosts[0].paths[0].path=/,ingress.hosts[0].paths[0].pathType=Prefix"
  "${baseline},${app_route},httproute.enabled=true,httproute.parentRefs[0].name=eg,httproute.parentRefs[0].namespace=gateway-system,httproute.parentRefs[0].sectionName=https,httproute.hostnames[0]=calbridge.example.org"
  "${baseline},startupProbe.enabled=true"
  "${baseline},serviceAccount.create=false"
  "${baseline},${landing_route},landing.ingress.enabled=true,landing.ingress.className=nginx,landing.ingress.hosts[0].host=calbridge.example.org,landing.ingress.hosts[0].paths[0].path=/,landing.ingress.hosts[0].paths[0].pathType=Prefix"
  "${baseline},${landing_route},landing.httproute.enabled=true,landing.httproute.parentRefs[0].name=eg,landing.httproute.parentRefs[0].namespace=gateway-system,landing.httproute.parentRefs[0].sectionName=https,landing.httproute.hostnames[0]=calbridge.example.org"
  "${baseline},landing.startupProbe.enabled=true"
  "${baseline},landing.serviceAccount.create=false"
  "${baseline},${app_route},${landing_route},ingress.enabled=true,ingress.className=nginx,ingress.hosts[0].host=app.calbridge.example.org,ingress.hosts[0].paths[0].path=/,ingress.hosts[0].paths[0].pathType=Prefix,landing.httproute.enabled=true,landing.httproute.parentRefs[0].name=eg"
  "${baseline},config.registrationClosed=true"
  "${baseline},config.reconcileInterval=30m"
  "${baseline},config.appUrl=https://calbridge.example.com,config.auth.providers[0].name=google,config.auth.providers[0].issuer=https://accounts.google.com,config.auth.providers[0].clientId=google-client-id,config.auth.providers[1].name=example-cloud,config.auth.providers[1].issuer=https://idp.example.com,config.auth.providers[1].clientId=cloud-client-id,config.auth.providers[1].label=Example Cloud"
  "${baseline},config.auth.redirectBaseUrl=https://login.calbridge.example.com,config.auth.providers[0].name=apple,config.auth.providers[0].issuer=https://appleid.apple.com,config.auth.providers[0].clientId=apple-client-id,config.auth.providers[0].redirectUrl=https://login.calbridge.example.com/login/apple/callback,config.auth.providers[0].clientSecretKey=APPLE_SECRET"
  "${baseline},config.appUrl=https://calbridge.example.com,config.googleCalendar.clientId=calendar-client-id"
  "${baseline},config.webhook.baseUrl=https://calbridge.example.org,config.webhook.google.rateLimitBurst=5,config.webhook.google.rateLimitPer=30s,config.webhook.google.globalRateLimitBurst=50,config.webhook.google.globalRateLimitPer=10m"
  "${baseline},config.appUrl=https://calbridge.example.com,config.microsoftCalendar.clientId=ms-calendar-client-id,config.microsoftCalendar.tenant=organizations"
  "${baseline},config.webhook.baseUrl=https://calbridge.example.org,config.webhook.microsoft.rateLimitBurst=5,config.webhook.microsoft.rateLimitPer=30s,config.webhook.microsoft.globalRateLimitBurst=50,config.webhook.microsoft.globalRateLimitPer=10m"
  "${baseline},mcp.enabled=true"
  "${baseline},${mcp_route},mcp.enabled=true,mcp.ingress.enabled=true,mcp.ingress.className=nginx,mcp.ingress.hosts[0].host=mcp.calbridge.example.org,mcp.ingress.hosts[0].paths[0].path=/,mcp.ingress.hosts[0].paths[0].pathType=Prefix"
  "${baseline},${mcp_route},mcp.enabled=true,mcp.httproute.enabled=true,mcp.httproute.parentRefs[0].name=eg,mcp.httproute.parentRefs[0].namespace=gateway-system,mcp.httproute.parentRefs[0].sectionName=https,mcp.httproute.hostnames[0]=mcp.calbridge.example.org"
  "${baseline},mcp.enabled=true,mcp.startupProbe.enabled=true"
  "${baseline},mcp.enabled=true,mcp.serviceAccount.create=false"
  "${baseline},mcp.enabled=true,mcp.config.trustedProxyCIDRs=10.0.0.0/8,mcp.config.authFailRateLimitBurst=3,mcp.config.authFailRateLimitPer=30s,mcp.config.grantRateLimitBurst=4,mcp.config.grantRateLimitPer=5m,mcp.config.allowedOrigins=https://claude.ai"
  "${baseline},config.mcpPublicUrl=https://mcp.calbridge.example.org/mcp"
  "${baseline},${app_route},ingress.enabled=true,config.trustedProxyCIDRs=10.1.2.3/32\,fd00::/8"
  "${baseline},networkPolicy.enabled=false,landing.networkPolicy.enabled=false,mcp.enabled=true,mcp.networkPolicy.enabled=false"
  "${baseline},mcp.enabled=true,networkPolicy.internet.enabled=false,networkPolicy.database.to[0].podSelector.matchLabels.cnpg\.io/cluster=calbridge,mcp.networkPolicy.database.to[0].podSelector.matchLabels.cnpg\.io/cluster=calbridge,networkPolicy.extraEgress[0].ports[0].port=9443,landing.networkPolicy.extraEgress[0].ports[0].port=9443,networkPolicy.extraIngress[0].ports[0].port=8081"
  "${baseline},mcp.enabled=true,metrics.serviceMonitor.enabled=true,metrics.serviceMonitor.interval=30s,metrics.serviceMonitor.labels.release=prometheus"
)

for i in "${!names[@]}"; do
  name="${names[$i]}"
  set_args="${sets[$i]}"

  echo "==> validating combination (${mode}): ${name}"

  case "$mode" in
    lint)
      if ! helm lint "${chart}" --set "${set_args}"; then
        echo "validate-chart: helm lint failed for combination: ${name}" >&2
        exit 1
      fi
      ;;
    kubeconform)
      if ! helm template "${chart}" --set "${set_args}" \
        | kubeconform -strict -summary \
          -schema-location default \
          -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/89c736bdde38b5fecd0f8436ec5f3aa3679a3b86/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'; then
        echo "validate-chart: kubeconform failed for combination: ${name}" >&2
        exit 1
      fi
      ;;
  esac
done

if [ "$mode" = "lint" ]; then
  # Each entry names the guard it exercises in templates/validations.yaml or
  # templates/httproute.yaml, its --set arguments on top of baseline above, and the
  # exact message the guard's fail call names. Asserting the exact message, not merely
  # a non-zero exit, also catches a guard that starts failing for a different reason.
  fail_names=(
    "both ingress.enabled and httproute.enabled true"
    "httproute.enabled true with parentRefs naming no Gateway"
    "config.listenAddr disagreeing with service.port"
    "config.metricsListenAddr disagreeing with service.metricsPort"
    "migrationJob.databaseUser equal to config.databaseUser"
    "podLabels setting the reserved app.kubernetes.io/name selector key"
    "podLabels setting the reserved app.kubernetes.io/instance selector key"
    "both landing.ingress.enabled and landing.httproute.enabled true"
    "landing.httproute.enabled true with parentRefs naming no Gateway"
    "landing.config.listenAddr disagreeing with landing.service.port"
    "landing.config.metricsListenAddr disagreeing with landing.service.metricsPort"
    "landing.podLabels setting the reserved app.kubernetes.io/name selector key"
    "landing.podLabels setting the reserved app.kubernetes.io/instance selector key"
    "landing.config.operator.email empty"
    "landing.config.operator.name empty"
    "landing.config.operator.name whitespace only"
    "landing.config.operator.street whitespace only"
    "landing.config.operator.postalCode whitespace only"
    "landing.config.operator.city whitespace only"
    "landing.config.operator.email whitespace only"
    "config.reconcileInterval below the service minimum of one minute"
    "config.reconcileInterval above the service maximum of 24 hours"
    "both mcp.ingress.enabled and mcp.httproute.enabled true"
    "mcp.httproute.enabled true with parentRefs naming no Gateway"
    "mcp.config.listenAddr disagreeing with mcp.service.port"
    "mcp.config.metricsListenAddr disagreeing with mcp.service.metricsPort"
    "mcp.podLabels setting the reserved app.kubernetes.io/name selector key"
    "mcp.podLabels setting the reserved app.kubernetes.io/instance selector key"
    "mcp.config.authFailRateLimitBurst below one"
    "mcp.config.grantRateLimitBurst below zero"
    "ingress.enabled true with config.trustedProxyCIDRs empty"
    "httproute.enabled true with config.trustedProxyCIDRs empty"
    "ingress.enabled true with config.trustedProxyCIDRs whitespace only"
    "mcp.ingress.enabled true with mcp.config.trustedProxyCIDRs empty"
    "mcp.httproute.enabled true with mcp.config.trustedProxyCIDRs empty"
    "config.trustedProxyCIDRs IPv4 range with prefix length 0"
    "config.trustedProxyCIDRs IPv6 range with prefix length 0"
    "config.trustedProxyCIDRs list holding a range with prefix length 0"
    "mcp.config.trustedProxyCIDRs range with prefix length 0"
    "ingress.enabled true with networkPolicy.ingressController.from empty"
    "httproute.enabled true with networkPolicy.ingressController.from empty"
    "landing.ingress.enabled true with landing.networkPolicy.ingressController.from empty"
    "landing.httproute.enabled true with landing.networkPolicy.ingressController.from empty"
    "mcp.ingress.enabled true with mcp.networkPolicy.ingressController.from empty"
    "mcp.httproute.enabled true with mcp.networkPolicy.ingressController.from empty"
    "networkPolicy.dns.to empty"
    "networkPolicy.ingressController.from holding a peer with an unknown key"
    "networkPolicy with a key no template reads"
    "metrics.serviceMonitor.enabled true with networkPolicy.scraper.from empty"
    "metrics.serviceMonitor.enabled true with landing.networkPolicy.scraper.from empty"
    "metrics.serviceMonitor.enabled true with mcp.networkPolicy.scraper.from empty"
    "config.mcpPublicUrl with a path other than /mcp"
    "config.mcpPublicUrl with a wildcard host"
    "a sign-in provider with no redirect base and no redirect URL"
    "a sign-in provider name that is not a valid name"
    "a sign-in provider name that starts with a digit"
    "the reserved sign-in provider name callback"
  )

  fail_sets=(
    "${baseline},ingress.enabled=true,ingress.className=nginx,ingress.hosts[0].host=calbridge.example.org,ingress.hosts[0].paths[0].path=/,ingress.hosts[0].paths[0].pathType=Prefix,httproute.enabled=true,httproute.parentRefs[0].name=eg"
    "${baseline},${app_route},httproute.enabled=true"
    "${baseline},config.listenAddr=:9000"
    "${baseline},config.metricsListenAddr=:9001"
    "${baseline},migrationJob.databaseUser=calbridge_app"
    "${baseline},podLabels.app\.kubernetes\.io/name=evil"
    "${baseline},podLabels.app\.kubernetes\.io/instance=evil"
    "${baseline},landing.ingress.enabled=true,landing.ingress.className=nginx,landing.ingress.hosts[0].host=calbridge.example.org,landing.ingress.hosts[0].paths[0].path=/,landing.ingress.hosts[0].paths[0].pathType=Prefix,landing.httproute.enabled=true,landing.httproute.parentRefs[0].name=eg"
    "${baseline},${landing_route},landing.httproute.enabled=true"
    "${baseline},landing.config.listenAddr=:9000"
    "${baseline},landing.config.metricsListenAddr=:9001"
    "${baseline},landing.podLabels.app\.kubernetes\.io/name=evil"
    "${baseline},landing.podLabels.app\.kubernetes\.io/instance=evil"
    "${baseline},landing.config.operator.email="
    "${baseline},landing.config.operator.name="
    "${baseline},landing.config.operator.name=   "
    "${baseline},landing.config.operator.street=   "
    "${baseline},landing.config.operator.postalCode=   "
    "${baseline},landing.config.operator.city=   "
    "${baseline},landing.config.operator.email=   "
    "${baseline},config.reconcileInterval=30s"
    "${baseline},config.reconcileInterval=25h"
    "${baseline},mcp.enabled=true,mcp.ingress.enabled=true,mcp.ingress.className=nginx,mcp.ingress.hosts[0].host=mcp.calbridge.example.org,mcp.ingress.hosts[0].paths[0].path=/,mcp.ingress.hosts[0].paths[0].pathType=Prefix,mcp.httproute.enabled=true,mcp.httproute.parentRefs[0].name=eg"
    "${baseline},${mcp_route},mcp.enabled=true,mcp.httproute.enabled=true"
    "${baseline},mcp.config.listenAddr=:9000"
    "${baseline},mcp.config.metricsListenAddr=:9001"
    "${baseline},mcp.podLabels.app\.kubernetes\.io/name=evil"
    "${baseline},mcp.podLabels.app\.kubernetes\.io/instance=evil"
    "${baseline},mcp.config.authFailRateLimitBurst=0"
    "${baseline},mcp.config.grantRateLimitBurst=-1"
    "${baseline},${app_np},ingress.enabled=true"
    "${baseline},${app_np},httproute.enabled=true,httproute.parentRefs[0].name=eg"
    "${baseline},${app_np},ingress.enabled=true,config.trustedProxyCIDRs=   "
    "${baseline},${mcp_np},mcp.enabled=true,mcp.ingress.enabled=true"
    "${baseline},${mcp_np},mcp.enabled=true,mcp.httproute.enabled=true,mcp.httproute.parentRefs[0].name=eg"
    "${baseline},config.trustedProxyCIDRs=0.0.0.0/0"
    "${baseline},config.trustedProxyCIDRs=::/0"
    "${baseline},config.trustedProxyCIDRs=10.0.0.0/8\,0.0.0.0/0"
    "${baseline},mcp.config.trustedProxyCIDRs=0.0.0.0/0"
    "${baseline},config.trustedProxyCIDRs=10.0.0.0/8,ingress.enabled=true"
    "${baseline},config.trustedProxyCIDRs=10.0.0.0/8,httproute.enabled=true,httproute.parentRefs[0].name=eg"
    "${baseline},landing.ingress.enabled=true"
    "${baseline},landing.httproute.enabled=true,landing.httproute.parentRefs[0].name=eg"
    "${baseline},mcp.config.trustedProxyCIDRs=10.0.0.0/8,mcp.enabled=true,mcp.ingress.enabled=true"
    "${baseline},mcp.config.trustedProxyCIDRs=10.0.0.0/8,mcp.enabled=true,mcp.httproute.enabled=true,mcp.httproute.parentRefs[0].name=eg"
    "${baseline},networkPolicy.dns.to=null"
    "${baseline},networkPolicy.ingressController.from[0].foo=bar"
    "${baseline},networkPolicy.unknown=true"
    "${baseline},metrics.serviceMonitor.enabled=true,networkPolicy.scraper.from=null"
    "${baseline},metrics.serviceMonitor.enabled=true,landing.networkPolicy.scraper.from=null"
    "${baseline},mcp.enabled=true,metrics.serviceMonitor.enabled=true,mcp.networkPolicy.scraper.from=null"
    "${baseline},config.mcpPublicUrl=https://mcp.calbridge.example.org/api"
    "${baseline},config.mcpPublicUrl=https://*.calbridge.example.org/mcp"
    "${baseline},config.auth.providers[0].name=google,config.auth.providers[0].issuer=https://accounts.google.com,config.auth.providers[0].clientId=google-client-id"
    "${baseline},config.appUrl=https://calbridge.example.com,config.auth.providers[0].name=Bad_Name,config.auth.providers[0].issuer=https://accounts.google.com,config.auth.providers[0].clientId=google-client-id"
    "${baseline},config.appUrl=https://calbridge.example.com,config.auth.providers[0].name=1password,config.auth.providers[0].issuer=https://idp.example.com,config.auth.providers[0].clientId=client-id"
    "${baseline},config.appUrl=https://calbridge.example.com,config.auth.providers[0].name=callback,config.auth.providers[0].issuer=https://idp.example.com,config.auth.providers[0].clientId=client-id"
  )

  fail_messages=(
    "ingress.enabled and httproute.enabled cannot both be true: enable at most one route to the Service."
    "httproute.enabled is true but httproute.parentRefs names no Gateway: set at least one parentRefs entry's name."
    "config.listenAddr (:9000) and service.port (8080) disagree on the port: both must name the same container port."
    "config.metricsListenAddr (:9001) and service.metricsPort (8081) disagree on the port: both must name the same container port."
    "migrationJob.databaseUser (calbridge_app) must not equal config.databaseUser: the application's own role must never own the tables row level security protects it from. See README.md."
    "podLabels must not set app.kubernetes.io/name: it collides with calbridge's own immutable selector label."
    "podLabels must not set app.kubernetes.io/instance: it collides with calbridge's own immutable selector label."
    "landing.ingress.enabled and landing.httproute.enabled cannot both be true: enable at most one route to the landing Service."
    "landing.httproute.enabled is true but landing.httproute.parentRefs names no Gateway: set at least one parentRefs entry's name."
    "landing.config.listenAddr (:9000) and landing.service.port (8080) disagree on the port: both must name the same container port."
    "landing.config.metricsListenAddr (:9001) and landing.service.metricsPort (8081) disagree on the port: both must name the same container port."
    "landing.podLabels must not set app.kubernetes.io/name: it collides with the landing server's own immutable selector label."
    "landing.podLabels must not set app.kubernetes.io/instance: it collides with the landing server's own immutable selector label."
    "at '/landing/config/operator/email': minLength: got 0, want 1"
    "at '/landing/config/operator/name': minLength: got 0, want 1"
    "at '/landing/config/operator/name': '   ' does not match pattern"
    "at '/landing/config/operator/street': '   ' does not match pattern"
    "at '/landing/config/operator/postalCode': '   ' does not match pattern"
    "at '/landing/config/operator/city': '   ' does not match pattern"
    "at '/landing/config/operator/email': '   ' does not match pattern"
    "at '/config/reconcileInterval': '30s' does not match pattern"
    "at '/config/reconcileInterval': '25h' does not match pattern"
    "mcp.ingress.enabled and mcp.httproute.enabled cannot both be true: enable at most one route to the MCP Service."
    "mcp.httproute.enabled is true but mcp.httproute.parentRefs names no Gateway: set at least one parentRefs entry's name."
    "mcp.config.listenAddr (:9000) and mcp.service.port (8080) disagree on the port: both must name the same container port."
    "mcp.config.metricsListenAddr (:9001) and mcp.service.metricsPort (8081) disagree on the port: both must name the same container port."
    "mcp.podLabels must not set app.kubernetes.io/name: it collides with the MCP server's own immutable selector label."
    "mcp.podLabels must not set app.kubernetes.io/instance: it collides with the MCP server's own immutable selector label."
    "at '/mcp/config/authFailRateLimitBurst': minimum: got 0, want 1"
    "at '/mcp/config/grantRateLimitBurst': minimum: got -1, want 0"
    "config.trustedProxyCIDRs must be set when ingress.enabled or httproute.enabled is true:"
    "config.trustedProxyCIDRs must be set when ingress.enabled or httproute.enabled is true:"
    "config.trustedProxyCIDRs must be set when ingress.enabled or httproute.enabled is true:"
    "mcp.config.trustedProxyCIDRs must be set when mcp.ingress.enabled or mcp.httproute.enabled is true:"
    "mcp.config.trustedProxyCIDRs must be set when mcp.ingress.enabled or mcp.httproute.enabled is true:"
    "at '/config/trustedProxyCIDRs': 'not' failed"
    "at '/config/trustedProxyCIDRs': 'not' failed"
    "at '/config/trustedProxyCIDRs': 'not' failed"
    "at '/mcp/config/trustedProxyCIDRs': 'not' failed"
    "networkPolicy.ingressController.from needs at least one peer when networkPolicy.enabled and ingress.enabled or httproute.enabled are set:"
    "networkPolicy.ingressController.from needs at least one peer when networkPolicy.enabled and ingress.enabled or httproute.enabled are set:"
    "landing.networkPolicy.ingressController.from needs at least one peer when landing.networkPolicy.enabled and landing.ingress.enabled or landing.httproute.enabled are set:"
    "landing.networkPolicy.ingressController.from needs at least one peer when landing.networkPolicy.enabled and landing.ingress.enabled or landing.httproute.enabled are set:"
    "mcp.networkPolicy.ingressController.from needs at least one peer when mcp.networkPolicy.enabled and mcp.ingress.enabled or mcp.httproute.enabled are set:"
    "mcp.networkPolicy.ingressController.from needs at least one peer when mcp.networkPolicy.enabled and mcp.ingress.enabled or mcp.httproute.enabled are set:"
    "networkPolicy.dns.to must name where DNS runs: an egress policy with no DNS rule stops every lookup."
    "at '/networkPolicy/ingressController/from/0': additional properties 'foo' not allowed"
    "at '/networkPolicy': additional properties 'unknown' not allowed"
    "networkPolicy.scraper.from must name the scraper"
    "networkPolicy.scraper.from must name the scraper"
    "networkPolicy.scraper.from must name the scraper"
    "at '/config/mcpPublicUrl': 'https://mcp.calbridge.example.org/api' does not match pattern"
    "at '/config/mcpPublicUrl': 'https://*.calbridge.example.org/mcp' does not match pattern"
    "config.auth.providers: \"google\" has no redirectUrl, and neither config.auth.redirectBaseUrl nor config.appUrl is set"
    "at '/config/auth/providers/0/name': 'Bad_Name' does not match pattern"
    "at '/config/auth/providers/0/name': '1password' does not match pattern"
    "config.auth.providers: the name \"callback\" is reserved"
  )

  for i in "${!fail_names[@]}"; do
    name="${fail_names[$i]}"
    set_args="${fail_sets[$i]}"
    expected="${fail_messages[$i]}"

    echo "==> validating must-fail combination (template): ${name}"

    render_output=""
    render_status=0
    render_output="$(helm template "${chart}" --set "${set_args}" 2>&1)" || render_status=$?

    if [ "${render_status}" -eq 0 ]; then
      echo "validate-chart: combination '${name}' was expected to fail its guard but rendered successfully" >&2
      exit 1
    fi

    if [[ "${render_output}" != *"${expected}"* ]]; then
      echo "validate-chart: combination '${name}' failed, but not with its guard's own message" >&2
      echo "validate-chart: expected the output to contain: ${expected}" >&2
      echo "validate-chart: actual output:" >&2
      echo "${render_output}" >&2
      exit 1
    fi
  done
fi

echo "all combinations valid (${mode})"
