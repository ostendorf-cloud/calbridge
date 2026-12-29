// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"strings"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

type graphCalendar struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	HexColor  string `json:"hexColor"`
	CanEdit   bool   `json:"canEdit"`
	IsDefault bool   `json:"isDefaultCalendar"`
	Owner     struct {
		Address string `json:"address"`
	} `json:"owner"`
}

// Calendars lists the calendars of the account. The default calendar comes first.
func (p *Provider) Calendars(ctx context.Context, cred connector.Credential) ([]connector.Calendar, error) {
	m, err := p.readMe(ctx, cred)
	if err != nil {
		return nil, err
	}
	var out []connector.Calendar
	next := p.graph("/me/calendars?$select=id,name,hexColor,canEdit,isDefaultCalendar,owner")
	for next != "" {
		var page struct {
			Value    []graphCalendar `json:"value"`
			NextLink string          `json:"@odata.nextLink"`
		}
		if err := p.getJSON(ctx, cred.AccessToken.Reveal(), next, nil, &page); err != nil {
			return nil, toError(err)
		}
		if page.Value == nil {
			return nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
		for _, c := range page.Value {
			if c.ID == "" {
				return nil, &connector.Error{Code: connector.CodeInvalidResponse}
			}
			cal := connector.Calendar{ID: c.ID, Name: c.Name, Color: c.HexColor, Role: roleOf(c, m)}
			if c.IsDefault {
				out = append([]connector.Calendar{cal}, out...)
				continue
			}
			out = append(out, cal)
		}
		next = page.NextLink
		if next != "" && !p.sameHost(next) {
			return nil, &connector.Error{Code: connector.CodeInvalidResponse}
		}
	}
	return out, nil
}

func roleOf(c graphCalendar, m me) connector.Role {
	owner := c.Owner.Address
	switch {
	case owner != "" && (strings.EqualFold(owner, m.Mail) || strings.EqualFold(owner, m.UserPrincipalName)):
		return connector.RoleOwner
	case c.CanEdit:
		return connector.RoleWriter
	default:
		return connector.RoleReader
	}
}
