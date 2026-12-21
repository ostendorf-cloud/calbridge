// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// windowStep is how far the window start may fall behind before a full pass starts with a
// fresh window. The sync token of the old window is dropped then.
const windowStep = 7 * 24 * time.Hour

// statusCanceled is the status Google gives a deleted or canceled event.
const statusCanceled = "cancelled" // spelling-ok: the value of the Google field

const eventFields = "nextPageToken,nextSyncToken,timeZone," +
	"items(id,status,summary,description,location,start,end,transparency,visibility,recurringEventId,extendedProperties/private)"

type gTime struct {
	Date     string `json:"date"`
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

type gEvent struct {
	ID                 string `json:"id"`
	Status             string `json:"status"`
	Summary            string `json:"summary"`
	Description        string `json:"description"`
	Location           string `json:"location"`
	Start              gTime  `json:"start"`
	End                gTime  `json:"end"`
	Transparency       string `json:"transparency"`
	Visibility         string `json:"visibility"`
	RecurringEventID   string `json:"recurringEventId"`
	ExtendedProperties struct {
		Private map[string]string `json:"private"`
	} `json:"extendedProperties"`
}

// Changes reads what changed in a calendar since the cursor. Without a cursor, with a window
// that fell a week behind, or with a sync token Google no longer knows (410), it reads the
// whole window and sets Full.
//
// The first pass asks for the window with timeMin and timeMax. Google keeps those with the
// sync token, and forbids them on a later call, so an incremental pass sends the token and
// singleEvents only. Events outside the window of the cursor and canceled events are
// reported as removed.
func (p *Provider) Changes(ctx context.Context, cred connector.Credential, calendarID string, cursor *connector.Cursor, now time.Time) (connector.Changes, error) {
	fresh := connector.WindowAt(now)
	if cursor != nil && cursor.Token != "" && fresh.Start.Sub(cursor.Window.Start) <= windowStep {
		res, err := p.pass(ctx, cred, calendarID, incrementalQuery(cursor.Token), cursor.Window, false)
		var ae *apiError
		if err == nil {
			return res.changes(cursor.Window, false), nil
		}
		if !errors.As(err, &ae) || !ae.gone() {
			return connector.Changes{}, toError(err)
		}
		// Google dropped the sync token: read everything again.
	}
	res, err := p.pass(ctx, cred, calendarID, fullQuery(fresh), fresh, true)
	if err != nil {
		return connector.Changes{}, toError(err)
	}
	return res.changes(fresh, true), nil
}

func baseQuery() url.Values {
	return url.Values{
		"singleEvents": {"true"},
		"maxResults":   {"250"},
		"fields":       {eventFields},
	}
}

func fullQuery(w connector.Window) url.Values {
	q := baseQuery()
	q.Set("timeMin", w.Start.UTC().Format(time.RFC3339))
	q.Set("timeMax", w.End.UTC().Format(time.RFC3339))
	return q
}

func incrementalQuery(token string) url.Values {
	q := baseQuery()
	q.Set("syncToken", token)
	return q
}

type passResult struct {
	events    []connector.Event
	removed   []string
	syncToken string
}

func (r passResult) changes(w connector.Window, full bool) connector.Changes {
	return connector.Changes{
		Events:  r.events,
		Removed: r.removed,
		Full:    full,
		Next:    connector.Cursor{Window: w, Token: r.syncToken},
	}
}

// pass follows the pages to the sync token.
func (p *Provider) pass(ctx context.Context, cred connector.Credential, calendarID string, query url.Values, w connector.Window, full bool) (passResult, error) {
	var res passResult
	base := p.calendar("/calendars/" + url.PathEscape(calendarID) + "/events")
	for range maxPages {
		var page struct {
			Items         []gEvent `json:"items"`
			NextPageToken string   `json:"nextPageToken"`
			NextSyncToken string   `json:"nextSyncToken"`
			TimeZone      string   `json:"timeZone"`
		}
		if err := p.getJSON(ctx, cred.AccessToken.Reveal(), base+"?"+query.Encode(), &page); err != nil {
			return passResult{}, err
		}
		for _, item := range page.Items {
			if item.ID == "" {
				return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			if item.Status == statusCanceled {
				// A canceled event can come without a start. A full pass replaces everything, so
				// there is nothing to remove.
				if !full {
					res.removed = append(res.removed, item.ID)
				}
				continue
			}
			ev, err := convert(item, page.TimeZone)
			if err != nil {
				return passResult{}, err
			}
			if ev.End.Before(w.Start) || !ev.Start.Before(w.End) {
				// Outside the window. A later pass lets the caller forget it.
				if !full {
					res.removed = append(res.removed, ev.ID)
				}
				continue
			}
			res.events = append(res.events, ev)
		}
		if page.NextPageToken != "" {
			query.Set("pageToken", page.NextPageToken)
			continue
		}
		if page.NextSyncToken == "" {
			return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		res.syncToken = page.NextSyncToken
		return res, nil
	}
	return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
}

func convert(g gEvent, calendarZone string) (connector.Event, error) {
	start, allDay, err1 := parseTime(g.Start)
	end, _, err2 := parseTime(g.End)
	if err1 != nil || err2 != nil {
		return connector.Event{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	zone := ""
	if !allDay {
		// The event's own zone, else the zone of the calendar. An all-day event has none.
		zone = g.Start.TimeZone
		if zone == "" {
			zone = calendarZone
		}
	}
	busy := connector.BusyBusy
	if g.Transparency == "transparent" {
		busy = connector.BusyFree
	}
	return connector.Event{
		ID:          g.ID,
		SeriesID:    g.RecurringEventID,
		Start:       start,
		End:         end,
		AllDay:      allDay,
		TimeZone:    zone,
		Busy:        busy,
		Private:     g.Visibility == "private" || g.Visibility == "confidential",
		Title:       g.Summary,
		Location:    g.Location,
		Description: g.Description,
		Marker:      g.ExtendedProperties.Private[MarkerKey],
	}, nil
}

// parseTime reads a start or end: a date (all day, midnight UTC) or an RFC 3339 date time.
func parseTime(t gTime) (time.Time, bool, error) {
	switch {
	case t.DateTime != "":
		parsed, err := time.Parse(time.RFC3339Nano, t.DateTime)
		return parsed.UTC(), false, err
	case t.Date != "":
		parsed, err := time.ParseInLocation(time.DateOnly, t.Date, time.UTC)
		return parsed, true, err
	default:
		return time.Time{}, false, errors.New("no time")
	}
}
