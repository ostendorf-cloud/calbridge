---
status: accepted
date: 2027-01-02
---

# 0023 The shares page

## Context

Decision [0013](0013-web-app.md) put the calendar accounts and the shares on one page. Accounts, connections and shares now each open from a tile, and a person can share several calendars with the same person. Both lists on one page push the shares below the accounts.

## Options

- The calendars page keeps both lists.
- The shares get a page of their own.

## Decision

**The shares have their own page, `/<locale>/shares`.** It lists the shares you offered, the shares offered to you and the ended ones, and it offers a calendar to another person. The calendars page lists the calendar accounts only. This replaces the paragraph "The calendars page lists the connected calendar accounts and the shares" of 0013. Everything else in 0013 stays.

**Accepting a share ends on `/<locale>/shares`.** The link of a share and its path `/shares/accept` stay as they are.

**One tile holds the shares with one person.** Offers belong together when they go to the same address. The API gives the recipient only the name of the sender, so received shares belong together when the name is the same. Two people can have the same name. The tile therefore counts the calendars and does not say that one person sent them.

## Consequences

- `/shares` without a locale is not redirected. No link of the API leads there.
- The address of an open person is `?share=<id of one share>`. It holds no email address and no name.
