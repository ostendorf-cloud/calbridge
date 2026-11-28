// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// managedDescription is the description of a calendar this connector
// created. It is what tells a calendar calbridge owns from one the user
// picked, and it is written once, at creation.
//
// Google keeps no field for it, so the description carries it. A user who
// edits the description turns the calendar into one calbridge no longer
// treats as its own, which fails safe: nothing is deleted that the
// connector cannot prove it created.
const managedDescription = "Managed by calbridge. Do not edit or delete this calendar by hand."

// calendarListPageSize is the page size the connector asks calendarList
// for, the largest the API documents.
const calendarListPageSize = 250

// calendarListEntry is the part of a calendarList resource the connector
// reads.
type calendarListEntry struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	SummaryOverride string `json:"summaryOverride"`
	Description     string `json:"description"`
	TimeZone        string `json:"timeZone"`
	AccessRole      string `json:"accessRole"`
	Primary         bool   `json:"primary"`
	Deleted         bool   `json:"deleted"`
}

type calendarListPage struct {
	Items         []calendarListEntry `json:"items"`
	NextPageToken string              `json:"nextPageToken"`
}

// calendarResource is a calendars resource, which calendars.insert takes
// and returns.
type calendarResource struct {
	ID          string `json:"id,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Description string `json:"description,omitempty"`
	TimeZone    string `json:"timeZone,omitempty"`
}

// toCalendar maps a calendarList entry onto the normalised calendar.
//
// A user's own name for a calendar, summaryOverride, wins over the name
// the owner gave it, because it is the one the user recognises.
func (e calendarListEntry) toCalendar() provider.Calendar {
	name := e.Summary
	if e.SummaryOverride != "" {
		name = e.SummaryOverride
	}

	return provider.Calendar{
		ID:          e.ID,
		Name:        name,
		Description: e.Description,
		TimeZone:    e.TimeZone,
		ReadOnly:    e.AccessRole == "reader" || e.AccessRole == "freeBusyReader",
		Primary:     e.Primary,
		Managed:     e.AccessRole == "owner" && e.Description == managedDescription,
	}
}

// Calendars lists the calendars the credential reaches, read only ones
// included.
func (c *Connector) Calendars(ctx context.Context, cred provider.Credential) ([]provider.Calendar, error) {
	gc, err := asCredential(cred)
	if err != nil {
		return nil, err
	}

	var calendars []provider.Calendar
	pageToken := ""
	for {
		q := url.Values{}
		q.Set("maxResults", strconv.Itoa(calendarListPageSize))
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}

		var page calendarListPage
		if err := c.do(ctx, gc, request{method: "GET", path: "/users/me/calendarList", query: q}, &page); err != nil {
			return nil, fmt.Errorf("list google calendars: %w", err)
		}
		for _, entry := range page.Items {
			if entry.Deleted || entry.ID == "" {
				continue
			}
			calendars = append(calendars, entry.toCalendar())
		}
		if page.NextPageToken == "" {
			return calendars, nil
		}
		pageToken = page.NextPageToken
	}
}

// CreateCalendar creates a secondary calendar calbridge owns. Google adds
// it to the account's calendar list on its own.
func (c *Connector) CreateCalendar(ctx context.Context, cred provider.Credential, name string) (provider.Calendar, error) {
	gc, err := asCredential(cred)
	if err != nil {
		return provider.Calendar{}, err
	}

	var created calendarResource
	err = c.do(ctx, gc, request{
		method: "POST",
		path:   "/calendars",
		body:   calendarResource{Summary: name, Description: managedDescription},
	}, &created)
	if err != nil {
		return provider.Calendar{}, fmt.Errorf("create google calendar: %w", err)
	}
	if created.ID == "" {
		return provider.Calendar{}, fmt.Errorf("google created a calendar with no id: %w", ErrServer)
	}

	return provider.Calendar{
		ID:          created.ID,
		Name:        created.Summary,
		Description: created.Description,
		TimeZone:    created.TimeZone,
		Managed:     true,
	}, nil
}

// DeleteCalendar deletes a calendar the connector created and nothing
// else. It reads the calendar first and refuses with ErrUnsupported unless
// the account owns it and it carries the description CreateCalendar wrote.
// A calendar that is already gone counts as deleted.
func (c *Connector) DeleteCalendar(ctx context.Context, cred provider.Credential, calendarID string) error {
	gc, err := asCredential(cred)
	if err != nil {
		return err
	}
	if calendarID == "" {
		return fmt.Errorf("google calendar id is empty: %w", provider.ErrUnknownCalendar)
	}

	var entry calendarListEntry
	err = c.do(ctx, gc, request{method: "GET", path: "/users/me/calendarList/" + segment(calendarID)}, &entry)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrGone):
		return nil
	case err != nil:
		return fmt.Errorf("read google calendar before deleting it: %w", err)
	}
	if !entry.toCalendar().Managed {
		return fmt.Errorf("google calendar was not created by calbridge: %w", provider.ErrUnsupported)
	}

	err = c.do(ctx, gc, request{method: "DELETE", path: "/calendars/" + segment(calendarID)}, nil)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrGone) {
		return fmt.Errorf("delete google calendar: %w", err)
	}

	return nil
}
