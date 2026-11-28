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
// deletion, except a cancelled occurrence of a series. Every page but the
// last is PageStateContinued, because a Google page token only continues the
// run it came from. The last one is PageStateComplete, and its token is the
// nextSyncToken for the next run.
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

	changes := make([]provider.Change, 0, len(page.Items))
	for _, item := range page.Items {
		change, ok, err := item.toChange(initial)
		if err != nil {
			return provider.ChangePage{}, err
		}
		if ok {
			changes = append(changes, change)
		}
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

// toChange maps one listed event onto a change. ok is false for an event
// that is not reported: a cancelled one in an initial sync that belongs to
// no series.
//
// A cancelled event, which is how Google reports a deletion in an
// incremental sync, carries little more than its id, so it is read before
// anything else is.
//
// A cancelled occurrence of a series is the exception in an initial sync.
// The master's recurrence lines do not record it, so dropping it would let
// the series be mirrored with the occurrence the user deleted. It names its
// series in recurringEventId or originalStartTime, and is reported as a
// deletion.
func (g gEvent) toChange(initial bool) (provider.Change, bool, error) {
	if g.ID == "" {
		return provider.Change{}, false, fmt.Errorf("google event has no id: %w", ErrServer)
	}
	id := provider.EventIDOf(g.ID)

	if g.Status == statusCancelled {
		if initial && g.RecurringEventID == "" && g.OriginalStartTime == nil {
			return provider.Change{}, false, nil
		}

		return provider.Change{Kind: provider.ChangeKindDelete, EventID: id}, true, nil
	}

	event, err := g.toEvent()
	if err != nil {
		return provider.Change{}, false, fmt.Errorf("google event: %w", err)
	}

	return provider.Change{Kind: provider.ChangeKindUpsert, EventID: id, Event: event}, true, nil
}
