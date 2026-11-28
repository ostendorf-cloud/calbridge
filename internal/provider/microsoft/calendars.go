// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// managedSuffix ends the name of a calendar this connector created. It is
// what tells a calendar calbridge owns from one the user picked, and it is
// written once, at creation.
//
// A Graph calendar has no description to carry a mark, so the name does.
// The user sees it, which is the price. A user who renames the calendar
// turns it into one calbridge no longer treats as its own, which fails
// safe: nothing is deleted that the connector cannot prove it created.
const managedSuffix = " (calbridge)"

// maxCalendarPages bounds the read of one calendar list, so a server that
// hands out pages forever fails instead of running forever.
const maxCalendarPages = 100

// graphCalendar is the part of a calendar resource the connector reads
// and writes.
type graphCalendar struct {
	ID                string `json:"id,omitempty"`
	Name              string `json:"name"`
	CanEdit           bool   `json:"canEdit,omitempty"`
	IsDefaultCalendar bool   `json:"isDefaultCalendar,omitempty"`
}

type calendarPage struct {
	Value    []graphCalendar `json:"value"`
	NextLink string          `json:"@odata.nextLink"`
}

// toCalendar maps a calendar resource onto the normalised calendar.
//
// Graph names no zone on a calendar, so TimeZone stays empty. Reading it
// takes the mailbox settings, a permission the connector does not ask for.
func (g graphCalendar) toCalendar() provider.Calendar {
	return provider.Calendar{
		ID:       g.ID,
		Name:     g.Name,
		ReadOnly: !g.CanEdit,
		Primary:  g.IsDefaultCalendar,
		Managed:  g.CanEdit && !g.IsDefaultCalendar && strings.HasSuffix(g.Name, managedSuffix),
	}
}

// Calendars lists the calendars the credential reaches, read only ones
// included.
func (c *Connector) Calendars(ctx context.Context, cred provider.Credential) ([]provider.Calendar, error) {
	mc, err := asCredential(cred)
	if err != nil {
		return nil, err
	}

	var calendars []provider.Calendar
	req := request{method: http.MethodGet, path: "/me/calendars"}
	for range maxCalendarPages {
		var page calendarPage
		if err := c.do(ctx, mc, req, &page); err != nil {
			return nil, fmt.Errorf("list microsoft calendars: %w", err)
		}
		for _, entry := range page.Value {
			if entry.ID == "" {
				continue
			}
			calendars = append(calendars, entry.toCalendar())
		}
		if page.NextLink == "" {
			return calendars, nil
		}
		if req, err = followLink(page.NextLink); err != nil {
			return nil, fmt.Errorf("list microsoft calendars: %w", err)
		}
	}

	return nil, fmt.Errorf("microsoft calendar list has more than %d pages: %w", maxCalendarPages, ErrServer)
}

// CreateCalendar creates a calendar calbridge owns, named with
// managedSuffix after name.
func (c *Connector) CreateCalendar(ctx context.Context, cred provider.Credential, name string) (provider.Calendar, error) {
	mc, err := asCredential(cred)
	if err != nil {
		return provider.Calendar{}, err
	}
	if !strings.HasSuffix(name, managedSuffix) {
		name += managedSuffix
	}

	var created graphCalendar
	err = c.do(ctx, mc, request{method: http.MethodPost, path: "/me/calendars", body: graphCalendar{Name: name}}, &created)
	if err != nil {
		return provider.Calendar{}, fmt.Errorf("create microsoft calendar: %w", err)
	}
	if created.ID == "" {
		return provider.Calendar{}, fmt.Errorf("microsoft created a calendar with no id: %w", ErrServer)
	}

	return provider.Calendar{ID: created.ID, Name: created.Name, Managed: true}, nil
}

// DeleteCalendar deletes a calendar the connector created and nothing
// else. It reads the calendar first and refuses with ErrUnsupported unless
// the account may edit it, it is not the default calendar and its name
// carries the mark CreateCalendar wrote. A calendar that is already gone
// counts as deleted.
func (c *Connector) DeleteCalendar(ctx context.Context, cred provider.Credential, calendarID string) error {
	mc, err := asCredential(cred)
	if err != nil {
		return err
	}
	if calendarID == "" {
		return fmt.Errorf("microsoft calendar id is empty: %w", provider.ErrUnknownCalendar)
	}
	path := "/me/calendars/" + segment(calendarID)

	var entry graphCalendar
	err = c.do(ctx, mc, request{method: http.MethodGet, path: path}, &entry)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrGone):
		return nil
	case err != nil:
		return fmt.Errorf("read microsoft calendar before deleting it: %w", err)
	}
	if !entry.toCalendar().Managed {
		return fmt.Errorf("microsoft calendar was not created by calbridge: %w", provider.ErrUnsupported)
	}

	err = c.do(ctx, mc, request{method: http.MethodDelete, path: path}, nil)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrGone) {
		return fmt.Errorf("delete microsoft calendar: %w", err)
	}

	return nil
}
