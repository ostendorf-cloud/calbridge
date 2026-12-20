// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// windowStep is how far the window start may fall behind before a full pass starts
// with a fresh window. The delta link of the old window is dropped then.
const windowStep = 7 * 24 * time.Hour

const deltaPreferences = `outlook.timezone="UTC", odata.maxpagesize=100, outlook.body-content-type="text"`

type graphTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

type graphEvent struct {
	ID                    string    `json:"id"`
	SeriesMasterID        string    `json:"seriesMasterId"`
	Removed               *struct{} `json:"@removed"`
	Subject               string    `json:"subject"`
	IsAllDay              bool      `json:"isAllDay"`
	IsCanceled            bool      `json:"isCancelled"` // spelling-ok: the name of the Graph field
	Sensitivity           string    `json:"sensitivity"`
	ShowAs                string    `json:"showAs"`
	Start                 graphTime `json:"start"`
	End                   graphTime `json:"end"`
	OriginalStartTimeZone string    `json:"originalStartTimeZone"`
	Location              struct {
		DisplayName string `json:"displayName"`
	} `json:"location"`
	Body struct {
		Content string `json:"content"`
	} `json:"body"`
}

type deltaPage struct {
	Value     []graphEvent `json:"value"`
	NextLink  string       `json:"@odata.nextLink"`
	DeltaLink string       `json:"@odata.deltaLink"`
}

// Changes reads what changed in a calendar since the cursor. Without a cursor, with a
// window that fell a week behind, or with a cursor Graph no longer knows, it reads
// the whole window and sets Full.
func (p *Provider) Changes(ctx context.Context, cred connector.Credential, calendarID string, cursor *connector.Cursor, now time.Time) (connector.Changes, error) {
	fresh := connector.WindowAt(now)
	window, token, full := fresh, "", true
	if cursor != nil && cursor.Token != "" && fresh.Start.Sub(cursor.Window.Start) <= windowStep {
		window, token, full = cursor.Window, cursor.Token, false
	}

	start := p.fullURL(calendarID, window)
	if token != "" {
		start = token
	}
	pass, err := p.pass(ctx, cred, start, window, full)
	var ae *apiError
	if errors.As(err, &ae) && ae.gone() && !full {
		// Graph dropped the delta state: read everything again, the same window.
		full = true
		pass, err = p.pass(ctx, cred, p.fullURL(calendarID, window), window, full)
	}
	if err != nil {
		return connector.Changes{}, toError(err)
	}
	events, gone, err := p.readMarkers(ctx, cred, calendarID, pass.events)
	if err != nil {
		return connector.Changes{}, err
	}
	return connector.Changes{
		Events:  events,
		Removed: append(pass.removed, gone...),
		Full:    full,
		Next:    connector.Cursor{Window: window, Token: pass.deltaLink},
	}, nil
}

func (p *Provider) fullURL(calendarID string, w connector.Window) string {
	q := url.Values{
		"startDateTime": {w.Start.UTC().Format(time.RFC3339)},
		"endDateTime":   {w.End.UTC().Format(time.RFC3339)},
	}
	return p.graph("/me/calendars/"+url.PathEscape(calendarID)+"/calendarView/delta") + "?" + q.Encode()
}

type passResult struct {
	events    []connector.Event
	removed   []string
	deltaLink string
}

// pass follows the pages from start to the delta link.
func (p *Provider) pass(ctx context.Context, cred connector.Credential, start string, w connector.Window, full bool) (passResult, error) {
	var res passResult
	header := http.Header{"Prefer": {deltaPreferences}}
	next := start
	for next != "" {
		if !p.sameHost(next) {
			return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		var page deltaPage
		if err := p.getJSON(ctx, cred.AccessToken.Reveal(), next, header, &page); err != nil {
			return passResult{}, err
		}
		for _, item := range page.Value {
			if item.ID == "" {
				return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			if item.Removed != nil {
				res.removed = append(res.removed, item.ID)
				continue
			}
			ev, err := convert(item)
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
		switch {
		case page.NextLink != "":
			next = page.NextLink
		case page.DeltaLink != "":
			res.deltaLink = page.DeltaLink
			next = ""
		default:
			return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
		}
	}
	if !p.sameHost(res.deltaLink) {
		return passResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return res, nil
}

func convert(g graphEvent) (connector.Event, error) {
	start, err1 := parseTime(g.Start.DateTime)
	end, err2 := parseTime(g.End.DateTime)
	if err1 != nil || err2 != nil {
		return connector.Event{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	zone, _ := IANAZone(g.OriginalStartTimeZone)
	return connector.Event{
		ID:          g.ID,
		SeriesID:    g.SeriesMasterID,
		Start:       start,
		End:         end,
		AllDay:      g.IsAllDay,
		TimeZone:    zone,
		Busy:        busyOf(g.ShowAs),
		Private:     g.Sensitivity == "private" || g.Sensitivity == "confidential",
		Title:       g.Subject,
		Location:    g.Location.DisplayName,
		Description: g.Body.Content,
		Canceled:    g.IsCanceled,
	}, nil
}

func busyOf(showAs string) connector.Busy {
	switch showAs {
	case "free":
		return connector.BusyFree
	case "tentative":
		return connector.BusyTentative
	case "oof":
		return connector.BusyOOF
	default:
		// busy, workingElsewhere and unknown.
		return connector.BusyBusy
	}
}

// parseTime reads a Graph date time, which is UTC because of the Prefer header. It has
// no zone suffix and up to seven fraction digits.
func parseTime(s string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", time.RFC3339Nano} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errors.New("not a date time")
}
