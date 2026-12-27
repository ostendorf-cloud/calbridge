---
status: superseded
superseded_by: 0013
date: 2026-12-21
---

# 0009 The web app

## Context

Decision 0008 fixed the web app. A person now connects a calendar account on the calendars page: the API sends the browser to the provider and the provider sends it back to the API, which ends the connect with a redirect to the app. The API does not know the language of the person, so the return needs a path without a locale. 0008 allowed five such paths and said the page lists shares only.

## Options

- The API redirects to `/<locale>/calendars` with a fixed locale.
- The app takes `/calendars` without a locale and goes to the chosen locale, as it does for the link of an identity.

## Decision

**The app is static.** Nuxt 4 with `ssr: false`, built by `nuxt generate` and served by static-server. The address of the API is not part of the build: static-server writes `/config.json` at start from its variables `api_url`, `imprint_url` and `privacy_url`, and the app refuses to start without a valid file.

**The API client is generated.** `packages/api-client` holds `openapi-fetch` on the types of `api/openapi.yaml`. `check:generate` fails when the types are stale. The browser sends cookies with every call (`credentials: include`), and the API allows the origin of the app.

**The language is in the path.** The locales are `en-US` and `de-DE`, and the full tag is the first path segment. The API knows `en` and `de` only, and the app maps between them. The app sets no cookie. The choice of the language is kept in `localStorage` (`calbridge_locale`). After a sign-in the app switches once to the language of the account.

**Six paths have no locale:** `/`, `/sign-in`, `/invite`, `/shares/accept`, `/settings/identities` and `/calendars`. The API ends every sign-in on `/` or on `/sign-in?error=<code>`, every link of an identity on `/settings/identities` and every connect of a calendar account on `/calendars?connected=<provider>` or `/calendars?connect_error=<code>`, so these exist. The API does not know the language of the person. `/settings/identities` goes to `/<locale>/settings`, which shows the failure of the link. `/calendars` goes to `/<locale>/calendars`, which shows the result once and removes the query from the address. They redirect to the same path under the chosen locale and keep the query and the fragment. Every other old path is not redirected: the static server answers every path with the shell of the app (status 200), and the app shows a "page not found" page. There is no redirect for `/invite/<token>`.

**Tokens travel in the fragment.** The link of an invitation is `APP_URL/invite#<token>` and the link of a share is `APP_URL/shares/accept#<token>`. A fragment reaches no server log. The page reads it, removes it from the address and holds it in memory. **The sign-in is a navigation.** The app sends the browser to `API/v1/auth/google/start`, with the token of an invitation as the query `invitation`, and the API sends it back to `/`. A share link for a person who is signed out cannot travel through the sign-in, because the API returns to `/`. The page keeps the token in `sessionStorage` of the tab, and the start page takes it out and goes on to the link.

**The calendars page lists the connected calendar accounts and the shares.** Per account it shows the calendars with a switch for the ones that are read, and the removal of the account. Connections and sync come later. Below it are the shares you offered, with the level and the end, and the shares offered to you.

## Consequences

- A person who bookmarked `/calendars` reaches the page in their language instead of "page not found".
- The six unprefixed paths are listed in `app/utils/session-guard.ts`, and a test keeps the list and the redirect together.
