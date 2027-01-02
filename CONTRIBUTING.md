# Contributing

## Set up

```sh
mise install
pnpm install
git config core.hooksPath hooks/git
```

The commit hook needs `python3` on the path.

## Run it locally

You need a container engine and `git`. The API needs PostgreSQL 18 or newer. Compose runs it. Set `COMPOSE="docker compose"` when you use Docker.

```sh
task dev     # PostgreSQL, the Google and Microsoft stubs and the migrations through Compose, the API and the web app on the host with reload
task up      # build the images and run the whole application through Compose
task down    # stop
```

The landing page and the documentation need `task install:web` once. `task dev:landing` serves the landing page on `http://127.0.0.1:3200`, `task dev:docs` serves the documentation on `http://127.0.0.1:3100`. `task up` serves both as images on the same ports. `task landing:og-images` draws the link preview pictures, and `task landing:hero-screenshots` takes the screenshots of the hero again from the web app on the mock API. Run the second one after a visible change to the connections view.

The API listens on `http://localhost:8080`. The settings are in `.env.example`. `task dev` and `compose.yaml` set the values for local use.

Run `task check:docs-build` to export the documentation, check the footer and test navigation in Chromium. The browser switches languages without reloading and checks the article, sidebar, breadcrumb and links to adjacent pages. English pages have no language prefix. Published paths under `/en-US/` redirect to their unprefixed English pages, including the generated API reference. German paths start with `/de-DE/`.

## Brand artwork

Edit the palette in `packages/theme/tokens.css` and the calendar drawing in `packages/theme/mark.ts`. Run `task landing:og-images` to update the browser colors, favicons, touch icons, install manifests and icons, docs wordmarks and link previews. Run `task landing:hero-screenshots` to refresh both themes and languages from the mock app. Commit the generated files. `task check:landing-test` renders the artwork in memory and checks the files, including the same favicon on all three sites.

## Checks

```sh
task check
```

Each check is its own task named `check:<name>`. CI runs one job per check, named like the check. Each job is a required status of `main`.

The chart in `charts/calbridge` has five checks: `check:chart-lint`, `check:chart-unittest`, `check:chart-kubeconform`, `check:chart-docs` (the README of the chart is the one `task generate:chart` writes) and `check:chart-install`. The last one installs the chart with the images of your tree into a k3s cluster in one privileged container, so it needs a container engine.

`check:go-test` runs the database tests against a real PostgreSQL. It starts one through Compose. `CALBRIDGE_TEST_DATABASE_URL` points the tests at a server you already run, and the role needs the right to create databases and roles (`CREATEDB` and `CREATEROLE`), because the tests create the role `calbridge_api`. Without a container engine and without that variable the database tests skip with a message. When the variable `CI` is set, a missing engine fails the run, so CI never skips them. `check:image-build`, `check:image-run` and `check:chart-install` need a container engine as well. The browser tests of the landing page (`check:landing-e2e`) run on the host against the generated files and need no container. On a machine without one, only CI runs these checks. A local volume that existed before row-level security has no role `calbridge_api`: remove it once with `docker compose down --volumes` (`task reset`).

The checks of the web app are `check:app-lint` (ESLint and Prettier), `check:app-typecheck`, `check:app-test`, `check:app-build`, `check:app-i18n` (every key used in the code exists in both languages, and every language has the same keys) and `check:app-mock-e2e` (browser tests of the built web app on the mock API, with Chromium and axe). `check:app-e2e` runs the browser tests of the web app against the built images through Compose, with Chromium and axe. It needs a container engine, so only CI runs it, and it is not part of `task check`. `task fmt` formats the web workspace.

`check:gitignore` fails when the `.gitignore` differs from the stacks in its managed region. `task gitignore:sync` renders the region again after a tool update. Add own lines below the region, with a comment that says why.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s`.
- Three checks guard this: `commit-subjects` (the subject form), `commit-signoff` (the `Signed-off-by` line) and `commit-signatures` (GitHub reports every commit as verified).
- One feature per pull request, with its tests and its documentation.
- Pull requests are squash merged.

## Decisions

Choices that bind later changes are records in `decisions/`. Read the accepted ones that touch your area before you change it.

## Releases

Releases are cut with `release-me`. It keeps one release pull request open with the next version and the changelog. Merging that pull request tags the commit and creates the release as a draft. The `release` workflow publishes `ghcr.io/<owner>/calbridge-api`, `calbridge-app`, `calbridge-landing` and `calbridge-docs` for `linux/amd64` and `linux/arm64`. Each platform has an SBOM and provenance. Keyless `cosign` signs each image index, then the workflow publishes and signs `ghcr.io/<owner>/charts/calbridge`. `latest` moves only on a stable release. The release pull request writes `version` and `appVersion` of the chart, and a tag whose chart has another version publishes nothing.

`task release:next` shows the next version. Releases start once the variable `GH_APP_RELEASE_CLIENT_ID` and the secret `GH_APP_RELEASE_PRIVATE_KEY` of a GitHub App with write access to contents, pull requests and issues exist. Until then the release job is skipped.

To repeat a failed publish for an existing tag, run the workflow by hand on `main` with the tag. The tag must be on `main` and have a release. The repeat signs an image or a chart that has no signature and never overwrites a published version. An image index that lacks either release platform fails verification. `--publish` steps refuse to run outside this workflow.

To try the image builds, run the `release` workflow on the branch under test with `trial` enabled and a version such as `v0.0.0` in `tag`. Each image builds on the native runner for each platform. The trial exports the images locally on the runners without pushing them.
