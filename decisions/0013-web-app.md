---
status: accepted
date: 2026-12-27
---

# 0013 The web app

## Context

Decision 0009 fixed the web app: its build, its settings, its languages and its paths. The landing page now holds the imprint and the privacy page of calbridge, and `@ostendorf-cloud/ui` brings the language and color mode controls and the functions that keep the chosen language. This record carries 0009 over with these two changes.

## Options

- The app keeps its own key and its own controls for the language.
- The app takes the key `ui-locale` and the functions of the library, which the landing page uses too.

## Decision

**The app is static.** Nuxt 4 with `ssr: false`, built by `nuxt generate` and served by static-server. The address of the API is not part of the build: static-server writes `/config.json` at start from its variables `api_url`, `imprint_url` and `privacy_url`, and the app refuses to start without a valid file. The two legal addresses point to the pages of the landing page.

**The API client is generated.** `packages/api-client` holds `openapi-fetch` on the types of `api/openapi.yaml`. `check:generate` fails when the types are stale. The browser sends cookies with every call (`credentials: include`), and the API allows the origin of the app.

**The language is in the path.** The locales are `en-US` and `de-DE`, and the full tag is the first path segment. The API knows `en` and `de` only, and the app maps between them. The app itself sets no cookie, the sidebar of the library sets `sidebar_state` when the person folds it. A chosen language is kept in `localStorage` (`ui-locale`) with the functions of the library: after a choice, and after the switch to the language of the account, which happens once after a sign-in.

**Six paths have no locale:** `/`, `/sign-in`, `/invite`, `/shares/accept`, `/settings/identities` and `/calendars`. The API ends every sign-in on `/` or on `/sign-in?error=<code>`, every link of an identity on `/settings/identities` and every connect of a calendar account on `/calendars?connected=<provider>` or `/calendars?connect_error=<code>`, so these exist. The API does not know the language of the person. `/settings/identities` goes to `/<locale>/settings`, which shows the failure of the link. `/calendars` goes to `/<locale>/calendars`, which shows the result once and removes the query from the address. They redirect to the same path under the chosen locale and keep the query and the fragment. Every other old path is not redirected: the static server answers every path with the shell of the app (status 200), and the app shows a "page not found" page. There is no redirect for `/invite/<token>`.

**Tokens travel in the fragment.** The link of an invitation is `APP_URL/invite#<token>` and the link of a share is `APP_URL/shares/accept#<token>`. A fragment reaches no server log. The page reads it, removes it from the address and holds it in memory. **The sign-in is a navigation.** The app sends the browser to `API/v1/auth/google/start`, with the token of an invitation as the query `invitation`, and the API sends it back to `/`. A share link for a person who is signed out cannot travel through the sign-in, because the API returns to `/`. The page keeps the token in `sessionStorage` of the tab, and the start page takes it out and goes on to the link.

**The calendars page lists the connected calendar accounts and the shares.** Per account it shows the calendars with a switch for the ones that are read, and the removal of the account. Connections and sync come later. Below it are the shares you offered, with the level and the end, and the shares offered to you.

## Consequences

- A person who bookmarked `/calendars` reaches the page in their language instead of "page not found".
- The six unprefixed paths are listed in `app/utils/session-guard.ts`, and a test keeps the list and the redirect together.
- A language chosen before this change is under `calbridge_locale` and is not read anymore. The person chooses it once again.
- The privacy page now lives in this repository. Decision 0010 still places it in another one.
