// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// markerExpand is the $expand value that asks Graph to return the marker
// properties along with an event. Without them a copy calbridge wrote reads
// as an event of the source calendar. The delta function on a calendar view
// supports no $expand, so the properties are read from the single event, see
// readMarker.
const markerExpand = "singleValueExtendedProperties($filter=id eq '" + markerEdgeID + "' or id eq '" + markerSourceID + "')"

// preferRead is the Prefer header of every event read and write. It asks for
// times in UTC, so an answer never depends on the mailbox's own zone, and for
// a plain text body. The zone an event was created in comes back in
// originalStartTimeZone and originalEndTimeZone.
const preferRead = `outlook.timezone="UTC", outlook.body-content-type="text"`

// deltaPageSize is the page size a delta call asks for.
const deltaPageSize = 100

// A calendar view needs a window. These two match the engine's rolling
// window, which is the range of events it mirrors. The connector does not
// import the engine, so the numbers are repeated here.
const (
	pastWindow   = 30 * 24 * time.Hour
	futureWindow = 365 * 24 * time.Hour
	// windowRefresh is how little future a stored position may have left.
	// A delta link keeps the window it was created with, so once less than
	// this remains the position is dropped and an initial sync reads a
	// fresh window.
	windowRefresh = futureWindow / 2
)

// position is what a provider.SyncToken holds, serialised.
//
// Graph hands out two kinds of link in a delta run: a nextLink that
// continues the run and a deltaLink that marks its end. Both carry the
// window of the run's first call in their query, so the position is the link
// and the end of that window.
type position struct {
	// Link is the absolute link the next call follows.
	Link string `json:"l"`
	// WindowEnd is the end of the window the link was made for, in unix
	// seconds.
	WindowEnd int64 `json:"e"`
	// Run is set on a nextLink, which only continues the current run.
	Run bool `json:"r,omitempty"`
	// Initial is set for every page of a run that began with no position. An
	// initial sync reports no deletion.
	Initial bool `json:"i,omitempty"`
}

func (p position) encode() provider.SyncToken {
	// A struct of a string, an integer and two booleans always marshals.
	raw, _ := json.Marshal(p)

	return provider.SyncToken{Value: base64.RawURLEncoding.EncodeToString(raw)}
}

// decodePosition reads a token this connector issued. Anything else is a
// token Graph would not honour either, which the contract answers with
// ErrSyncTokenInvalid so the engine starts again. The link is checked the
// way a response's link is, because the request that follows carries the
// bearer token.
func decodePosition(token provider.SyncToken) (position, request, error) {
	invalid := fmt.Errorf("microsoft sync token is not one this connector issued: %w", provider.ErrSyncTokenInvalid)

	raw, err := base64.RawURLEncoding.DecodeString(token.Value)
	if err != nil {
		return position{}, request{}, invalid
	}
	var p position
	if err := json.Unmarshal(raw, &p); err != nil || p.Link == "" {
		return position{}, request{}, invalid
	}
	req, err := followLink(p.Link)
	if err != nil {
		return position{}, request{}, invalid
	}

	return p, req, nil
}

// removal is the marker Graph puts on an event a delta run reports as gone.
type removal struct {
	Reason string `json:"reason"`
}

// deltaItem is one entry of a delta page: an event, or the id of one that is
// gone.
type deltaItem struct {
	gEvent
	Removed *removal `json:"@removed"`
}

type deltaPage struct {
	Value     []deltaItem `json:"value"`
	NextLink  string      `json:"@odata.nextLink"`
	DeltaLink string      `json:"@odata.deltaLink"`
}

// Changes reads one page of what changed in the calendar since token.
//
// The zero token starts an initial sync: a calendar view over the rolling
// window, read through the delta endpoint, which reports no deletion. Every
// page that has a nextLink is PageStateContinued, because the link only
// continues its run. The last page is PageStateComplete and its deltaLink is
// the position for the next run.
//
// A delta page carries no extended properties, so the marker of each event
// the page upserts is read with one GET of that event. A calendar view lists
// the occurrences and exceptions of a series as events of their own. Those,
// and the series master, are not read: the connector reports no native
// recurrence and no instance, so an occurrence without its master would
// break provider rule 8. An incremental run reports each as a deletion, which
// removes a copy of the event from before it became a series and is
// harmless for an id that was never mirrored. An initial sync skips them. A
// cancelled meeting and an event that left the window are deletions.
//
// Graph answers 410 for a delta link it no longer honours. That is
// ErrSyncTokenInvalid, as is a token this connector did not issue and one
// whose window has nearly run out.
func (c *Connector) Changes(ctx context.Context, cred provider.Credential, calendarID string, token provider.SyncToken) (provider.ChangePage, error) {
	mc, err := asCredential(cred)
	if err != nil {
		return provider.ChangePage{}, err
	}
	if calendarID == "" {
		return provider.ChangePage{}, fmt.Errorf("microsoft calendar id is empty: %w", provider.ErrUnknownCalendar)
	}

	var (
		from      position
		req       request
		windowEnd time.Time
	)
	if token.IsZero() {
		start := c.now().Add(-pastWindow)
		windowEnd = c.now().Add(futureWindow)
		req = initialDelta(calendarID, start, windowEnd)
		from = position{WindowEnd: windowEnd.Unix(), Initial: true}
	} else {
		if from, req, err = decodePosition(token); err != nil {
			return provider.ChangePage{}, err
		}
		windowEnd = time.Unix(from.WindowEnd, 0)
		if !from.Run && c.now().Add(windowRefresh).After(windowEnd) {
			return provider.ChangePage{}, fmt.Errorf("microsoft delta window has nearly ended: %w", provider.ErrSyncTokenInvalid)
		}
	}
	req.prefer = preferRead + ", odata.maxpagesize=" + strconv.Itoa(deltaPageSize)

	var page deltaPage
	err = c.do(ctx, mc, req, &page)
	switch {
	case errors.Is(err, ErrGone) && !token.IsZero():
		return provider.ChangePage{}, fmt.Errorf("microsoft no longer honours the delta link: %w", provider.ErrSyncTokenInvalid)
	case errors.Is(err, ErrNotFound):
		return provider.ChangePage{}, fmt.Errorf("read microsoft changes: %w", errors.Join(provider.ErrUnknownCalendar, err))
	case err != nil:
		return provider.ChangePage{}, fmt.Errorf("read microsoft changes: %w", err)
	}

	changes, err := c.pageChanges(ctx, mc, calendarID, page.Value, from.Initial)
	if err != nil {
		return provider.ChangePage{}, err
	}

	switch {
	case page.NextLink != "":
		if _, err := followLink(page.NextLink); err != nil {
			return provider.ChangePage{}, fmt.Errorf("read microsoft changes: %w", err)
		}

		return provider.ChangePage{
			Changes: changes,
			Token:   position{Link: page.NextLink, WindowEnd: windowEnd.Unix(), Run: true, Initial: from.Initial}.encode(),
			State:   provider.PageStateContinued,
		}, nil
	case page.DeltaLink != "":
		if _, err := followLink(page.DeltaLink); err != nil {
			return provider.ChangePage{}, fmt.Errorf("read microsoft changes: %w", err)
		}

		return provider.ChangePage{
			Changes: changes,
			Token:   position{Link: page.DeltaLink, WindowEnd: windowEnd.Unix()}.encode(),
			State:   provider.PageStateComplete,
		}, nil
	default:
		return provider.ChangePage{}, fmt.Errorf("microsoft delta page has neither a next link nor a delta link: %w", ErrServer)
	}
}

// initialDelta builds the first call of a delta run over the window.
func initialDelta(calendarID string, start, end time.Time) request {
	q := url.Values{}
	q.Set("startDateTime", start.UTC().Format(time.RFC3339))
	q.Set("endDateTime", end.UTC().Format(time.RFC3339))

	return request{
		method: http.MethodGet,
		path:   "/me/calendars/" + segment(calendarID) + "/calendarView/delta",
		query:  q,
	}
}

// readMarker reads the marker properties of one event. A delta page carries
// none. Graph's single event read takes $expand, which the delta function
// does not. The shape of this call is taken from the Graph documentation of
// extended properties and has not been run against a tenant.
func (c *Connector) readMarker(ctx context.Context, mc Credential, calendarID, eventID string) ([]gProperty, error) {
	var stored gEvent
	err := c.do(ctx, mc, request{
		method: http.MethodGet,
		path:   eventsPath(calendarID) + "/" + segment(eventID),
		query:  url.Values{"$expand": []string{markerExpand}},
		prefer: preferRead,
	}, &stored)
	if err != nil {
		return nil, err
	}

	return stored.Extended, nil
}

// pageChanges maps one page of a delta run onto changes. An initial sync
// reports no deletion, so a removed, cancelled or series event is left out
// there.
//
// The marker of each upserted event is read on its own, see readMarker. An
// event that is gone by then is skipped: the next delta run reports it as
// removed.
func (c *Connector) pageChanges(ctx context.Context, mc Credential, calendarID string, items []deltaItem, initial bool) ([]provider.Change, error) {
	changes := make([]provider.Change, 0, len(items))

	for _, item := range items {
		if item.ID == "" {
			return nil, fmt.Errorf("microsoft event has no id: %w", ErrServer)
		}
		id := provider.EventIDOf(item.ID)

		if item.Removed != nil || item.IsCancelled || item.inSeries() {
			if !initial {
				changes = append(changes, provider.Change{Kind: provider.ChangeKindDelete, EventID: id})
			}

			continue
		}

		extended, err := c.readMarker(ctx, mc, calendarID, item.ID)
		switch {
		case errors.Is(err, ErrNotFound), errors.Is(err, ErrGone):
			continue
		case err != nil:
			return nil, fmt.Errorf("read marker of microsoft event: %w", err)
		}
		item.Extended = extended

		event, err := item.toEvent()
		if err != nil {
			return nil, fmt.Errorf("microsoft event: %w", err)
		}
		changes = append(changes, provider.Change{Kind: provider.ChangeKindUpsert, EventID: id, Event: event})
	}

	return changes, nil
}
