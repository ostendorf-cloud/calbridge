# web

`web/` holds the Vue SPA on govue.

- A login shell and an authenticated shell prove the session and CSRF contract end to end.
- German and English i18n.
- The theme is generated from `web/src/theme/seed.json` through govue's own generator.

## Login

- `LoginView` carries sign-in with both factors, and sign-up with its TOTP enrolment.
- It shows a button per configured sign-in provider, with Apple marked as granting identity
  only.
- `LoginView` reads `registration_open` from the provider list. A closed instance shows a notice
  in place of the sign-up switch. The backend refuses a closed sign-up on its own.
- `LoginView` and the authenticated shell both carry a "back to the public site" link.
- It reads `config.publicSiteUrl` and renders no link where that is empty. See
  `internal/httpapi/AGENTS.md`.

## Account

- `AccountView` at `/account` lists the linked sign-in providers and links or unlinks one, on
  govue's `GovueAccountView` and `GovueOidcLink`. Every signed-in view links to it.
- It proves its own session with `GET /me` on mount, like the other signed-in views, and sends a
  401 to the login view.
- The link result comes back as `/account?link=done|failed`. `GovueOidcLink` reads it and shows
  the note, so the view adds none.
- The unlink asks for the account password. An account with no password sees no unlink button.

## Footer

- `App.vue` renders govue's `GovueFooter` under every route. It links imprint, privacy and terms
  on the public site, with `legalOrigin` from `publicSiteUrl()`. It lists no agreement page.
- Without `config.publicSiteUrl` the footer still renders, with no legal link, since there is
  nothing to link to.
- `main.ts` installs govue's language layer through `createAppGovue` in `src/i18n`, on the app's
  own `vue-i18n` instance with `detect: false`, so the footer reads in the language the app
  resolved. It relabels the terms link, which govue calls "AGB", with `footer.termsLink`.

## Canvas

- The Vue Flow canvas draws calendars as nodes grouped by account.
- The calendars shared with this account are nodes of their own.
- An edge is drawn by dragging one node onto another. The detail level is edited on the edge.
- An edge with `credential_refused` shows a badge and a hint in the edge list, and a marked label
  on the canvas. A `credential_refused` answer shows a localized message, never the server text.
- Every action on the canvas is reachable without a pointer drag.
- That is not a refinement. An edge that can only be created by dragging cannot be created from
  a keyboard, and drawing edges is the product.

## Grants

- The grant screen is the ledger of what was shared out and in, and where a share is revoked.

## Tokens

- `TokensView` at `/tokens` mints and revokes the API tokens an MCP client uses. See
  `docs/calbridge-mcp.md`.
- govue's `GovueMcpAccess` draws the section. The view owns every request and maps each error
  to `rateLimited` for a 429 and `failed` otherwise. A 401 goes to the login page.
- The endpoint comes from `config.mcpPublicUrl` through `src/mcpEndpoint.ts`. Without one the
  view shows a note in place of the section.
- The secret is in exactly one answer, the one that mints. The view holds it in one ref and
  drops it on `secret-hidden`. It is never stored and never listed.
- The lifetime is a fixed choice of 7, 30, 90 or 365 days, 30 by default. The server enforces
  1 to 365. The limit of 10 live tokens matches `maxLiveTokens` in `internal/httpapi`.
- The tool list repeats `internal/mcp/tools.go`. A new tool gets a `tokens.tools` text in both
  locales.
