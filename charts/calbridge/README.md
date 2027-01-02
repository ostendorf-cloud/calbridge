# calbridge

Calbridge copies events from one calendar into another across Microsoft 365, Google and iCloud, with its API server, web app, landing page and documentation site.

**Homepage:** <https://github.com/ostendorf-cloud/calbridge>

The chart installs the API and the web app, on request also the landing page and the documentation site, each as a Deployment with a Service. It runs the database migration as a Job before an install and before an upgrade. The containers are hardened by default. The chart can create Ingresses or Gateway API HTTPRoutes, ServiceAccounts and NetworkPolicies. It installs no database and no mail server: you need a PostgreSQL 18 database with its [two roles](https://docs.calbridge.de/operations/database-and-migrations), a mail server with STARTTLS and two hosts, one for the web app and one for the API. A sign-in provider is optional.

The page [Install Calbridge with Helm](https://docs.calbridge.de/getting-started/install-with-helm) goes through an install step by step.

`my-values.yaml` names at least the two addresses, the legal pages, the two Secrets of the database and the mail server. This one adds the sign-in with Google:

```yaml
apiUrl: "https://api.example.com"
appUrl: "https://app.example.com"
imprintUrl: "https://example.com/imprint"
privacyUrl: "https://example.com/privacy"
api:
  databaseUrlSecretName: "calbridge-database"
  smtpHost: "smtp.example.com"
  smtpFrom: "calbridge@example.com"
  googleClientId: "CLIENT_ID"
  googleClientSecretName: "calbridge-google"
migrate:
  databaseUrlSecretName: "calbridge-database-owner"
```

Install it from the OCI registry. `<version>` is the number of a [release](https://github.com/ostendorf-cloud/calbridge/releases) without the `v`:

```sh
helm install calbridge oci://ghcr.io/ostendorf-cloud/charts/calbridge --version <version> \
  --namespace calbridge --values my-values.yaml
helm test calbridge --namespace calbridge
```

Set `landing.enabled` and `docs.enabled` to install the landing page and the documentation site. Each needs `publicUrl` or `ingressHost`. The landing page has an imprint and a privacy page, filled by `operator` and the `privacy…` switches. Their legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty.

An HTTPRoute needs `httpRouteParentRefs` of its component, so each component can sit on another Gateway.

The API answers on port 8080 and serves its metrics on port 9090, which the Service does not expose. Set `networkPolicyMetricsFrom` to let a scraper reach them through the NetworkPolicy. The web app, the landing page and the documentation site answer on port 3000.

## Source Code

* <https://github.com/ostendorf-cloud/calbridge>

## Requirements

Kubernetes: `>=1.30.0-0`

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| additionalAnnotations | object | `{}` | Annotations added to the metadata of every resource and of the pods. An annotation of the pod or resource wins on the same key. |
| additionalLabels | object | `{}` | Labels added to the metadata of every resource and of the pods. A label of the pod or of the chart wins on the same key. |
| api.affinity | object | `{}` | Affinity of the pod. |
| api.allowedHosts | list | `[]` | Host names the API answers to besides those of `apiUrl` and `appUrl` (`CALBRIDGE_ALLOWED_HOSTS`), for example `[api.internal.example.com]`. |
| api.allowedOrigins | list | `[]` | Origins the API answers browsers from besides `appUrl` (`CALBRIDGE_ALLOWED_ORIGINS`), for example `[https://beta.app.example.com]`. With an `https` `appUrl` each has to start with `https` and have the host of `appUrl` or a subdomain of it, or the server does not start. |
| api.appleKeyId | string | `""` | ID of the key for Sign in with Apple (`CALBRIDGE_APPLE_KEY_ID`). |
| api.applePrivateKeySecretKey | string | `"privateKey"` | Key in that Secret. |
| api.applePrivateKeySecretName | string | `""` | Name of the existing Secret with that key, the `.p8` file of Apple (`CALBRIDGE_APPLE_PRIVATE_KEY`). |
| api.appleServiceId | string | `""` | Services ID of the sign-in with Apple (`CALBRIDGE_APPLE_SERVICE_ID`). Set the four Apple values together. The redirect address is `appUrl` plus `/auth/v1/oidc/apple/callback`. |
| api.appleTeamId | string | `""` | Team ID of the Apple Developer account (`CALBRIDGE_APPLE_TEAM_ID`). |
| api.authRateLimit | string | `""` | Requests one client address may make in a minute to the sign-in and to the accept of a share (`CALBRIDGE_AUTH_RATE_LIMIT`), for example `100`. Empty uses the default of the server, 20. The server ignores forwarded headers, so behind a proxy all clients share one address, and each replica counts on its own. |
| api.connectionMaxPerOrganization | string | `""` | Connections of one organization (`CALBRIDGE_CONNECTION_MAX_PER_ORGANIZATION`), for example `40`. Empty uses the default of the server, 20. |
| api.databaseUrlSecretKey | string | `"url"` | Key in that Secret. |
| api.databaseUrlSecretName | string | `""` | Name of the existing Secret with the PostgreSQL connection string of the role `calbridge_api` (`CALBRIDGE_DATABASE_URL`). Required. |
| api.databaseWait | string | `""` | How long the start waits for the database (`CALBRIDGE_DATABASE_WAIT`), for example `30s`. Empty uses the default of the server, 60 seconds. |
| api.encryptionKeyId | string | `""` | ID of the key that encrypts new data (`CALBRIDGE_ENCRYPTION_KEY_ID`). Set it together with `api.encryptionKeysSecretName`. |
| api.encryptionKeysSecretKey | string | `"keys"` | Key in that Secret. |
| api.encryptionKeysSecretName | string | `""` | Name of the existing Secret with the keys that encrypt credentials and sync tokens (`CALBRIDGE_ENCRYPTION_KEYS`), entries `id:base64` of 32 bytes, separated by commas. Required with a calendar connector. With the keys, the iCloud connector is on. Keep the keys: a restore needs them. |
| api.extraEnv | list | `[]` | More environment variables of the container, in the form of a container `env` list. An entry may use `valueFrom`. |
| api.extraVolumeMounts | list | `[]` | More volume mounts of the container, in the form of a container `volumeMounts` list. |
| api.extraVolumes | list | `[]` | More volumes of the pod, in the form of a pod `volumes` list. |
| api.googleCalendarClientId | string | `""` | Client ID of the Google calendar connector (`CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID`). Needs the encryption keys. Its redirect address is `apiUrl` plus `/v1/connect/google/callback`. |
| api.googleCalendarClientSecretKey | string | `"clientSecret"` | Key in that Secret. |
| api.googleCalendarClientSecretName | string | `""` | Name of the existing Secret with its client secret (`CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET`). |
| api.googleClientId | string | `""` | Client ID of the sign-in with Google (`CALBRIDGE_GOOGLE_CLIENT_ID`). Its redirect address is `appUrl` plus `/auth/v1/oidc/google/callback`. |
| api.googleClientSecretKey | string | `"clientSecret"` | Key in that Secret. |
| api.googleClientSecretName | string | `""` | Name of the existing Secret with its client secret (`CALBRIDGE_GOOGLE_CLIENT_SECRET`). |
| api.googlePush | bool | `false` | Push notifications of Google Calendar on top of polling (`CALBRIDGE_GOOGLE_PUSH`). Needs the Google calendar connector and an `https` `apiUrl` that Google reaches from the internet. |
| api.hardeningEnabled | bool | `true` | Hardening of the pod and the container: non-root user 65532, read-only root file system, no capabilities, no privilege escalation and the seccomp profile `RuntimeDefault`. With `false` the chart uses `podSecurityContext` and `securityContext` as they are. |
| api.httpRouteAnnotations | object | `{}` | Annotations of the HTTPRoute. |
| api.httpRouteEnabled | bool | `false` | Create a Gateway API HTTPRoute. The chart does not create the Gateway. It needs `api.ingressHost`. |
| api.httpRouteParentRefs | list | `[]` | Parent references of the HTTPRoute, for example `[{name: gateway, namespace: infra}]`. |
| api.imageDigest | string | `""` | Digest of the API image, for example `sha256:...`. It replaces the tag. |
| api.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the API image. |
| api.imageRepository | string | `"ghcr.io/ostendorf-cloud/calbridge-api"` | Repository of the API image. |
| api.imageTag | string | `""` | Tag of the API image. Empty means the `appVersion` of the chart. |
| api.ingressAnnotations | object | `{}` | Annotations of the Ingress, for example the ones of the certificate issuer. |
| api.ingressClassName | string | `""` | Class of the Ingress. Empty uses the default class of the cluster. |
| api.ingressEnabled | bool | `false` | Create an Ingress. It needs `api.ingressHost`. |
| api.ingressHost | string | `""` | Host name of the Ingress and the HTTPRoute. |
| api.ingressPath | string | `"/"` | Path of the Ingress and the HTTPRoute. Keep `/`: the API and the web app sit at the root of their host. |
| api.ingressTlsSecret | string | `""` | Name of the Secret with the TLS certificate. Empty creates no TLS section. |
| api.logLevel | string | `"info"` | Log level of the server and the migration: `debug`, `info`, `warn` or `error` (`CALBRIDGE_LOG_LEVEL`). |
| api.microsoftClientId | string | `""` | Client ID of the Microsoft 365 connector (`CALBRIDGE_MICROSOFT_CLIENT_ID`). Needs the encryption keys. Its redirect address is `apiUrl` plus `/v1/connect/microsoft/callback`. |
| api.microsoftClientSecretKey | string | `"clientSecret"` | Key in that Secret. |
| api.microsoftClientSecretName | string | `""` | Name of the existing Secret with its client secret (`CALBRIDGE_MICROSOFT_CLIENT_SECRET`). |
| api.microsoftPush | bool | `false` | Change notifications of Microsoft Graph on top of polling (`CALBRIDGE_MICROSOFT_PUSH`). Needs the Microsoft 365 connector and an `https` `apiUrl` that Microsoft reaches from the internet. |
| api.microsoftTenant | string | `""` | Tenant of the Microsoft 365 connector: `common`, `organizations`, `consumers`, a tenant ID or a domain such as `example.com` (`CALBRIDGE_MICROSOFT_TENANT`). Empty uses the default of the server, `common`. |
| api.nodeSelector | object | `{}` | Node selector of the pod. |
| api.oidcClientId | string | `""` | ID of the confidential OpenID Connect client. |
| api.oidcClientSecretKey | string | `"clientSecret"` | Key in the OpenID Connect Secret. |
| api.oidcClientSecretName | string | `""` | Existing Secret holding the OpenID Connect client secret. |
| api.oidcIcon | string | `""` | Set to keycloak for the Keycloak logo. |
| api.oidcIssuer | string | `""` | Exact HTTPS issuer for OpenID Connect. Register `appUrl` plus `/auth/v1/oidc/oidc/callback`. |
| api.oidcName | string | `""` | Optional provider name on the sign-in and link buttons. Defaults to the issuer host. |
| api.podAnnotations | object | `{}` | Annotations of the pod. |
| api.podLabels | object | `{}` | Labels of the pod, added to the labels of the chart. |
| api.podSecurityContext | object | `{}` | Pod security context. Used only with `hardeningEnabled: false`. |
| api.priorityClassName | string | `""` | Name of the PriorityClass of the pod. Empty sets none. |
| api.replicaCount | int | `1` | Number of API pods. Each pod counts the limit of `api.authRateLimit` on its own. |
| api.resources | object | `{}` | Resource requests and limits of the container. Empty by default, for example `{requests: {cpu: 50m, memory: 32Mi}, limits: {memory: 128Mi}}`. |
| api.securityContext | object | `{}` | Container security context. Used only with `hardeningEnabled: false`. |
| api.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| api.serviceAccountCreate | bool | `true` | Create a ServiceAccount. The pod mounts no token. |
| api.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| api.serviceAnnotations | object | `{}` | Annotations of the Service. |
| api.servicePort | int | `8080` | Port of the Service. |
| api.serviceType | string | `"ClusterIP"` | Type of the Service. |
| api.shareMaxAccepted | string | `""` | Accepted shares of one organization (`CALBRIDGE_SHARE_MAX_ACCEPTED`), for example `40`. Empty uses the default of the server, 20. |
| api.shareMaxOffersPerDay | string | `""` | Share offers one organization sends in 24 hours (`CALBRIDGE_SHARE_MAX_OFFERS_PER_DAY`), for example `10`. Empty uses the default of the server, 5. |
| api.shareMaxOpenOffers | string | `""` | Open share offers of one organization (`CALBRIDGE_SHARE_MAX_OPEN_OFFERS`), for example `20`. Empty uses the default of the server, 10. |
| api.shareOfferTtl | string | `""` | How long a share offer is valid, `1h` to `2160h` (`CALBRIDGE_SHARE_OFFER_TTL`), for example `72h`. Empty uses the default of the server, 336 hours. |
| api.shutdownDrainSeconds | int | `5` | Seconds the server waits between failing `/readyz` and closing the listener (`CALBRIDGE_SHUTDOWN_DRAIN_DELAY`), 0 to 60. The pod gets this plus 30 seconds to stop. |
| api.signinMicrosoftClientId | string | `""` | Client ID of the sign-in with Microsoft (`CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID`). It is an app registration of its own, not the one of `api.microsoftClientId`. Its redirect address is `appUrl` plus `/auth/v1/oidc/microsoft/callback`. |
| api.signinMicrosoftClientSecretKey | string | `"clientSecret"` | Key in that Secret. |
| api.signinMicrosoftClientSecretName | string | `""` | Name of the existing Secret with its client secret (`CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET`). |
| api.signinOidcButtonName | string | `""` | Deprecated. Use api.oidcName instead. Removed in 1.0.0. |
| api.signinOidcClientId | string | `""` | Deprecated. Use api.oidcClientId instead. Removed in 1.0.0. |
| api.signinOidcClientSecretKey | string | `""` | Deprecated. Use api.oidcClientSecretKey instead. Removed in 1.0.0. |
| api.signinOidcClientSecretName | string | `""` | Deprecated. Use api.oidcClientSecretName instead. Removed in 1.0.0. |
| api.signinOidcIssuer | string | `""` | Deprecated. Use api.oidcIssuer instead. Removed in 1.0.0. |
| api.smtpFrom | string | `""` | Sender of the mails (`CALBRIDGE_SMTP_FROM`): one address with or without a name, for example `Calbridge <calbridge@example.com>`. Without a name, mails show `Calbridge`. Required with `api.smtpHost`. |
| api.smtpHost | string | `""` | Host name of the mail server (`CALBRIDGE_SMTP_HOST`), for example `smtp.example.com`. Empty means that no mail goes out, and nobody can accept an invitation, because the confirmation code comes by email. |
| api.smtpPasswordSecretKey | string | `"password"` | Key in that Secret. |
| api.smtpPasswordSecretName | string | `""` | Name of the existing Secret with the password of the mail server (`CALBRIDGE_SMTP_PASSWORD`). |
| api.smtpPort | int | `587` | Port of the mail server (`CALBRIDGE_SMTP_PORT`). The server needs STARTTLS. Used with `api.smtpHost`. |
| api.smtpUsername | string | `""` | User name at the mail server (`CALBRIDGE_SMTP_USERNAME`). Set it together with `api.smtpPasswordSecretName`. |
| api.syncBurstPerGrant | string | `""` | Requests at once to one connected account, 1 to 100 (`CALBRIDGE_SYNC_BURST_PER_GRANT`), for example `5`. Empty uses the default of the server, 10. |
| api.syncInterval | string | `""` | Time between sync passes and checks for calendar accounts due for polling, `1m` to `24h` (`CALBRIDGE_SYNC_INTERVAL`), for example `10m`. Empty uses the default of the server, 5 minutes. |
| api.syncRatePerGrant | string | `""` | Requests per second to one connected account, 0.1 to 50 (`CALBRIDGE_SYNC_RATE_PER_GRANT`), for example `2`. Empty uses the default of the server, 5. |
| api.tolerations | list | `[]` | Tolerations of the pod. |
| api.topologySpreadConstraints | list | `[]` | Topology spread constraints of the pod. |
| apiUrl | string | `""` | Public address of the API (`CALBRIDGE_API_URL`), for example `https://api.example.com`. Google and Microsoft use it for the redirects of the calendar connectors and for push notifications. Empty means `https://` plus `api.ingressHost`. One of both is required, also with `app.enabled: false`. |
| app.affinity | object | `{}` | Affinity of the pod. |
| app.behindTlsProxy | bool | `true` | A proxy in front of the web app ends TLS (`STATIC_SERVER_BEHIND_TLS_PROXY`). |
| app.enabled | bool | `true` | Install the web app. |
| app.extraEnv | list | `[]` | More environment variables of the container, in the form of a container `env` list. An entry may use `valueFrom`. |
| app.extraVolumeMounts | list | `[]` | More volume mounts of the container, in the form of a container `volumeMounts` list. |
| app.extraVolumes | list | `[]` | More volumes of the pod, in the form of a pod `volumes` list. |
| app.hardeningEnabled | bool | `true` | Hardening of the pod and the container: non-root user 65532, read-only root file system, no capabilities, no privilege escalation and the seccomp profile `RuntimeDefault`. With `false` the chart uses `podSecurityContext` and `securityContext` as they are. |
| app.httpRouteAnnotations | object | `{}` | Annotations of the HTTPRoute. |
| app.httpRouteEnabled | bool | `false` | Create a Gateway API HTTPRoute. The chart does not create the Gateway. It needs `app.ingressHost`. |
| app.httpRouteParentRefs | list | `[]` | Parent references of the HTTPRoute, for example `[{name: gateway, namespace: infra}]`. |
| app.imageDigest | string | `""` | Digest of the web app image, for example `sha256:...`. It replaces the tag. |
| app.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the web app image. |
| app.imageRepository | string | `"ghcr.io/ostendorf-cloud/calbridge-app"` | Repository of the web app image. |
| app.imageTag | string | `""` | Tag of the web app image. Empty means the `appVersion` of the chart. |
| app.ingressAnnotations | object | `{}` | Annotations of the Ingress, for example the ones of the certificate issuer. |
| app.ingressClassName | string | `""` | Class of the Ingress. Empty uses the default class of the cluster. |
| app.ingressEnabled | bool | `false` | Create an Ingress. It needs `app.ingressHost`. |
| app.ingressHost | string | `""` | Host name of the Ingress and the HTTPRoute. |
| app.ingressPath | string | `"/"` | Path of the Ingress and the HTTPRoute. Keep `/`: the API and the web app sit at the root of their host. |
| app.ingressTlsSecret | string | `""` | Name of the Secret with the TLS certificate. Empty creates no TLS section. |
| app.nodeSelector | object | `{}` | Node selector of the pod. |
| app.podAnnotations | object | `{}` | Annotations of the pod. |
| app.podLabels | object | `{}` | Labels of the pod, added to the labels of the chart. |
| app.podSecurityContext | object | `{}` | Pod security context. Used only with `hardeningEnabled: false`. |
| app.priorityClassName | string | `""` | Name of the PriorityClass of the pod. Empty sets none. |
| app.replicaCount | int | `1` | Number of web app pods. |
| app.resources | object | `{}` | Resource requests and limits of the container. Empty by default, for example `{requests: {cpu: 50m, memory: 32Mi}, limits: {memory: 128Mi}}`. |
| app.securityContext | object | `{}` | Container security context. Used only with `hardeningEnabled: false`. |
| app.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| app.serviceAccountCreate | bool | `true` | Create a ServiceAccount. The pod mounts no token. |
| app.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| app.serviceAnnotations | object | `{}` | Annotations of the Service. |
| app.servicePort | int | `3000` | Port of the Service. |
| app.serviceType | string | `"ClusterIP"` | Type of the Service. |
| app.tolerations | list | `[]` | Tolerations of the pod. |
| app.topologySpreadConstraints | list | `[]` | Topology spread constraints of the pod. |
| appUrl | string | `""` | Address of the web app (`CALBRIDGE_APP_URL`), for example `https://app.example.com`. Empty means `https://` plus `app.ingressHost`. One of both is required, also with `app.enabled: false`. Its host has to send `/auth` and `/v1` to the API, which the Ingress and the HTTPRoute of `app` do. The host is also the relying party ID of the passkeys: a change of the host makes every stored passkey unusable. |
| docs.affinity | object | `{}` | Affinity of the pod. |
| docs.behindTlsProxy | bool | `true` | A proxy in front of the documentation site ends TLS (`STATIC_SERVER_BEHIND_TLS_PROXY`). |
| docs.enabled | bool | `false` | Install the documentation site. |
| docs.extraEnv | list | `[]` | More environment variables of the container, in the form of a container `env` list. An entry may use `valueFrom`. |
| docs.extraVolumeMounts | list | `[]` | More volume mounts of the container, in the form of a container `volumeMounts` list. |
| docs.extraVolumes | list | `[]` | More volumes of the pod, in the form of a pod `volumes` list. |
| docs.hardeningEnabled | bool | `true` | Hardening of the pod and the container: non-root user 65532, read-only root file system, no capabilities, no privilege escalation and the seccomp profile `RuntimeDefault`. With `false` the chart uses `podSecurityContext` and `securityContext` as they are. |
| docs.httpRouteAnnotations | object | `{}` | Annotations of the HTTPRoute. |
| docs.httpRouteEnabled | bool | `false` | Create a Gateway API HTTPRoute. The chart does not create the Gateway. It needs `docs.ingressHost`. |
| docs.httpRouteParentRefs | list | `[]` | Parent references of the HTTPRoute, for example `[{name: gateway, namespace: infra}]`. |
| docs.imageDigest | string | `""` | Digest of the documentation site image, for example `sha256:...`. It replaces the tag. |
| docs.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the documentation site image. |
| docs.imageRepository | string | `"ghcr.io/ostendorf-cloud/calbridge-docs"` | Repository of the documentation site image. |
| docs.imageTag | string | `""` | Tag of the documentation site image. Empty means the `appVersion` of the chart. |
| docs.ingressAnnotations | object | `{}` | Annotations of the Ingress, for example the ones of the certificate issuer. |
| docs.ingressClassName | string | `""` | Class of the Ingress. Empty uses the default class of the cluster. |
| docs.ingressEnabled | bool | `false` | Create an Ingress. It needs `docs.ingressHost`. |
| docs.ingressHost | string | `""` | Host name of the Ingress and the HTTPRoute. |
| docs.ingressPath | string | `"/"` | Path of the Ingress and the HTTPRoute. |
| docs.ingressTlsSecret | string | `""` | Name of the Secret with the TLS certificate. Empty creates no TLS section. |
| docs.nodeSelector | object | `{}` | Node selector of the pod. |
| docs.podAnnotations | object | `{}` | Annotations of the pod. |
| docs.podLabels | object | `{}` | Labels of the pod, added to the labels of the chart. |
| docs.podSecurityContext | object | `{}` | Pod security context. Used only with `hardeningEnabled: false`. |
| docs.priorityClassName | string | `""` | Name of the PriorityClass of the pod. Empty sets none. |
| docs.publicUrl | string | `""` | Address of the documentation site as browsers reach it (`STATIC_SERVER_PUBLIC_URL`). Empty means `https://` plus `docs.ingressHost`. One of both is required with `docs.enabled`. |
| docs.replicaCount | int | `1` | Number of documentation site pods. |
| docs.resources | object | `{}` | Resource requests and limits of the container. Empty by default, for example `{requests: {cpu: 50m, memory: 32Mi}, limits: {memory: 128Mi}}`. |
| docs.securityContext | object | `{}` | Container security context. Used only with `hardeningEnabled: false`. |
| docs.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| docs.serviceAccountCreate | bool | `true` | Create a ServiceAccount. The pod mounts no token. |
| docs.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| docs.serviceAnnotations | object | `{}` | Annotations of the Service. |
| docs.servicePort | int | `3000` | Port of the Service. |
| docs.serviceType | string | `"ClusterIP"` | Type of the Service. |
| docs.tolerations | list | `[]` | Tolerations of the pod. |
| docs.topologySpreadConstraints | list | `[]` | Topology spread constraints of the pod. |
| fullnameOverride | string | `""` | Replaces the whole resource name prefix. |
| imagePullSecrets | list | `[]` | Names of existing image pull Secrets, for example `[{name: registry-pull}]`. |
| imprintUrl | string | `""` | Address of the imprint in the sites and calendar share offers. Empty means the page of the landing page, when `landing.enabled` and the five required `operator` values are set, else no link. With `app.enabled` the chart does not render without an address. |
| landing.affinity | object | `{}` | Affinity of the pod. |
| landing.behindTlsProxy | bool | `true` | A proxy in front of the landing page ends TLS (`STATIC_SERVER_BEHIND_TLS_PROXY`). |
| landing.docsUrl | string | `""` | Address of the documentation that the landing page links. Empty means the one of `docs`, when `docs.enabled`, else no link. |
| landing.enabled | bool | `false` | Install the landing page. |
| landing.extraEnv | list | `[]` | More environment variables of the container, in the form of a container `env` list. An entry may use `valueFrom`. |
| landing.extraVolumeMounts | list | `[]` | More volume mounts of the container, in the form of a container `volumeMounts` list. |
| landing.extraVolumes | list | `[]` | More volumes of the pod, in the form of a pod `volumes` list. |
| landing.hardeningEnabled | bool | `true` | Hardening of the pod and the container: non-root user 65532, read-only root file system, no capabilities, no privilege escalation and the seccomp profile `RuntimeDefault`. With `false` the chart uses `podSecurityContext` and `securityContext` as they are. |
| landing.httpRouteAnnotations | object | `{}` | Annotations of the HTTPRoute. |
| landing.httpRouteEnabled | bool | `false` | Create a Gateway API HTTPRoute. The chart does not create the Gateway. It needs `landing.ingressHost`. |
| landing.httpRouteParentRefs | list | `[]` | Parent references of the HTTPRoute, for example `[{name: gateway, namespace: infra}]`. |
| landing.imageDigest | string | `""` | Digest of the landing page image, for example `sha256:...`. It replaces the tag. |
| landing.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the landing page image. |
| landing.imageRepository | string | `"ghcr.io/ostendorf-cloud/calbridge-landing"` | Repository of the landing page image. |
| landing.imageTag | string | `""` | Tag of the landing page image. Empty means the `appVersion` of the chart. |
| landing.ingressAnnotations | object | `{}` | Annotations of the Ingress, for example the ones of the certificate issuer. |
| landing.ingressClassName | string | `""` | Class of the Ingress. Empty uses the default class of the cluster. |
| landing.ingressEnabled | bool | `false` | Create an Ingress. It needs `landing.ingressHost`. |
| landing.ingressHost | string | `""` | Host name of the Ingress and the HTTPRoute. |
| landing.ingressPath | string | `"/"` | Path of the Ingress and the HTTPRoute. |
| landing.ingressTlsSecret | string | `""` | Name of the Secret with the TLS certificate. Empty creates no TLS section. |
| landing.nodeSelector | object | `{}` | Node selector of the pod. |
| landing.podAnnotations | object | `{}` | Annotations of the pod. |
| landing.podLabels | object | `{}` | Labels of the pod, added to the labels of the chart. |
| landing.podSecurityContext | object | `{}` | Pod security context. Used only with `hardeningEnabled: false`. |
| landing.priorityClassName | string | `""` | Name of the PriorityClass of the pod. Empty sets none. |
| landing.publicUrl | string | `""` | Address of the landing page as browsers reach it (`STATIC_SERVER_PUBLIC_URL`). Empty means `https://` plus `landing.ingressHost`. One of both is required with `landing.enabled`. |
| landing.replicaCount | int | `1` | Number of landing page pods. |
| landing.repositoryUrl | string | `""` | Address of the source repository that the landing page links. Empty means no link. |
| landing.resources | object | `{}` | Resource requests and limits of the container. Empty by default, for example `{requests: {cpu: 50m, memory: 32Mi}, limits: {memory: 128Mi}}`. |
| landing.securityContext | object | `{}` | Container security context. Used only with `hardeningEnabled: false`. |
| landing.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| landing.serviceAccountCreate | bool | `true` | Create a ServiceAccount. The pod mounts no token. |
| landing.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| landing.serviceAnnotations | object | `{}` | Annotations of the Service. |
| landing.servicePort | int | `3000` | Port of the Service. |
| landing.serviceType | string | `"ClusterIP"` | Type of the Service. |
| landing.tolerations | list | `[]` | Tolerations of the pod. |
| landing.topologySpreadConstraints | list | `[]` | Topology spread constraints of the pod. |
| migrate.databaseUrlSecretKey | string | `"url"` | Key in that Secret. |
| migrate.databaseUrlSecretName | string | `""` | Name of the existing Secret with the PostgreSQL connection string of the owner of the tables (`CALBRIDGE_MIGRATION_DATABASE_URL`). Required. The Job also reads the Secret of `api.databaseUrlSecretName`. |
| migrate.databaseWait | string | `""` | How long the migration waits for the database (`CALBRIDGE_DATABASE_WAIT`). Empty uses the default of the server. |
| migrate.deadlineSeconds | int | `240` |  |
| migrate.extraEnv | list | `[]` | More environment variables of the migration container, in the form of a container `env` list. |
| migrate.resources | object | `{}` | Resources of the migration container. |
| nameOverride | string | `""` | Replaces the chart name in resource names. |
| networkPolicyDatabasePort | int | `5432` | Port of the PostgreSQL pods. |
| networkPolicyDatabaseTo | list | `[{"namespaceSelector":{}}]` | Peers of PostgreSQL for the API and the migration, in the form of `NetworkPolicy` `to` entries. The default is every pod of the cluster. A database outside the cluster needs an `ipBlock`. Empty allows every destination. |
| networkPolicyEnabled | bool | `false` | Create the NetworkPolicies. They limit what reaches the pods and what the pods reach. A NetworkPolicy knows addresses, not host names, and it sees the port of the pod: a Service whose port differs from its pod port needs `networkPolicyExtraEgress`. |
| networkPolicyExtraEgress | list | `[]` | More egress rules of the API, as complete `NetworkPolicy` `egress` entries. |
| networkPolicyIngressFrom | list | `[]` | Peers that may reach the HTTP ports, in the form of `NetworkPolicy` `from` entries. Empty allows every source. |
| networkPolicyMetricsFrom | list | `[]` | Peers that may reach the metrics port of the API, in the form of `NetworkPolicy` `from` entries. Empty creates no rule for the port, so no source may reach it. |
| networkPolicyProvidersTo | list | `[{"ipBlock":{"cidr":"0.0.0.0/0","except":["10.0.0.0/8","172.16.0.0/12","192.168.0.0/16","100.64.0.0/10","127.0.0.0/8","169.254.0.0/16","224.0.0.0/4"]}},{"ipBlock":{"cidr":"2000::/3"}}]` | Peers of OpenID Connect, Google, Microsoft, Apple and iCloud on port 443, in the form of `NetworkPolicy` `to` entries. The default is every public address. Empty allows every destination. |
| networkPolicySmtpTo | list | `[{"ipBlock":{"cidr":"0.0.0.0/0","except":["10.0.0.0/8","172.16.0.0/12","192.168.0.0/16","100.64.0.0/10","127.0.0.0/8","169.254.0.0/16","224.0.0.0/4"]}},{"ipBlock":{"cidr":"2000::/3"}}]` | Peers of the mail server on the port `api.smtpPort`. The rule exists only with `api.smtpHost`. The default is every public address. A mail server in the cluster or a private network needs its own entry. Empty allows every destination. |
| operator.city | string | `""` | City. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.contentResponsible | string | `""` | Who is responsible for the content. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.country | string | `""` | Country, shown in the English text only. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.dataProtection | string | `""` | Contact for data protection. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.email | string | `""` | Email address. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.name | string | `""` | Name of the operator on the legal pages and in calendar share offers. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.phone | string | `""` | Phone number. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.postalCode | string | `""` | Postal code. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.register | string | `""` | Register entry. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.representative | string | `""` | Who represents the operator. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.street | string | `""` | Street and house number. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| operator.vatId | string | `""` | VAT ID. At most 200 characters of ASCII: write `ae`, `oe`, `ue` and `ss`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| privacyCloudflare | bool | `false` | The privacy page describes that requests pass through the proxy of Cloudflare. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| privacyHetznerDatabaseBackupDays | int | `0` | Longest time in days that deleted data stays in the database backups at Hetzner Online GmbH in Germany. The privacy page then names these copies. `0` means no such text. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| privacyHetznerHosting | bool | `false` | The privacy page says that you host on a rented server in the European Union. It wins over `privacySelfHosting`. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| privacyHetznerMail | bool | `false` | The privacy page says that your mail server runs on a server rented from Hetzner Online GmbH. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| privacySelfHosting | bool | `false` | The privacy page of the landing page says that you host on own hardware in Germany. The legal text describes the installation of the project. Whoever runs their own sets `imprintUrl` and `privacyUrl` to their own pages and leaves `operator` empty. |
| privacyUrl | string | `""` | Address of the privacy policy in the sites and calendar share offers. Empty means the page of the landing page, under the same condition as `imprintUrl`. |
