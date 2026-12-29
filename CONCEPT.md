# Calbridge

## Purpose

Calbridge keeps one-way copies of events in sync across Microsoft 365, Google and iCloud. You choose which fields the target calendar shows.

## Users

People with separate work and personal calendars can block time in one when they have an event in the other. Someone who shares a calendar can show when they are busy without sharing meeting titles.

## What it does

A connection links one source calendar to one target calendar. Calbridge creates and updates copies in the target. For a shared source, the person sharing sets the detail level and the recipient chooses a writable target.

## What it does not do

Edits to a copy never travel back to the source. Calbridge skips copies when reading events for another connection. A copy carries no attendees, reminders or attachments.

## Basics

- The [sync model](decisions/0014-sync-model.md) sets the direction of each connection.
- The [copy writer](decisions/0006-copy-writer.md) marks each copy so Calbridge can recognize it.
- The [detail level](decisions/0007-detail-levels-and-rules.md) limits what reaches the target. Busy shows the time, the all-day status and the fixed title “Busy”. Title uses the event title instead. Details also includes the location and description. A private event can appear only as Busy.
