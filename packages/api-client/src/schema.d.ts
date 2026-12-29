// Generated from api/openapi.yaml by `task generate`. Do not edit.

export interface paths {
    "/healthz": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Liveness
         * @description Says the process lives. It checks nothing else.
         */
        get: operations["getLiveness"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/readyz": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Readiness
         * @description Says the process can serve. The database must answer and the server must not be shutting down.
         */
        get: operations["getReadiness"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/providers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the providers a person can sign in with
         * @description Returns only the providers with a configured sign-in, always in the order OpenID Connect, Google,
         *     Microsoft, Apple, so the app shows a button for each. The list can be empty. A
         *     passkey is not listed, because it needs no provider. The route needs no session.
         */
        get: operations["listSignInProviders"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/google/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Start the sign-in with Google
         * @description Starts a sign-in with OpenID Connect, PKCE, `state` and `nonce`. It sets the
         *     cookie `__Host-calbridge_signin`, which binds the sign-in to this browser
         *     for 10 minutes, and redirects to Google.
         *
         *     `invitation` is the token of an invitation. It is kept on the server and
         *     never put into an address. Whether it is valid is decided at the callback.
         *     A token that is not a token ends in the app with `invitation_invalid`.
         *
         *     The route answers `404` when the server has no Google client configured.
         */
        get: operations["startGoogleSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/google/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish the sign-in with Google
         * @description Google sends the browser here. The route always answers with a redirect to
         *     the app and never shows an error page of its own.
         *
         *     On success the browser goes to `<app>/`. The route sets the session cookie
         *     `__Host-calbridge_session` and clears `__Host-calbridge_signin`. A session
         *     cookie of an earlier sign-in is revoked first.
         *
         *     On a failure the browser goes to `<app>/sign-in?error=<code>`, and no
         *     session is set. The codes are the values of `SigninError`.
         *
         *     A callback of a link (`GET /v1/auth/{provider}/link`) ends in `<app>/settings/identities`
         *     instead. See that route.
         *
         *     The route answers `404` when the server has no Google client configured.
         */
        get: operations["finishGoogleSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/oidc/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Start the sign-in with OpenID Connect
         * @description Starts a sign-in with OpenID Connect, PKCE, `state` and `nonce`. It sets the
         *     cookie `__Host-calbridge_signin`, which binds the sign-in to this browser
         *     for 10 minutes, and redirects to OpenID Connect.
         *
         *     `invitation` is the token of an invitation. It is kept on the server and
         *     never put into an address. Whether it is valid is decided at the callback.
         *     A token that is not a token ends in the app with `invitation_invalid`.
         *
         *     The route answers `404` when the server has no OpenID Connect client configured.
         */
        get: operations["startOIDCSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/oidc/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish the sign-in with OpenID Connect
         * @description OpenID Connect sends the browser here. The route always answers with a redirect to
         *     the app and never shows an error page of its own.
         *
         *     On success the browser goes to `<app>/`. The route sets the session cookie
         *     `__Host-calbridge_session` and clears `__Host-calbridge_signin`. A session
         *     cookie of an earlier sign-in is revoked first.
         *
         *     On a failure the browser goes to `<app>/sign-in?error=<code>`, and no
         *     session is set. The codes are the values of `SigninError`.
         *
         *     A callback of a link (`GET /v1/auth/{provider}/link`) ends in `<app>/settings/identities`
         *     instead. See that route.
         *
         *     The route answers `404` when the server has no OpenID Connect client configured.
         */
        get: operations["finishOIDCSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/microsoft/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Start the sign-in with Microsoft
         * @description Starts a sign-in with OpenID Connect, PKCE, `state` and `nonce`. It sets the
         *     cookie `__Host-calbridge_signin`, which binds the sign-in to this browser
         *     for 10 minutes, and redirects to Microsoft.
         *
         *     `invitation` is the token of an invitation. It is kept on the server and
         *     never put into an address. Whether it is valid is decided at the callback.
         *     A token that is not a token ends in the app with `invitation_invalid`.
         *
         *     The route answers `404` when the server has no Microsoft client configured.
         */
        get: operations["startMicrosoftSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/microsoft/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish the sign-in with Microsoft
         * @description Microsoft sends the browser here. The route always answers with a redirect to
         *     the app and never shows an error page of its own.
         *
         *     On success the browser goes to `<app>/`. The route sets the session cookie
         *     `__Host-calbridge_session` and clears `__Host-calbridge_signin`. A session
         *     cookie of an earlier sign-in is revoked first.
         *
         *     On a failure the browser goes to `<app>/sign-in?error=<code>`, and no
         *     session is set. The codes are the values of `SigninError`.
         *
         *     A callback of a link (`GET /v1/auth/{provider}/link`) ends in `<app>/settings/identities`
         *     instead. See that route.
         *
         *     The route answers `404` when the server has no Microsoft client configured.
         */
        get: operations["finishMicrosoftSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/apple/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Start the sign-in with Apple
         * @description Starts a sign-in with OpenID Connect with the scope `email`, `state` and
         *     `nonce`. It sets the cookie `__Host-calbridge_signin`, which binds the
         *     sign-in to this browser for 10 minutes, and redirects to Apple. Apple
         *     documents no PKCE, so the request has none.
         *
         *     `invitation` is the token of an invitation. It is kept on the server and
         *     never put into an address. Whether it is valid is decided at the callback.
         *     A token that is not a token ends in the app with `invitation_invalid`.
         *
         *     The route answers `404` when the server has no Apple client configured.
         */
        get: operations["startAppleSignIn"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/apple/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish the sign-in with Apple
         * @description The browser comes here from the `POST` of the same path. The route always
         *     answers with a redirect to the app and never shows an error page of its own.
         *
         *     On success the browser goes to `<app>/`. The route sets the session cookie
         *     `__Host-calbridge_session` and clears `__Host-calbridge_signin`. A session
         *     cookie of an earlier sign-in is revoked first.
         *
         *     On a failure the browser goes to `<app>/sign-in?error=<code>`, and no
         *     session is set. The codes are the values of `SigninError`.
         *
         *     A callback of a link (`GET /v1/auth/{provider}/link`) ends in `<app>/settings/identities`
         *     instead. See that route.
         *
         *     A relay address, which Apple makes for a person who hides the real one,
         *     is never matched to an account by e-mail. It registers only with an
         *     invitation made for exactly that address.
         *
         *     The route answers `404` when the server has no Apple client configured.
         */
        get: operations["finishAppleSignIn"];
        put?: never;
        /**
         * Receive the return of Apple
         * @description Apple sends the browser here with a `POST` (`response_mode=form_post`),
         *     from another site. The browser sends no cookie with it, and the `Origin`
         *     is `https://appleid.apple.com`, so this route is the one write route that
         *     needs no allowed `Origin`. It reads no cookie, sets none, writes nothing
         *     and only forwards: it answers `303` to `GET /v1/auth/apple/callback` with
         *     the same `code`, `state` and `error` in the query. The `GET` is a
         *     navigation of the browser, which sends the cookie of the sign-in.
         *
         *     The field `user` is ignored. A field the contract does not name is
         *     ignored as well. A field that is too long ends in a `400`.
         *
         *     The route answers `404` when the server has no Apple client configured.
         */
        post: operations["receiveAppleSignIn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/{provider}/link": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Link an identity to the account
         * @description Starts a sign-in at the provider that adds an identity to the account of the
         *     session. It sets the cookie `__Host-calbridge_signin` and redirects to the
         *     provider, which returns to the `callback` route of that provider. Apple
         *     returns with a `POST`, which `/v1/auth/apple/callback` forwards to its `GET`
         *     route, as for a sign-in.
         *
         *     At the callback, the session cookie must still belong to the same account.
         *     The browser then goes to `<app>/settings/identities?linked=<provider>`, or to
         *     `<app>/settings/identities?error=<code>` with a code of `LinkError`. The
         *     session is not changed. No e-mail address is compared: the person is signed
         *     in.
         *
         *     The route answers `404` when the server has no client for the provider.
         */
        get: operations["startIdentityLink"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/passkey/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start a sign-in with a passkey
         * @description Starts a sign-in with a discoverable passkey: the options carry no list of
         *     credentials, so the device offers the passkeys it has for this site. It sets the
         *     cookie `__Host-calbridge_passkey`, which binds the ceremony to this browser for 5
         *     minutes. The body is empty.
         */
        post: operations["startPasskeySignIn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/passkey/finish": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Finish a sign-in with a passkey
         * @description Checks the answer of the device and opens a session. A passkey sign-in never
         *     creates an account and never redeems an invitation. Every failure gives the same
         *     `401 signin_failed`, so the answer does not say whether the passkey is known: the
         *     passkey is unknown, the signature is wrong, the ceremony is missing, used or
         *     over, the account is disabled, or the counter of the passkey went back. A session
         *     of the browser ends before the new one begins.
         */
        post: operations["finishPasskeySignIn"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/push/google": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Receive a push notification of Google Calendar
         * @description The webhook that Google calls when a watched calendar changes. A notification
         *     has no body: the headers name the channel and the state. It needs no session
         *     and no `Origin`. The channel token is the secret.
         *
         *     The route answers `204` with an empty body for every notification: a valid one,
         *     an unknown or forged one, an expired one and one that could not be checked. The
         *     answer tells a caller nothing. A valid notification starts a sync pass of the
         *     connections that copy from the calendar. Polling stays the floor and finds
         *     every change anyway.
         *
         *     The body is at most 4 KiB. The route answers `429` above 600 requests a minute
         *     from one address, and `404` when push notifications are off
         *     (`CALBRIDGE_GOOGLE_PUSH`).
         */
        post: operations["receiveGooglePush"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/push/microsoft": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Receive a notification of Microsoft Graph
         * @description The webhook of the Microsoft Graph subscriptions, for change and lifecycle
         *     notifications. It needs no session and no `Origin`. The `clientState` is the
         *     secret.
         *
         *     With the query `validationToken`, the call is the validation of a new
         *     subscription. The route answers `200` with the token as `text/plain`, byte for
         *     byte. A token longer than 1 KiB gets `400`.
         *
         *     Otherwise the body is a document of notifications. The route reads only
         *     `value[].subscriptionId`, `value[].clientState` and `value[].lifecycleEvent`, and
         *     never the content of a notification. A notification with a known subscription and
         *     the right `clientState` starts a sync pass of the connections that copy from the
         *     calendar. `reauthorizationRequired` also renews the subscription, and
         *     `subscriptionRemoved` replaces it.
         *
         *     The route answers `204` with an empty body for every notification: a valid one,
         *     an unknown or forged one, an expired one and one that cannot be read. The body
         *     is not checked against a schema, and `Content-Type` is not looked at.
         *
         *     The body is at most 1 MiB. The route answers `429` above 600 requests a minute
         *     from one address, and `404` when push notifications are off
         *     (`CALBRIDGE_MICROSOFT_PUSH`).
         */
        post: operations["receiveMicrosoftPush"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/auth/logout": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Sign out
         * @description Revokes the session and clears the session cookie.
         */
        post: operations["logout"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/me": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The signed-in account
         * @description Returns the account of the session.
         */
        get: operations["getMe"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Change the account
         * @description Changes the display name and the language of the account. A field left out stays as it is.
         */
        patch: operations["updateMe"];
        trace?: never;
    };
    "/v1/me/identities": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The sign-in identities of the account
         * @description Returns the identities of the account, the oldest first. The subject at the provider is never returned.
         *     Add at least two passkeys, on different devices, so losing one does not lock you out.
         */
        get: operations["listIdentities"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/me/identities/{identity_id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Remove an identity
         * @description Removes an identity of the account and writes the audit entry `identity.removed`.
         *     The last identity of an account cannot be removed. Sessions stay.
         */
        delete: operations["deleteIdentity"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/me/passkeys/registration": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start adding a passkey
         * @description Starts the registration of a passkey for the account of the session. The options
         *     ask for a resident key and for user verification, and exclude the passkeys the
         *     account has. It sets the cookie `__Host-calbridge_passkey`, which binds the
         *     ceremony to this browser for 5 minutes. The body is empty.
         *
         *     Add at least two passkeys, on different devices, so losing one does not lock you out.
         */
        post: operations["startPasskeyRegistration"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/me/passkeys/registration/finish": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Finish adding a passkey
         * @description Checks the answer of the device and adds the passkey as an identity of the
         *     account, with the audit entry `identity.added`. The ceremony is used up whatever
         *     the outcome. The session must still be the one that started it. The identity has
         *     an empty `email`.
         */
        post: operations["finishPasskeyRegistration"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/connect/providers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the providers a calendar account can be connected at
         * @description Returns the providers the server has a client for, so the app shows a button for
         *     each. A provider the operator did not configure is not listed.
         */
        get: operations["listConnectProviders"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/connect/{provider}/start": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Connect a calendar account
         * @description Starts the connect of a calendar account at the provider for the personal
         *     organization of the session. It sets the cookie `__Host-calbridge_connect`
         *     and redirects to the provider, which returns to the `callback` route. The
         *     browser opens this route itself: it is a redirect, not a call of a script.
         *
         *     The route answers `404` when the server has no client for the provider.
         */
        get: operations["startConnect"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/connect/{provider}/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish the connect of a calendar account
         * @description The provider sends the browser here. The route always answers with a redirect to
         *     the app and never shows an error page of its own. It needs the connect cookie
         *     and the session of the account that started the connect.
         *
         *     On success it stores the account with its calendars and the browser goes to
         *     `<app>/calendars?connected=<provider>`. The first calendar of a new account is
         *     tracked. An account that is connected already keeps its grant and gets the new
         *     credential.
         *
         *     On a failure the browser goes to `<app>/calendars?connect_error=<code>` with a
         *     code of `ConnectError`, and nothing is stored. The text of the provider never
         *     reaches the app. In both cases the cookie `__Host-calbridge_connect` is cleared.
         *
         *     The route answers `404` when the server has no client for the provider.
         */
        get: operations["finishConnect"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/grants": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the connected calendar accounts
         * @description Returns the connected accounts of the personal organization of the session, with
         *     their calendars and their state. A grant with `status` `needs_attention` waits
         *     for the person: its `status_reason` says why. A secret is never returned.
         */
        get: operations["listGrants"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/grants/icloud": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Connect an iCloud account
         * @description Connects an iCloud account with an Apple ID and an app-specific password. The
         *     server checks both with a live CalDAV discovery on iCloud before it stores
         *     anything, and reads the calendars. The password is stored encrypted and never
         *     returned.
         *
         *     An account that is connected already gets the new password, is `ok` again and
         *     keeps its poll interval unless `poll_interval_seconds` is given.
         *
         *     - `icloud_credential_rejected`: iCloud refuses the Apple ID or the password. Nothing is stored.
         *     - `provider_unavailable`: iCloud did not answer, or answered with an error. Nothing is stored.
         */
        post: operations["createICloudGrant"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/grants/icloud/{grant_id}/credential": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Replace the password of an iCloud account
         * @description Replaces the Apple ID and the app-specific password of a grant, for a person
         *     whose password iCloud rejected. The same check runs as at connect. The new
         *     credential has to belong to the same iCloud account as the grant
         *     (`icloud_account_mismatch`). On success the grant is `ok` again, its
         *     `status_reason` is empty and the poller reads it at the next round.
         */
        put: operations["replaceICloudCredential"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/grants/{grant_id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Remove a connected account
         * @description Removes the grant with its calendars and its read state. The token is not revoked
         *     at the provider: the person does that in the account settings of the provider.
         *
         *     The answer is `409 grant_in_use` while a connection uses a calendar of the grant.
         */
        delete: operations["deleteGrant"];
        options?: never;
        head?: never;
        /**
         * Change the settings of a grant
         * @description Changes how often the poller reads the calendars of a grant.
         */
        patch: operations["updateGrant"];
        trace?: never;
    };
    "/v1/grants/{grant_id}/calendars/{calendar_id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Choose whether a calendar is read
         * @description Sets `tracked` of one calendar of a grant. Only a tracked calendar is read.
         *
         *     The answer is `409 calendar_in_use` when the request untracks a calendar a
         *     connection uses.
         */
        patch: operations["updateGrantCalendar"];
        trace?: never;
    };
    "/v1/audit-entries": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The audit entries of the account
         * @description Lists the audit entries of the personal organization of the account, the newest
         *     first: the actions of its shares and the sign-in methods it added or removed. Each
         *     side of a share has its own entries and sees only its own.
         */
        get: operations["listAuditEntries"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/shares": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The shares of the account
         * @description Lists the shares the account offered and received, the newest first. Entries
         *     the caller has hidden are omitted.
         */
        get: operations["listShares"];
        put?: never;
        /**
         * Offer a share
         * @description Offers one calendar to the person behind an e-mail address and mails
         *     them a link. A limit stops the offer with `share_limit_reached`, and `limit`
         *     names it.
         */
        post: operations["createShare"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/shares/accept": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Accept a share
         * @description Accepts an offer with the token of its link. An unknown, used, ended and
         *     expired token answer alike with `share_token_invalid`. A client address can try
         *     a limited number of tokens a minute.
         */
        post: operations["acceptShare"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/shares/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Bind a source or change the level of a share
         * @description Only the offering side can set the source once and change the level. The offer must be live or accepted.
         */
        patch: operations["updateShare"];
        trace?: never;
    };
    "/v1/shares/{id}/end": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End a share
         * @description Ends the share for both sides and queues removal of its copies. Repeating the call succeeds.
         */
        post: operations["endShare"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/shares/{id}/hide": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Hide an ended share or expired offer
         * @description Removes the entry from the caller’s list only. The other side keeps its entry.
         *     Hourly cleanup deletes the row when all sides have hidden it and it is at least
         *     24 hours old, or 90 days after it ended or expired. Cleanup waits for copies to be removed.
         */
        post: operations["hideShare"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/shares/hide-ended": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Hide all ended shares and expired offers
         * @description Removes all closed entries without remaining copies from the caller’s list only. The other side keeps its entry.
         *     Hourly cleanup deletes the row when all sides have hidden it and it is at least
         *     24 hours old, or 90 days after it ended or expired. Cleanup waits for copies to be removed.
         */
        post: operations["hideEndedShares"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/connections": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the connections
         * @description Returns the connections of the personal organization of the session, one
         *     direction each, the oldest first, with the status of their copies.
         */
        get: operations["listConnections"];
        put?: never;
        /**
         * Create a connection between two calendars
         * @description Creates a connection that copies the source calendar into the target calendar, in
         *     the state `active`. The first copy starts at the next run of the sync, so after one
         *     sync interval at most. Reading is switched on for the source calendar. The rules are
         *     part of a local connection from the start.
         *
         *     For an accepted, bound share, send only `share_id` and `target_calendar_id`.
         *     The sender sets the level. A shared connection cannot be paused or edited.
         *     Its source is represented by `share_id` and `share_label` instead of a calendar ID.
         *
         *     - `validation_failed`: a calendar is unknown, source and target are the same
         *       calendar, or the levels and rules do not fit.
         *     - `target_not_writable`: Calbridge cannot write the target calendar.
         *     - `connection_exists`: there is a connection in this direction, also one that is
         *       `ending`.
         *     - `connection_limit_reached`: there are as many connections as the server allows,
         *       those that are `ending` included.
         */
        post: operations["createConnection"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/connections/{connection_id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read a connection with its rules
         * @description Returns one connection with its rules in order.
         */
        get: operations["getConnection"];
        put?: never;
        post?: never;
        /**
         * Delete a connection
         * @description Ends the connection. It is `ending` until the sync has done its part, then it is
         *     gone. `copies` says what happens to the copies in the target calendar:
         *
         *     - `remove`: Calbridge removes them.
         *     - `keep`: Calbridge forgets them and calls no provider. The events stay, and
         *       Calbridge never copies them on.
         *
         *     A shared connection accepts only `remove` and also ends the share.
         *
         *     While a local connection is `ending` with `remove`, a second delete with `keep` replaces
         *     it, for example when the target calendar can no longer be written. `keep` never
         *     goes back to `remove`.
         */
        delete: operations["deleteConnection"];
        options?: never;
        head?: never;
        /**
         * Change the level and the rules of a connection
         * @description Changes the level, the highest level and the rules of a connection. A field that
         *     is left out stays. `rules` replaces the whole ordered list: a rule keeps its `id`
         *     when the ID belongs to the connection, a rule without an `id` is new, and an
         *     unknown `id` is a validation error. The copies are rewritten, added or removed at
         *     the next run.
         *
         *     - `invalid_state`: the connection is `ending` and no longer changes.
         */
        patch: operations["updateConnection"];
        trace?: never;
    };
    "/v1/connections/{connection_id}/pause": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Pause a connection
         * @description No more runs until the connection is resumed. The copies stay, also those that need
         *     attention: they are not removed while the connection is paused or a calendar is gone. Pausing a paused
         *     connection changes nothing.
         *
         *     - `invalid_state`: the connection is `ending`.
         */
        post: operations["pauseConnection"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/connections/{connection_id}/resume": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Resume a paused connection
         * @description The next run of the sync passes the connection again. The 14 days of the copies that
         *     need attention start again. Resuming an active connection changes nothing.
         *
         *     - `invalid_state`: the connection is `ending`.
         */
        post: operations["resumeConnection"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        /**
         * @description The language of an account.
         * @example en
         * @enum {string}
         */
        Locale: "en" | "de";
        UpdateMeRequest: {
            /** @example Anna Example */
            display_name?: string;
            locale?: components["schemas"]["Locale"];
        };
        /**
         * @description What the other side sees of a calendar.
         * @example busy
         * @enum {string}
         */
        ShareLevel: "busy" | "title" | "details";
        /**
         * @description Whether the account offered the share or received it.
         * @example offered
         * @enum {string}
         */
        ShareSide: "offered" | "received";
        /**
         * @example proposed
         * @enum {string}
         */
        ShareState: "proposed" | "accepted" | "ended" | "expired";
        Share: {
            /**
             * Format: uuid
             * @example 0193a5e0-7c1a-7b3e-9d3a-2f1c8e4b5a61
             */
            id: string;
            /** @description Both sides see whether the provider stopped listing the source. */
            source_gone: boolean;
            bound: boolean;
            connected: boolean;
            ending: boolean;
            trouble: boolean;
            error_code?: components["schemas"]["ConnectionErrorCode"];
            /** Format: uuid */
            source_calendar_id?: string;
            /** Format: uuid */
            connection_id?: string;
            side: components["schemas"]["ShareSide"];
            /**
             * @description The name of the other side. It is empty until the offer is accepted.
             * @example Ben Example
             */
            other_name: string;
            /**
             * @description The address of the offer. Only the offering side sees it.
             * @example ben@example.org
             */
            to_email?: string;
            level: components["schemas"]["ShareLevel"];
            state: components["schemas"]["ShareState"];
            /**
             * Format: date-time
             * @example 2027-01-03T12:00:00Z
             */
            expires_at: string;
            /**
             * Format: date-time
             * @example 2026-12-20T12:00:00Z
             */
            created_at: string;
            /**
             * Format: date-time
             * @example null
             */
            accepted_at: string | null;
            /**
             * Format: date-time
             * @example null
             */
            ended_at: string | null;
        };
        AuditEntry: {
            /** Format: uuid */
            id: string;
            /**
             * @description What happened. The known values are `share.offered`, `share.bound`, `share.connected`, `share.accepted`,
             *     `share.level_changed`, `share.ended`, `share.expired`, `identity.added`,
             *     `identity.removed` and `identity.passkey_counter_rejected`. Later versions may add values, so a client shows any other
             *     value in a generic way.
             * @example share.offered
             */
            action: string;
            /**
             * @description What the entry is about, for example `share` or `identity`.
             * @example share
             */
            subject_type: string;
            /** Format: uuid */
            subject_id: string;
            /** Format: date-time */
            at: string;
            /**
             * @description True when the account of the session did it itself.
             * @example true
             */
            by_you: boolean;
            /**
             * @description The name of the other side of a share. Empty when it is not known or the other side is deleted.
             * @example Ben Beispiel
             */
            other_name: string;
        };
        AuditEntryPage: {
            items: components["schemas"]["AuditEntry"][];
            /** @example null */
            next_cursor: string | null;
        };
        SharePage: {
            items: components["schemas"]["Share"][];
            /** @example null */
            next_cursor: string | null;
        };
        CreateShareRequest: {
            /** Format: uuid */
            source_calendar_id?: string;
            /** @example ben@example.org */
            email: string;
            level: components["schemas"]["ShareLevel"];
        };
        UpdateShareRequest: {
            /** Format: uuid */
            source_calendar_id?: string;
            level?: components["schemas"]["ShareLevel"];
        };
        AcceptShareRequest: {
            /** @example k3Hq0vQ1xXn4Yt5Lw2m9Rz8uVb7Cd6Ef1Gh0Ij3Kl4M */
            token: string;
        };
        /**
         * @description The limit of sharing that stopped the action.
         * @example open_offers
         * @enum {string}
         */
        ShareLimit: "open_offers" | "accepted" | "offers_per_day";
        Me: {
            /** Format: uuid */
            id: string;
            /** @example Anna Muster */
            display_name: string;
            /** @example de */
            locale: string;
            /** Format: uuid */
            personal_organization_id: string;
        };
        ICloudCredentials: {
            /**
             * @description The Apple ID, an e-mail address.
             * @example anna@icloud.com
             */
            apple_id: string;
            /**
             * Format: password
             * @description An app-specific password. Create it at appleid.apple.com under Sign-In and
             *     Security. The account needs two-factor authentication. Changing the Apple
             *     password revokes it.
             */
            app_password: string;
            /**
             * @description How often the calendars are read. The default is 900 (15 minutes).
             * @example 900
             */
            poll_interval_seconds?: number;
        };
        GrantUpdate: {
            /**
             * @description How often the calendars are read, from 5 minutes to 24 hours.
             * @example 900
             */
            poll_interval_seconds: number;
        };
        GrantList: {
            items: components["schemas"]["Grant"][];
        };
        Grant: {
            /** Format: uuid */
            id: string;
            /** @enum {string} */
            provider: "google" | "microsoft" | "icloud";
            /**
             * @description The address of the connected account. For iCloud, the Apple ID.
             * @example anna@icloud.com
             */
            email: string;
            /**
             * @description A grant that needs attention is not read until the person acts.
             * @enum {string}
             */
            status: "ok" | "needs_attention";
            /**
             * @description A code, `null` while the status is `ok`. `reauthorize` means the provider
             *     rejected the credential, and for iCloud the person replaces the password.
             *     `credential_unreadable` means the server cannot open the stored credential.
             * @example reauthorize
             */
            status_reason: string | null;
            /**
             * @description How often the calendars are read. `null` means the interval of the server.
             * @example 900
             */
            poll_interval_seconds: number | null;
            /** Format: date-time */
            created_at: string;
            calendars: components["schemas"]["GrantCalendar"][];
        };
        GrantCalendar: {
            /** Format: uuid */
            id: string;
            /** @example Home */
            name: string;
            /** @example #FF2968 */
            color: string;
            /** @enum {string} */
            access_role: "owner" | "writer" | "reader";
            tracked: boolean;
            /** @description The provider no longer lists this calendar. A connection or share still uses it. A gone calendar is never writable. */
            gone: boolean;
            /** @description Whether Calbridge can write copies into this calendar, so it can be the target of a connection. */
            writable: boolean;
            /**
             * @description The code of the last failed read of this calendar, for example `forbidden`. `null` when it worked.
             * @example forbidden
             */
            last_error_code: string | null;
        };
        /** @enum {string} */
        ConnectProvider: "google" | "microsoft";
        ConnectProviderList: {
            items: components["schemas"]["ConnectProvider"][];
        };
        /**
         * @description The code of a failed connect, in the query `connect_error` of `<app>/calendars`.
         *
         *     - `connect_failed`: the provider refused or the person canceled, the connect is
         *       over or does not match this browser or this session, or the provider did not
         *       give a credential.
         *     - `provider_unavailable`: the provider did not list the calendars of the account.
         *       Nothing is stored.
         *     - `google_calendar_read_required`: the access Google gave does not include
         *       reading the calendars. Nothing is stored.
         *     - `microsoft_calendar_read_required`: the access Microsoft gave does not include
         *       reading the calendars. Nothing is stored.
         * @example connect_failed
         * @enum {string}
         */
        ConnectError: "connect_failed" | "provider_unavailable" | "google_calendar_read_required" | "microsoft_calendar_read_required";
        GrantCalendarUpdate: {
            tracked: boolean;
        };
        /**
         * @description How much of an event a copy shows.
         * @enum {string}
         */
        ConnectionLevel: "busy" | "title" | "details";
        /** @enum {string} */
        ConnectionState: "active" | "paused" | "ending";
        /**
         * @description A missing calendar (`calendar_gone`) or the reason the last run failed. `unfinished` is a run that reached its time
         *     limit and goes on at the next one.
         * @example reauthorize
         * @enum {string}
         */
        ConnectionErrorCode: "reauthorize" | "forbidden" | "not_found" | "calendar_gone" | "target_not_owned" | "write_not_granted" | "rate_limited" | "unavailable" | "invalid_response" | "unfinished" | "internal";
        /**
         * @description The calendar an error is about. `null` when it is about neither.
         * @example target
         * @enum {string|null}
         */
        ConnectionSide: "source" | "target" | null;
        /** @description The error of the last run. `null` when it worked or none has run. */
        ConnectionError: {
            code: components["schemas"]["ConnectionErrorCode"];
            calendar: components["schemas"]["ConnectionSide"];
        } | null;
        ConnectionStatus: {
            /** @example 42 */
            copies_synced: number;
            /** @example 0 */
            copies_needs_attention: number;
            /**
             * Format: date-time
             * @description When the last run started.
             */
            last_run_at: string | null;
            /**
             * Format: date-time
             * @description When the last run that worked started.
             */
            last_synced_at: string | null;
            /**
             * Format: date-time
             * @description An estimate of the next run, the last one plus the sync interval. `null` while the connection is paused or a calendar is gone.
             */
            next_run_at: string | null;
            error: components["schemas"]["ConnectionError"];
        };
        Connection: {
            /** Format: uuid */
            id: string;
            /** Format: uuid */
            source_calendar_id?: string;
            /** Format: uuid */
            share_id?: string;
            /** @description The name of the person who shares */
            share_label?: string;
            trouble?: boolean;
            /** Format: uuid */
            target_calendar_id: string;
            level: components["schemas"]["ConnectionLevel"];
            /** @description The highest level a rule with a title word may raise a copy to (decision 0007). Not below `level`. */
            max_level: components["schemas"]["ConnectionLevel"];
            state: components["schemas"]["ConnectionState"];
            /** @description While `ending`, whether the copies stay in the target calendar. */
            keep_copies: boolean;
            status: components["schemas"]["ConnectionStatus"];
            /** Format: date-time */
            updated_at: string;
        };
        ConnectionPage: {
            items: components["schemas"]["Connection"][];
            next_cursor: string | null;
        };
        /** @enum {string} */
        ConnectionRuleAction: "skip" | "busy" | "title" | "details";
        /**
         * @description What an event must be for a rule to apply. Every field that is set must hold, and a
         *     match without a field is invalid (decision 0007).
         */
        ConnectionRuleMatch: {
            private?: boolean;
            all_day?: boolean;
            weekend?: boolean;
            /**
             * @description A whole word of the title, ignoring case.
             * @example lunch
             */
            title_word?: string;
        };
        ConnectionRule: {
            /** Format: uuid */
            id: string;
            position: number;
            match: components["schemas"]["ConnectionRuleMatch"];
            action: components["schemas"]["ConnectionRuleAction"];
        };
        ConnectionRuleInput: {
            /**
             * Format: uuid
             * @description Left out for a new rule.
             */
            id?: string;
            match: components["schemas"]["ConnectionRuleMatch"];
            action: components["schemas"]["ConnectionRuleAction"];
        };
        ConnectionDetail: components["schemas"]["Connection"] & {
            /** @description The rules in the order they are kept. */
            rules: components["schemas"]["ConnectionRule"][];
        };
        ConnectionCreate: components["schemas"]["LocalConnectionCreate"] | components["schemas"]["SharedConnectionCreate"];
        SharedConnectionCreate: {
            /** Format: uuid */
            share_id: string;
            /** Format: uuid */
            target_calendar_id: string;
        };
        LocalConnectionCreate: {
            /** Format: uuid */
            source_calendar_id: string;
            /** Format: uuid */
            target_calendar_id: string;
            level: components["schemas"]["ConnectionLevel"];
            /** @description Left out, it is `level`. */
            max_level?: components["schemas"]["ConnectionLevel"];
            rules?: components["schemas"]["ConnectionRuleInput"][];
        };
        ConnectionUpdate: {
            level?: components["schemas"]["ConnectionLevel"];
            max_level?: components["schemas"]["ConnectionLevel"];
            /** @description Replaces the whole ordered list. */
            rules?: components["schemas"]["ConnectionRuleInput"][];
        };
        /** @enum {string} */
        IdentityProvider: "oidc" | "google" | "microsoft" | "apple";
        IdentityProviderList: {
            items: components["schemas"]["IdentityProvider"][];
            /** @description The operator's label, only when OpenID Connect is enabled and named. */
            oidc_button_name?: string;
        };
        /**
         * @description The kind of a sign-in identity. A client shows any other value in a generic way.
         * @example google
         * @enum {string}
         */
        IdentityKind: "oidc" | "google" | "microsoft" | "apple" | "passkey";
        Identity: {
            /** Format: uuid */
            id: string;
            provider: components["schemas"]["IdentityKind"];
            /**
             * @description The address the provider reported at the last sign-in. Empty for the provider `passkey`.
             * @example anna@example.org
             */
            email: string;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            last_used_at: string;
        };
        IdentityList: {
            items: components["schemas"]["Identity"][];
            next_cursor: string | null;
        };
        /** @description The options for the browser, as the WebAuthn library writes them. A client hands `publicKey` to `PublicKeyCredential.parseCreationOptionsFromJSON` or `parseRequestOptionsFromJSON`. */
        PasskeyOptions: {
            /** @description The JSON form of the public key options. */
            publicKey: {
                [key: string]: unknown;
            };
        };
        /** @description The JSON form of a public key credential, as `PublicKeyCredential.toJSON()` returns it. The server reads the fields the WebAuthn specification names. */
        PasskeyCredential: {
            [key: string]: unknown;
        };
        /**
         * @description The code of a failed link, in the query `error` of `<app>/settings/identities`.
         *
         *     - `identity_in_use`: the identity belongs to an account already.
         *     - `signin_failed`: the provider refused, the link is over or does not match this
         *       browser or this session, or the address is not verified.
         * @example identity_in_use
         * @enum {string}
         */
        LinkError: "identity_in_use" | "signin_failed";
        /**
         * @description The code of a failed sign-in, in the query `error` of `<app>/sign-in`.
         *
         *     - `invitation_invalid`: the invitation is unknown, revoked, used or expired.
         *     - `invitation_email_mismatch`: the address of the provider is not the invited one.
         *     - `email_in_use`: an account has this address already. The person signs in
         *       the known way and links it there.
         *     - `not_registered`: the identity is unknown and there is no invitation.
         *     - `signin_failed`: the provider refused, the sign-in is over or does not match
         *       this browser, the address is not verified, or the account is disabled. A sign-in
         *       with a passkey fails with this code too, as the `code` of `401`.
         * @example not_registered
         * @enum {string}
         */
        SigninError: "invitation_invalid" | "invitation_email_mismatch" | "email_in_use" | "not_registered" | "signin_failed";
        Status: {
            /**
             * @example ok
             * @enum {string}
             */
            status: "ok" | "ready";
        };
        Problem: {
            /** @example about:blank */
            type: string;
            /** @example The service is not ready */
            title: string;
            /** @example 503 */
            status: number;
            detail?: string;
            code: components["schemas"]["ErrorCode"];
            limit?: components["schemas"]["ShareLimit"];
            /** @description The fields that failed validation. */
            errors?: components["schemas"]["FieldError"][];
        };
        /**
         * @description Stable and machine readable.
         * @example validation_failed
         * @enum {string}
         */
        ErrorCode: "unauthenticated" | "origin_not_allowed" | "forbidden" | "not_found" | "last_identity" | "identity_in_use" | "signin_failed" | "passkey_invalid" | "validation_failed" | "conflict" | "invalid_state" | "payload_too_large" | "rate_limited" | "icloud_credential_rejected" | "icloud_account_mismatch" | "provider_unavailable" | "grant_in_use" | "calendar_gone" | "calendar_in_use" | "share_token_invalid" | "share_limit_reached" | "connection_exists" | "connection_limit_reached" | "target_not_writable" | "not_implemented" | "internal";
        FieldError: {
            /** @example email */
            field: string;
            code: components["schemas"]["FieldErrorCode"];
            detail?: string;
        };
        /**
         * @example required
         * @enum {string}
         */
        FieldErrorCode: "required" | "invalid_format" | "too_long" | "too_short" | "out_of_range" | "not_unique";
    };
    responses: never;
    parameters: {
        /** @description The ID of the grant. */
        GrantId: string;
        /** @description The ID of the connection. */
        ConnectionId: string;
        /** @description The ID of the share. */
        ShareId: string;
    };
    requestBodies: never;
    headers: never;
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getLiveness: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The process lives. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Status"];
                };
            };
        };
    };
    getReadiness: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The process can serve. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Status"];
                };
            };
            /** @description The database does not answer, or the server is shutting down. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listSignInProviders: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The providers. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    /**
                     * @example {
                     *       "items": [
                     *         "oidc",
                     *         "google",
                     *         "microsoft",
                     *         "apple"
                     *       ]
                     *     }
                     */
                    "application/json": components["schemas"]["IdentityProviderList"];
                };
            };
        };
    };
    startGoogleSignIn: {
        parameters: {
            query?: {
                /** @description The token of an invitation, for a person who registers. */
                invitation?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to Google, or to the app with an error. */
            302: {
                headers: {
                    /** @description The address of Google, or `<app>/sign-in?error=<code>`. */
                    Location?: string;
                    /** @description The cookie `__Host-calbridge_signin`, with `Max-Age=600`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with Google is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishGoogleSignIn: {
        parameters: {
            query?: {
                /** @description The authorization code of Google. */
                code?: string;
                /** @description The `state` of the start. */
                state?: string;
                /** @description The error code Google sends when the person refuses. */
                error?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the app, with or without an error code. */
            302: {
                headers: {
                    /** @description `<app>/` on success, `<app>/sign-in?error=<code>` on failure. */
                    Location?: string;
                    /** @description The session cookie on success, and a cleared `__Host-calbridge_signin`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with Google is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startOIDCSignIn: {
        parameters: {
            query?: {
                /** @description The token of an invitation, for a person who registers. */
                invitation?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to OpenID Connect, or to the app with an error. */
            302: {
                headers: {
                    /** @description The address of OpenID Connect, or `<app>/sign-in?error=<code>`. */
                    Location?: string;
                    /** @description The cookie `__Host-calbridge_signin`, with `Max-Age=600`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with OpenID Connect is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishOIDCSignIn: {
        parameters: {
            query?: {
                /** @description The authorization code of OpenID Connect. */
                code?: string;
                /** @description The `state` of the start. */
                state?: string;
                /** @description The error code OpenID Connect sends when the person refuses. */
                error?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the app, with or without an error code. */
            302: {
                headers: {
                    /** @description `<app>/` on success, `<app>/sign-in?error=<code>` on failure. */
                    Location?: string;
                    /** @description The session cookie on success, and a cleared `__Host-calbridge_signin`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with OpenID Connect is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startMicrosoftSignIn: {
        parameters: {
            query?: {
                /** @description The token of an invitation, for a person who registers. */
                invitation?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to Microsoft, or to the app with an error. */
            302: {
                headers: {
                    /** @description The address of Microsoft, or `<app>/sign-in?error=<code>`. */
                    Location?: string;
                    /** @description The cookie `__Host-calbridge_signin`, with `Max-Age=600`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with Microsoft is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishMicrosoftSignIn: {
        parameters: {
            query?: {
                /** @description The authorization code of Microsoft. */
                code?: string;
                /** @description The `state` of the start. */
                state?: string;
                /** @description The error code Microsoft sends when the person refuses. */
                error?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the app, with or without an error code. */
            302: {
                headers: {
                    /** @description `<app>/` on success, `<app>/sign-in?error=<code>` on failure. */
                    Location?: string;
                    /** @description The session cookie on success, and a cleared `__Host-calbridge_signin`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with Microsoft is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startAppleSignIn: {
        parameters: {
            query?: {
                /** @description The token of an invitation, for a person who registers. */
                invitation?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to Apple, or to the app with an error. */
            302: {
                headers: {
                    /** @description The address of Apple, or `<app>/sign-in?error=<code>`. */
                    Location?: string;
                    /** @description The cookie `__Host-calbridge_signin`, with `Max-Age=600`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with Apple is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishAppleSignIn: {
        parameters: {
            query?: {
                /** @description The authorization code of Apple. */
                code?: string;
                /** @description The `state` of the start. */
                state?: string;
                /** @description The error code Apple sends when the person refuses or ends the sign-in. */
                error?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the app, with or without an error code. */
            302: {
                headers: {
                    /** @description `<app>/` on success, `<app>/sign-in?error=<code>` on failure. */
                    Location?: string;
                    /** @description The session cookie on success, and a cleared `__Host-calbridge_signin`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in with Apple is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    receiveAppleSignIn: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-www-form-urlencoded": {
                    code?: string;
                    state?: string;
                    error?: string;
                    user?: string;
                };
            };
        };
        responses: {
            /** @description Go to `GET /v1/auth/apple/callback` with the same query. */
            303: {
                headers: {
                    /** @description `/v1/auth/apple/callback?code=<code>&state=<state>&error=<error>`, with the fields Apple sent. */
                    Location?: string;
                    /** @description `no-store`. */
                    "Cache-Control"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description A field is too long or the body is not a form. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The sign-in with Apple is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startIdentityLink: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                provider: components["schemas"]["IdentityProvider"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the provider. */
            302: {
                headers: {
                    /** @description The address of the provider. */
                    Location?: string;
                    /** @description The cookie `__Host-calbridge_signin`, with `Max-Age=600`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The sign-in with this provider is off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startPasskeySignIn: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The options for `navigator.credentials.get`. */
            200: {
                headers: {
                    /** @description The cookie `__Host-calbridge_passkey`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PasskeyOptions"];
                };
            };
            /** @description Too many requests. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishPasskeySignIn: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The credential, as `PublicKeyCredential.toJSON()` returns it. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["PasskeyCredential"];
            };
        };
        responses: {
            /** @description Signed in. The session cookie is set and the cookie of the ceremony is cleared. */
            204: {
                headers: {
                    /** @description The session cookie and the cleared cookie of the ceremony. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The sign-in failed (`signin_failed`). */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    receiveGooglePush: {
        parameters: {
            query?: never;
            header?: {
                /** @description The ID of the channel. */
                "X-Goog-Channel-ID"?: string;
                /** @description The token of the channel, which Calbridge chose when it opened the channel. */
                "X-Goog-Channel-Token"?: string;
                /** @description The opaque ID of the watched resource. */
                "X-Goog-Resource-ID"?: string;
                /** @description `sync` for the first message of a channel, `exists` or `not_exists` for a change. */
                "X-Goog-Resource-State"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The notification is received. The answer is the same whatever the notification is. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Push notifications are off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The body is larger than 4 KiB. */
            413: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    receiveMicrosoftPush: {
        parameters: {
            query?: {
                /** @description The token of the validation of a new subscription. At most 1 KiB. */
                validationToken?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description A document of notifications. Microsoft sends `application/json`. */
        requestBody?: {
            content: {
                "application/octet-stream": string;
            };
        };
        responses: {
            /** @description The validation of a subscription. The body is the token. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/plain": string;
                };
            };
            /** @description The notification is received. The answer is the same whatever the notification is. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The validation token is longer than 1 KiB. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Push notifications are off. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The body is larger than 1 MiB. */
            413: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    logout: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The session is over. */
            204: {
                headers: {
                    /** @description The cleared session cookie. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    getMe: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The account. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Me"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    updateMe: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The fields to change. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateMeRequest"];
            };
        };
        responses: {
            /** @description The account after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Me"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listIdentities: {
        parameters: {
            query?: {
                limit?: number;
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of identities. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IdentityList"];
                };
            };
            /** @description The cursor or the limit is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    deleteIdentity: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                identity_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The identity is removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The identity is unknown or belongs to another account. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description It is the last identity of the account (`last_identity`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startPasskeyRegistration: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The options for `navigator.credentials.create`. */
            200: {
                headers: {
                    /** @description The cookie `__Host-calbridge_passkey`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PasskeyOptions"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishPasskeyRegistration: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The credential, as `PublicKeyCredential.toJSON()` returns it. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["PasskeyCredential"];
            };
        };
        responses: {
            /** @description The new identity. */
            201: {
                headers: {
                    /** @description The cleared cookie of the ceremony. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Identity"];
                };
            };
            /** @description The answer is not valid, or the ceremony is missing, over, used or not this session's (`passkey_invalid`). */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The passkey belongs to an account already (`identity_in_use`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listConnectProviders: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The providers. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectProviderList"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    startConnect: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                provider: components["schemas"]["ConnectProvider"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the provider. */
            302: {
                headers: {
                    /** @description The address of the provider. */
                    Location?: string;
                    /** @description The cookie `__Host-calbridge_connect`, with `Max-Age=600`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The server has no client for this provider. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    finishConnect: {
        parameters: {
            query?: {
                /** @description The authorization code of the provider. */
                code?: string;
                /** @description The `state` of the start. */
                state?: string;
                /** @description The error code the provider sends when the person refuses. */
                error?: string;
            };
            header?: never;
            path: {
                provider: components["schemas"]["ConnectProvider"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Go to the app, with a result. */
            302: {
                headers: {
                    /** @description `<app>/calendars?connected=<provider>` on success, `<app>/calendars?connect_error=<code>` on failure. */
                    Location?: string;
                    /** @description The cleared cookie `__Host-calbridge_connect`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The server has no client for this provider. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many requests from this address. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listGrants: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The grants. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GrantList"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    createICloudGrant: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The Apple ID, the app-specific password and, optionally, how often to read. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ICloudCredentials"];
            };
        };
        responses: {
            /** @description The grant with its calendars. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Grant"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description iCloud refuses the Apple ID or the password (`icloud_credential_rejected`). */
            422: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many credential checks for this account. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description iCloud is not available (`provider_unavailable`). */
            502: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    replaceICloudCredential: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the grant. */
                grant_id: components["parameters"]["GrantId"];
            };
            cookie?: never;
        };
        /** @description The Apple ID and the new app-specific password. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ICloudCredentials"];
            };
        };
        responses: {
            /** @description The grant with its calendars. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Grant"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no iCloud grant with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The credential belongs to another iCloud account (`icloud_account_mismatch`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description iCloud refuses the Apple ID or the password (`icloud_credential_rejected`). */
            422: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description Too many credential checks for this account. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description iCloud is not available (`provider_unavailable`). */
            502: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    deleteGrant: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the grant. */
                grant_id: components["parameters"]["GrantId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The grant is removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no grant with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description A connection uses a calendar of the grant. The code is `grant_in_use`. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    updateGrant: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the grant. */
                grant_id: components["parameters"]["GrantId"];
            };
            cookie?: never;
        };
        /** @description The new read interval. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["GrantUpdate"];
            };
        };
        responses: {
            /** @description The grant with its calendars. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Grant"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no grant with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    updateGrantCalendar: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the grant. */
                grant_id: components["parameters"]["GrantId"];
                /** @description The ID of the calendar. */
                calendar_id: string;
            };
            cookie?: never;
        };
        /** @description The new value. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["GrantCalendarUpdate"];
            };
        };
        responses: {
            /** @description The grant with its calendars. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Grant"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no such calendar in a grant of the organization. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description A connection uses the calendar (`calendar_in_use`) or the provider no longer lists it (`calendar_gone`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listAuditEntries: {
        parameters: {
            query?: {
                /** @description How many entries a page holds. */
                limit?: number;
                /** @description The `next_cursor` of the page before. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of audit entries. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AuditEntryPage"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listShares: {
        parameters: {
            query?: {
                /** @description How many shares a page holds. */
                limit?: number;
                /** @description The `next_cursor` of the page before. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of shares. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SharePage"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    createShare: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The address, level and optional tracked source calendar of the offer. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateShareRequest"];
            };
        };
        responses: {
            /** @description The share, in the state `proposed`. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Share"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The source calendar is unavailable. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The provider no longer lists the source (`calendar_gone`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description A limit of sharing is reached. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    acceptShare: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description The token of the share link. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["AcceptShareRequest"];
            };
        };
        responses: {
            /** @description The share, in the state `accepted`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Share"];
                };
            };
            /** @description The token is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The client tried too many tokens, or a limit of sharing is reached. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    updateShare: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the share. */
                id: components["parameters"]["ShareId"];
            };
            cookie?: never;
        };
        /** @description The tracked source calendar, the new level or both. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["UpdateShareRequest"];
            };
        };
        responses: {
            /** @description The share after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Share"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The share does not exist for the account. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The share is ended, the offer expired or the source was already set. A source the provider no longer lists gives `calendar_gone`. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    endShare: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the share. */
                id: components["parameters"]["ShareId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The share is ended. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The share does not exist for the account. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    hideShare: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the share. */
                id: components["parameters"]["ShareId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The entry is hidden. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The share does not exist for the account. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The share is open or its copies are still being removed (invalid_state). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    hideEndedShares: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Eligible entries are hidden. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description There is no valid session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listConnections: {
        parameters: {
            query?: {
                /** @description How many connections a page holds. */
                limit?: number;
                /** @description The `next_cursor` of the page before. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of connections. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectionPage"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    createConnection: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description Two local calendars with settings, or a received share ID and a writable target. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ConnectionCreate"];
            };
        };
        responses: {
            /** @description The connection. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectionDetail"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The share does not exist for this receiver. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The target cannot be written, the share is unavailable or the direction is taken. A calendar the provider no longer lists gives `calendar_gone`. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The limit of connections is reached (`connection_limit_reached`). */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    getConnection: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the connection. */
                connection_id: components["parameters"]["ConnectionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The connection. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectionDetail"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no connection with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    deleteConnection: {
        parameters: {
            query: {
                /**
                 * @description Whether the copies are removed or kept.
                 * @example remove
                 */
                copies: "remove" | "keep";
            };
            header?: never;
            path: {
                /** @description The ID of the connection. */
                connection_id: components["parameters"]["ConnectionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The connection is ending. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no connection with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    updateConnection: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the connection. */
                connection_id: components["parameters"]["ConnectionId"];
            };
            cookie?: never;
        };
        /** @description The changes. */
        requestBody: {
            content: {
                "application/json": components["schemas"]["ConnectionUpdate"];
            };
        };
        responses: {
            /** @description The connection after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectionDetail"];
                };
            };
            /** @description The request is not valid. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no connection with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The connection is ending (`invalid_state`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    pauseConnection: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the connection. */
                connection_id: components["parameters"]["ConnectionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The connection, in the state `paused`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectionDetail"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no connection with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The connection is ending (`invalid_state`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    resumeConnection: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The ID of the connection. */
                connection_id: components["parameters"]["ConnectionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The connection, in the state `active`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ConnectionDetail"];
                };
            };
            /** @description There is no session. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description There is no connection with this ID. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The connection is ending (`invalid_state`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
}
