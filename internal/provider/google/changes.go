// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// eventsPageSize is how many events one events.list call asks for.
const eventsPageSize = 250

// position is what a provider.SyncToken holds, serialised. Google gives
// two kinds of token and the engine needs one, so this folds them:
//
//   - Sync is the nextSyncToken that marks a finished run. Alone, it is the
//     position the next run starts from.
//   - Page is a pageToken inside a run that has more pages. Sync then
//     repeats the token the run started with, because Google wants the
//     same parameters on every page of one run, and it is empty in an
//     initial sync.
type position struct {
	Sync string `json:"s,omitempty"`
	Page string `json:"p,omitempty"`
}

func (p position) encode() provider.SyncToken {
	// A struct of two strings always marshals, so the error is dropped.
	raw, _ := json.Marshal(p)

	return provider.SyncToken{Value: base64.RawURLEncoding.EncodeToString(raw)}
}

// decodePosition reads a token this connector issued. Anything else is a
// token Google would not honour either, which the contract answers with
// ErrSyncTokenInvalid so the engine starts again.
func decodePosition(token provider.SyncToken) (position, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token.Value)
	if err != nil {
		return position{}, fmt.Errorf("google sync token is not one this connector issued: %w", provider.ErrSyncTokenInvalid)
	}
	var p position
	if err := json.Unmarshal(raw, &p); err != nil || (p.Sync == "" && p.Page == "") {
		return position{}, fmt.Errorf("google sync token is not one this connector issued: %w", provider.ErrSyncTokenInvalid)
	}

	return p, nil
}

// eventsPage is one events.list answer.
type eventsPage struct {
	Items         []gEvent `json:"items"`
	NextPageToken string   `json:"nextPageToken"`
	NextSyncToken string   `json:"nextSyncToken"`
}

// Changes reads one page of what changed in the calendar since token.
//
// The zero token starts an initial sync: a full listing, with the events
// Google reports as cancelled left out, because an initial sync reports no
// deletion. A cancelled occurrence of a series is no deletion in either
// kind of sync: it is an EXDATE line on the master, see pageChanges. Every
// page but the last is PageStateContinued, because a Google page token only
// continues the run it came from. The last one is PageStateComplete, and
// its token is the nextSyncToken for the next run.
//
// Google answers 410 for a sync token it no longer honours. That is
// ErrSyncTokenInvalid, and so is any token this connector did not issue.
func (c *Connector) Changes(ctx context.Context, cred provider.Credential, calendarID string, token provider.SyncToken) (provider.ChangePage, error) {
	gc, err := asCredential(cred)
	if err != nil {
		return provider.ChangePage{}, err
	}

	var from position
	if !token.IsZero() {
		if from, err = decodePosition(token); err != nil {
			return provider.ChangePage{}, err
		}
	}
	// An initial sync has no sync token, on its first page and on every one
	// after it.
	initial := from.Sync == ""

	q := url.Values{}
	q.Set("maxResults", fmt.Sprint(eventsPageSize))
	if from.Sync != "" {
		q.Set("syncToken", from.Sync)
	}
	if from.Page != "" {
		q.Set("pageToken", from.Page)
	}

	var page eventsPage
	err = c.do(ctx, gc, request{method: http.MethodGet, path: eventsPath(calendarID), query: q}, &page)
	switch {
	case errors.Is(err, ErrGone) && !token.IsZero():
		return provider.ChangePage{}, fmt.Errorf("google no longer honours the sync token: %w", provider.ErrSyncTokenInvalid)
	case errors.Is(err, ErrNotFound):
		return provider.ChangePage{}, fmt.Errorf("read google changes: %w", errors.Join(provider.ErrUnknownCalendar, err))
	case err != nil:
		return provider.ChangePage{}, fmt.Errorf("read google changes: %w", err)
	}

	changes, err := c.pageChanges(ctx, gc, calendarID, page.Items, initial)
	if err != nil {
		return provider.ChangePage{}, err
	}

	switch {
	case page.NextPageToken != "":
		return provider.ChangePage{
			Changes: changes,
			Token:   position{Sync: from.Sync, Page: page.NextPageToken}.encode(),
			State:   provider.PageStateContinued,
		}, nil
	case page.NextSyncToken != "":
		return provider.ChangePage{
			Changes: changes,
			Token:   position{Sync: page.NextSyncToken}.encode(),
			State:   provider.PageStateComplete,
		}, nil
	default:
		return provider.ChangePage{}, fmt.Errorf("google events page has neither a page token nor a sync token: %w", ErrServer)
	}
}

// pageChanges maps one page of listed events onto changes.
//
// A cancelled event that belongs to no series is how Google reports a
// deletion in an incremental sync. It carries little more than its id, so
// it is read before anything else is. An initial sync reports no deletion,
// so there it is left out.
//
// A cancelled occurrence of a series is never a change of its own. Its id
// is an event of its own in the engine's id space, not an occurrence of the
// master, so a delete under it removes no copy and an initial sync may not
// report one. Google does not record it in the master's recurrence lines
// either, so it is carried on the master as an EXDATE line, the way a
// CalDAV master carries one.
//
// A series is resolved, and its master reported again with every cancelled
// occurrence it holds, when the page holds the master, a cancelled
// occurrence of it, or in an incremental sync any other occurrence of it.
// The master alone would lose the exclusions of the occurrences cancelled
// in an earlier page or run, and an occurrence cancelled alone would carry
// no master to put the exclusion on.
func (c *Connector) pageChanges(ctx context.Context, gc Credential, calendarID string, items []gEvent, initial bool) ([]provider.Change, error) {
	var (
		changes  = make([]provider.Change, 0, len(items))
		masters  = map[string]gEvent{}
		masterAt = map[string]int{}
		gone     = map[string]bool{}
		// touched holds the series the page names, with the original start
		// of every cancelled occurrence the page lists for it.
		touched = map[string][]*gTime{}
	)

	for _, item := range items {
		if item.ID == "" {
			return nil, fmt.Errorf("google event has no id: %w", ErrServer)
		}

		if item.Status == statusCancelled {
			switch {
			case item.RecurringEventID != "":
				touched[item.RecurringEventID] = append(touched[item.RecurringEventID], item.OriginalStartTime)
			case initial:
				gone[item.ID] = true
			default:
				gone[item.ID] = true
				changes = append(changes, provider.Change{Kind: provider.ChangeKindDelete, EventID: provider.EventIDOf(item.ID)})
			}

			continue
		}

		event, err := item.toEvent()
		if err != nil {
			return nil, fmt.Errorf("google event: %w", err)
		}
		switch {
		case item.RecurringEventID != "" && !initial:
			// An occurrence restored after it was cancelled arrives alone,
			// and the master's earlier EXDATE would keep it out.
			touched[item.RecurringEventID] = append(touched[item.RecurringEventID], nil)
		case item.RecurringEventID == "" && len(event.Recurrence.Rule) > 0:
			masters[item.ID] = item
			masterAt[item.ID] = len(changes)
		}
		changes = append(changes, provider.Change{Kind: provider.ChangeKindUpsert, EventID: event.ID, Event: event})
	}

	series := make([]string, 0, len(masters)+len(touched))
	for id := range masters {
		series = append(series, id)
	}
	for id := range touched {
		if _, inPage := masters[id]; !inPage {
			series = append(series, id)
		}
	}
	slices.Sort(series)

	for _, id := range series {
		if gone[id] {
			continue
		}

		master, inPage := masters[id]
		if !inPage {
			read, ok, err := c.readMaster(ctx, gc, calendarID, id)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			master = read
		}

		lines, err := c.exclusions(ctx, gc, calendarID, master, touched[id])
		if err != nil {
			return nil, err
		}

		if inPage {
			at := masterAt[id]
			changes[at].Event.Recurrence.Rule = withLines(changes[at].Event.Recurrence.Rule, lines)

			continue
		}
		event, err := master.toEvent()
		if err != nil {
			return nil, fmt.Errorf("google event: %w", err)
		}
		event.Recurrence.Rule = withLines(event.Recurrence.Rule, lines)
		changes = append(changes, provider.Change{Kind: provider.ChangeKindUpsert, EventID: event.ID, Event: event})
	}

	return changes, nil
}

// readMaster reads the master of a series the page named only through an
// occurrence. ok is false where there is no repeating master to report: it
// is gone or cancelled, and the deletion arrives as a change of its own.
func (c *Connector) readMaster(ctx context.Context, gc Credential, calendarID, masterID string) (gEvent, bool, error) {
	var master gEvent
	err := c.do(ctx, gc, request{method: http.MethodGet, path: eventsPath(calendarID) + "/" + segment(masterID)}, &master)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrGone):
		return gEvent{}, false, nil
	case err != nil:
		return gEvent{}, false, fmt.Errorf("read google series master: %w", err)
	}
	if master.Status == statusCancelled || len(master.Recurrence) == 0 {
		return gEvent{}, false, nil
	}

	return master, true, nil
}

// exclusions returns the EXDATE lines for every cancelled occurrence of the
// series: the ones the page listed, and the ones Google holds. The series is
// asked for by its iCalUID, which every occurrence shares with its master,
// with showDeleted and no singleEvents, the one form of events.list that
// still lists a cancelled occurrence.
func (c *Connector) exclusions(ctx context.Context, gc Credential, calendarID string, master gEvent, listed []*gTime) ([]string, error) {
	cancelled := listed
	if master.ICalUID != "" {
		held, err := c.cancelledOccurrences(ctx, gc, calendarID, master)
		if err != nil {
			return nil, err
		}
		cancelled = append(cancelled, held...)
	}

	var lines []string
	for _, original := range cancelled {
		if original == nil {
			continue
		}
		line, err := exdateLine(original)
		if err != nil {
			return nil, fmt.Errorf("original start of a cancelled occurrence: %w", err)
		}
		lines = append(lines, line)
	}
	slices.Sort(lines)

	return slices.Compact(lines), nil
}

// cancelledOccurrences lists the original starts of the series' cancelled
// occurrences.
func (c *Connector) cancelledOccurrences(ctx context.Context, gc Credential, calendarID string, master gEvent) ([]*gTime, error) {
	var out []*gTime

	pageToken := ""
	for range maxListPages {
		q := url.Values{}
		q.Set("iCalUID", master.ICalUID)
		q.Set("showDeleted", "true")
		q.Set("maxResults", fmt.Sprint(eventsPageSize))
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}

		var page eventsPage
		if err := c.do(ctx, gc, request{method: http.MethodGet, path: eventsPath(calendarID), query: q}, &page); err != nil {
			return nil, fmt.Errorf("read google series occurrences: %w", err)
		}
		for _, item := range page.Items {
			if item.Status == statusCancelled && item.RecurringEventID == master.ID && item.OriginalStartTime != nil {
				out = append(out, item.OriginalStartTime)
			}
		}

		if page.NextPageToken == "" {
			return out, nil
		}
		pageToken = page.NextPageToken
	}

	return nil, fmt.Errorf("google series has more than %d pages of occurrences: %w", maxListPages, ErrServer)
}

// maxListPages bounds the read of one series' occurrences, so a server
// handing out pages forever fails instead of running forever.
const maxListPages = 100

// exdateLine renders the original start of a cancelled occurrence as the
// EXDATE line the sync engine reads. It carries no parameter, because the
// engine reads a line with no TZID: a date is written as a date, and a
// date and time as the UTC instant it names, which the engine turns back
// into the series' own wall clock.
func exdateLine(original *gTime) (string, error) {
	at, err := parseTime(original)
	if err != nil {
		return "", err
	}
	if at.Kind == provider.TimeKindDate {
		return "EXDATE:" + at.Wall.Format("20060102"), nil
	}

	loc, err := time.LoadLocation(at.Zone)
	if err != nil {
		return "", fmt.Errorf("zone %q: %w", at.Zone, provider.ErrInvalidEvent)
	}
	w := at.Wall
	instant := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc)

	return "EXDATE:" + instant.UTC().Format("20060102T150405Z"), nil
}

// withLines adds the lines a rule does not hold yet.
func withLines(rule, lines []string) []string {
	for _, line := range lines {
		if !slices.Contains(rule, line) {
			rule = append(rule, line)
		}
	}

	return rule
}
