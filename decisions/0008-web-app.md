---
status: superseded
superseded_by: 0009
date: 2026-12-21
---

# 0008 The web app

## Context

The API runs the sign-in with Google and holds the session (`/v1/auth/google/start`, `/v1/me`). The web app has to start the sign-in, carry invitation and share tokens, and speak two languages without a cookie of its own.

## Options

- Render on a server (Nuxt SSR), or ship static files.
- Keep the language in a cookie or in `localStorage`.
- Redirect old paths, or let them show the page-not-found page of the app.

## Decision

**The app is static.** Nuxt 4 with `ssr: false`, built by `nuxt generate` and served by static-server. The address of the API is not part of the build: static-server writes `/config.json` at start from its variables `api_url`, `imprint_url` and `privacy_url`, and the app refuses to start without a valid file.

**The API client is generated.** `packages/api-client` holds `openapi-fetch` on the types of `api/openapi.yaml`. `check:generate` fails when the types are stale. The browser sends cookies with every call (`credentials: include`), and the API allows the origin of the app.

**The language is in the path.** The locales are `en-US` and `de-DE`, and the full tag is the first path segment. The API knows `en` and `de` only, and the app maps between them. The app sets no cookie. The choice of the language is kept in `localStorage` (`calbridge_locale`). After a sign-in the app switches once to the language of the account.

**Five paths have no locale:** `/`, `/sign-in`, `/invite`, `/shares/accept` and `/settings/identities`. The API ends every sign-in on `/` or on `/sign-in?error=<code>` and every link of an identity on `/settings/identities`, so these exist. The last one goes to `/<locale>/settings`, which shows the failure of the link. They redirect to the same path under the chosen locale and keep the query and the fragment. Every other old path is not redirected: the static server answers every path with the shell of the app (status 200), and the app shows a "page not found" page. There is no redirect for `/invite/<token>`.

**Tokens travel in the fragment.** The link of an invitation is `APP_URL/invite#<token>` and the link of a share is `APP_URL/shares/accept#<token>`. A fragment reaches no server log. The page reads it, removes it from the address and holds it in memory. **The sign-in is a navigation.** The app sends the browser to `API/v1/auth/google/start`, with the token of an invitation as the query `invitation`, and the API sends it back to `/`. A share link for a person who is signed out cannot travel through the sign-in, because the API returns to `/`. The page keeps the token in `sessionStorage` of the tab, and the start page takes it out and goes on to the link.

**The calendars page lists shares only.** Connections and sync come later. The page shows what you offered, with the level and the end, and what was offered to you.

## Consequences

- The app and the API must share a site. In local runs both use `localhost`, so the `__Host-` session cookie of the API works on `http://localhost` in Chromium.
- A change of the languages needs a new path prefix and a new message file, and `check:app-i18n` guards the keys.
- A person who bookmarked an old path sees the page-not-found page of the app.
