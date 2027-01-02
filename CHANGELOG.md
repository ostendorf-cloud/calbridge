# Changelog

## [v0.9.1](https://github.com/ostendorf-cloud/calbridge/compare/v0.9.0...v0.9.1) (2027-01-02)

### Bug Fixes

- request account deletion without a password ([#111](https://github.com/ostendorf-cloud/calbridge/pull/111))
- **signin:** log the result of an account deletion as JSON ([#110](https://github.com/ostendorf-cloud/calbridge/pull/110))
- **share:** handle account deletion during offer mail ([#108](https://github.com/ostendorf-cloud/calbridge/pull/108))

## [v0.9.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.8.1...v0.9.0) (2027-01-02)

### Features

- **app:** show calendars, connections and shares as tiles ([#104](https://github.com/ostendorf-cloud/calbridge/pull/104))

### Bug Fixes

- **app:** name who accepted a share and its calendar before ending it ([#106](https://github.com/ostendorf-cloud/calbridge/pull/106))

## [v0.8.1](https://github.com/ostendorf-cloud/calbridge/compare/v0.8.0...v0.8.1) (2027-01-02)

### Bug Fixes

- **app:** keep the keyboard focus when a create fails ([#103](https://github.com/ostendorf-cloud/calbridge/pull/103))
- **app:** keep the keyboard focus on the connections page and on retry ([#102](https://github.com/ostendorf-cloud/calbridge/pull/102))
- **share:** tell the sender when an offer email cannot be sent ([#101](https://github.com/ostendorf-cloud/calbridge/pull/101))
- **app:** repair calendar offers, email links and keyboard focus ([#99](https://github.com/ostendorf-cloud/calbridge/pull/99))

## [v0.8.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.7.0...v0.8.0) (2027-01-02)

### Features

- **share:** render bilingual calendar offers with the shared email layout ([#90](https://github.com/ostendorf-cloud/calbridge/pull/90))
- **app:** separate account controls and center page frames ([#97](https://github.com/ostendorf-cloud/calbridge/pull/97))

### Bug Fixes

- **deps:** update ostendorf-cloud/ui to 0.21.0 ([#98](https://github.com/ostendorf-cloud/calbridge/pull/98))
- **landing:** show the note on consumer dispute resolution ([#96](https://github.com/ostendorf-cloud/calbridge/pull/96))
- **app:** restore the server interval on calendar accounts ([#95](https://github.com/ostendorf-cloud/calbridge/pull/95))
- **app:** show email sign-in confirmation in the link language ([#92](https://github.com/ostendorf-cloud/calbridge/pull/92))

## [v0.7.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.6.0...v0.7.0) (2026-12-30)

### Breaking Changes

- **accounts:** use shared sign-in and account management ([#81](https://github.com/ostendorf-cloud/calbridge/pull/81))

### Features

- **app:** unify settings and add self-service account deletion ([#88](https://github.com/ostendorf-cloud/calbridge/pull/88))
- **app:** adopt shared sign-in and page frames ([#89](https://github.com/ostendorf-cloud/calbridge/pull/89))
- **calendars:** remove calendars deleted at the provider ([#71](https://github.com/ostendorf-cloud/calbridge/pull/71))
- **sharing:** let people clear ended shares from Calendars ([#69](https://github.com/ostendorf-cloud/calbridge/pull/69))
- guide people through the calendar permissions ([#68](https://github.com/ostendorf-cloud/calbridge/pull/68))
- **mail:** show a sender name in every mail ([#67](https://github.com/ostendorf-cloud/calbridge/pull/67))

### Bug Fixes

- **app:** keep calendar reconnects in the app and wrap long names ([#91](https://github.com/ostendorf-cloud/calbridge/pull/91))
- **deps:** update vue-router to v5.7.7 ([#83](https://github.com/ostendorf-cloud/calbridge/pull/83))
- **deps:** update @pinia/colada to v2.0.4 ([#82](https://github.com/ostendorf-cloud/calbridge/pull/82))
- **deps:** update minor and patch updates ([#76](https://github.com/ostendorf-cloud/calbridge/pull/76))
- **deps:** update emersion/go-ical to a50ced6 ([#75](https://github.com/ostendorf-cloud/calbridge/pull/75))
- read Compose Postgres, omit sqlc version, use Renovate preset ([#77](https://github.com/ostendorf-cloud/calbridge/pull/77))
- **icloud:** reject unreachable recurrence positions ([#70](https://github.com/ostendorf-cloud/calbridge/pull/70))
- **docs:** keep navigation in the selected language after switching ([#66](https://github.com/ostendorf-cloud/calbridge/pull/66))
- standardize the Calbridge display name and guard landing copy ([#64](https://github.com/ostendorf-cloud/calbridge/pull/64))

## [v0.6.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.5.0...v0.6.0) (2026-12-28)

### Breaking Changes

- **sharing:** use shared calendars as connection sources ([#62](https://github.com/ostendorf-cloud/calbridge/pull/62))

## [v0.5.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.4.0...v0.5.0) (2026-12-28)

### Features

- **auth:** support operator-configured OpenID Connect sign-in ([#61](https://github.com/ostendorf-cloud/calbridge/pull/61))
- **theme:** give calbridge a lime palette and calendar mark ([#60](https://github.com/ostendorf-cloud/calbridge/pull/60))
- **web:** show the running version beside legal links ([#56](https://github.com/ostendorf-cloud/calbridge/pull/56))

### Bug Fixes

- **icloud:** bound sub-daily recurrence searches by the read window ([#59](https://github.com/ostendorf-cloud/calbridge/pull/59))
- **icloud:** deduplicate recurrence set positions ([#58](https://github.com/ostendorf-cloud/calbridge/pull/58))

## [v0.4.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.3.1...v0.4.0) (2026-12-28)

### Features

- **theme:** share a terracotta palette across all three sites ([#55](https://github.com/ostendorf-cloud/calbridge/pull/55))

### Bug Fixes

- **icloud:** limit buffered starts per recurrence period ([#54](https://github.com/ostendorf-cloud/calbridge/pull/54))
- **icloud:** skip sub-daily rules with impossible dates ([#53](https://github.com/ostendorf-cloud/calbridge/pull/53))
- **icloud:** bound recurrence clock combinations ([#51](https://github.com/ostendorf-cloud/calbridge/pull/51))

## [v0.3.1](https://github.com/ostendorf-cloud/calbridge/compare/v0.3.0...v0.3.1) (2026-12-27)

### Bug Fixes

- **icloud:** skip unreachable subdaily recurrences ([#50](https://github.com/ostendorf-cloud/calbridge/pull/50))
- **icloud:** recover from recurrence expansion panics ([#48](https://github.com/ostendorf-cloud/calbridge/pull/48))

## [v0.3.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.2.0...v0.3.0) (2026-12-27)

### Features

- **connections:** create, change, pause and delete connections ([#46](https://github.com/ostendorf-cloud/calbridge/pull/46))
- **landing:** name the database backup copies at Hetzner ([#44](https://github.com/ostendorf-cloud/calbridge/pull/44))

## [v0.2.0](https://github.com/ostendorf-cloud/calbridge/compare/v0.1.0...v0.2.0) (2026-12-27)

### Features

- **chart:** add the Helm chart and publish it with the app image ([#43](https://github.com/ostendorf-cloud/calbridge/pull/43))
- take the shared parts of ui and add own legal pages ([#42](https://github.com/ostendorf-cloud/calbridge/pull/42))

### Bug Fixes

- give the app component tests their own build directory ([#41](https://github.com/ostendorf-cloud/calbridge/pull/41))
- say what works today on the landing page, docs and README ([#40](https://github.com/ostendorf-cloud/calbridge/pull/40))
- write the German texts again, from the facts ([#39](https://github.com/ostendorf-cloud/calbridge/pull/39))
- **ci:** stop the signature check and release on an unclear lookup ([#38](https://github.com/ostendorf-cloud/calbridge/pull/38))
- **db:** apply new migrations that have a lower version ([#36](https://github.com/ostendorf-cloud/calbridge/pull/36))

## v0.1.0 (2026-12-23)

### Features

- **app:** show configured sign-in providers and link them ([#35](https://github.com/ostendorf-cloud/calbridge/pull/35))
- **auth:** sign in with Apple ([#34](https://github.com/ostendorf-cloud/calbridge/pull/34))
- **push:** add Microsoft 365 change notifications ([#33](https://github.com/ostendorf-cloud/calbridge/pull/33))
- sign in with a passkey and link passkeys to an account ([#32](https://github.com/ostendorf-cloud/calbridge/pull/32))
- **app:** list the audit entries of sharing ([#28](https://github.com/ostendorf-cloud/calbridge/pull/28))
- **app:** connect iCloud and the reconnect state ([#26](https://github.com/ostendorf-cloud/calbridge/pull/26))
- **landing:** add a real screenshot of the connections view to the hero ([#27](https://github.com/ostendorf-cloud/calbridge/pull/27))
- **account:** remove copies and revoke tokens before account deletion ([#25](https://github.com/ostendorf-cloud/calbridge/pull/25))
- **microsoft-stub:** add a Microsoft 365 stub for local runs and e2e tests ([#24](https://github.com/ostendorf-cloud/calbridge/pull/24))
- **grants:** rate limit credential checks for each account ([#22](https://github.com/ostendorf-cloud/calbridge/pull/22))
- **account:** delete an account and export its data ([#17](https://github.com/ostendorf-cloud/calbridge/pull/17))
- **app:** show calendars and connections as a graph and a list ([#20](https://github.com/ostendorf-cloud/calbridge/pull/20))
- **syncengine:** make grants without the write scope read-only ([#21](https://github.com/ostendorf-cloud/calbridge/pull/21))
- connect Microsoft 365 calendars on the calendars page ([#19](https://github.com/ostendorf-cloud/calbridge/pull/19))
- **push:** Google push notifications (watch channels) on top of polling ([#18](https://github.com/ostendorf-cloud/calbridge/pull/18))
- **app:** add the Nuxt web app, a Google stub and e2e tests ([#15](https://github.com/ostendorf-cloud/calbridge/pull/15))
- **icloud:** add an iCloud calendar connector over CalDAV ([#13](https://github.com/ostendorf-cloud/calbridge/pull/13))
- **projection:** detail levels and per-event rules ([#16](https://github.com/ostendorf-cloud/calbridge/pull/16))
- run the sync engine in serve ([#14](https://github.com/ostendorf-cloud/calbridge/pull/14))
- **connector:** ask for write scopes, read-only grants by scope ([#12](https://github.com/ostendorf-cloud/calbridge/pull/12))
- **syncengine:** write copies into target calendars ([#11](https://github.com/ostendorf-cloud/calbridge/pull/11))
- **signin:** link identities and sign in with Microsoft ([#10](https://github.com/ostendorf-cloud/calbridge/pull/10))
- read-only Google calendar grant, credential encryption and sync poller ([#8](https://github.com/ostendorf-cloud/calbridge/pull/8))
- **db:** add row-level security with a restricted API role ([#7](https://github.com/ostendorf-cloud/calbridge/pull/7))
- sign in with Google, sessions and the account of the session ([#6](https://github.com/ostendorf-cloud/calbridge/pull/6))
- add the landing page and the documentation site ([#5](https://github.com/ostendorf-cloud/calbridge/pull/5))
- **share:** add sharing between accounts (service layer) ([#4](https://github.com/ostendorf-cloud/calbridge/pull/4))
- **microsoft:** add the Microsoft 365 calendar connector ([#3](https://github.com/ostendorf-cloud/calbridge/pull/3))
- add the API skeleton, accounts and invitations ([#1](https://github.com/ostendorf-cloud/calbridge/pull/1))

### Bug Fixes

- **app:** keep the edge labels of the connections graph apart ([#31](https://github.com/ostendorf-cloud/calbridge/pull/31))
- **app:** keep the connection labels above the curves of the graph ([#30](https://github.com/ostendorf-cloud/calbridge/pull/30))
