// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"net/url"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const maxPages = 4000

type listEntry struct {
	Hidden          bool   `json:"hidden"`
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	SummaryOverride string `json:"summaryOverride"`
	BackgroundColor string `json:"backgroundColor"`
	AccessRole      string `json:"accessRole"`
	Primary         bool   `json:"primary"`
}

// Calendars lists the calendars of the account. The primary calendar comes first. A calendar
// that shares only free and busy times (freeBusyReader) is left out: its events cannot be read.
func (p *Provider) Calendars(ctx context.Context, cred connector.Credential) ([]connector.Calendar, error) {
	var out []connector.Calendar
	pageToken := ""
	for range maxPages {
		q := url.Values{
			"showHidden":    {"true"},
			"minAccessRole": {"reader"},
			"maxResults":    {"250"},
			"fields":        {"nextPageToken,items(id,summary,summaryOverride,backgroundColor,accessRole,hidden,primary)"},
		}
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		var page struct {
			Items         []listEntry `json:"items"`
			NextPageToken string      `json:"nextPageToken"`
		}
		if err := p.getJSON(ctx, cred.AccessToken.Reveal(), p.calendar("/users/me/calendarList")+"?"+q.Encode(), &page); err != nil {
			return nil, toError(err)
		}
		for _, e := range page.Items {
			if e.ID == "" {
				return nil, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			role, ok := roleOf(e.AccessRole)
			if !ok {
				continue
			}
			name := e.SummaryOverride
			if name == "" {
				name = e.Summary
			}
			cal := connector.Calendar{ID: e.ID, Name: name, Color: e.BackgroundColor, Hidden: e.Hidden, Role: role}
			if e.Primary {
				out = append([]connector.Calendar{cal}, out...)
				continue
			}
			out = append(out, cal)
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		pageToken = page.NextPageToken
	}
	return nil, &connector.Error{Code: connector.CodeInvalidResponse}
}

// roleOf maps the access role of Google. Google's owner is the one of the calendar, a writer
// can change events. freeBusyReader, and a role that is unknown, has no readable events.
func roleOf(accessRole string) (connector.Role, bool) {
	switch accessRole {
	case "owner":
		return connector.RoleOwner, true
	case "writer":
		return connector.RoleWriter, true
	case "reader":
		return connector.RoleReader, true
	default:
		return "", false
	}
}
