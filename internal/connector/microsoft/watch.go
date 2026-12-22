// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

var _ connector.Watcher = (*Provider)(nil)

const (
	// subscriptionLifetime is how long a subscription lives from a create or a renewal: a little
	// less than the 4230 minutes Graph allows for calendar events, so a clock that runs ahead
	// does not get the request refused.
	subscriptionLifetime = 4200 * time.Minute
	// expiryLayout is a date time of Graph with a UTC suffix.
	expiryLayout = "2006-01-02T15:04:05.0000000Z"
)

func (p *Provider) expiry() string {
	return p.Now().UTC().Add(subscriptionLifetime).Truncate(time.Second).Format(expiryLayout)
}

// Watch subscribes to the created, updated and deleted events of the calendar. The channel token
// is the clientState that Graph sends back with every notification, and the address receives the
// change and the lifecycle notifications. Graph names the subscription itself: its ID is the
// ResourceID, and the channel ID is not sent. Graph refuses a second subscription of the same
// account for the same calendar.
func (p *Provider) Watch(ctx context.Context, cred connector.Credential, calendarID string, ch connector.Channel) (connector.WatchResult, error) {
	body, err := json.Marshal(map[string]string{
		"changeType":               "created,updated,deleted",
		"resource":                 "/me/calendars/" + calendarID + "/events",
		"notificationUrl":          ch.Address,
		"lifecycleNotificationUrl": ch.Address,
		"clientState":              ch.Token,
		"expirationDateTime":       p.expiry(),
	})
	if err != nil {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	answer, err := p.do(ctx, request{
		method: http.MethodPost, url: p.graph("/subscriptions"), token: cred.AccessToken.Reveal(),
		header: jsonHeader, body: body,
	})
	if err != nil {
		return connector.WatchResult{}, toError(err)
	}
	return subscriptionOf(answer)
}

// RenewChannel moves the expiry of the subscription. The resource ID names it.
func (p *Provider) RenewChannel(ctx context.Context, cred connector.Credential, _, resourceID string) (connector.WatchResult, error) {
	body, err := json.Marshal(map[string]string{"expirationDateTime": p.expiry()})
	if err != nil {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	answer, err := p.do(ctx, request{
		method: http.MethodPatch, url: p.subscriptionURL(resourceID), token: cred.AccessToken.Reveal(),
		header: jsonHeader, body: body,
	})
	if err != nil {
		return connector.WatchResult{}, toError(err)
	}
	return subscriptionOf(answer)
}

// StopChannel removes the subscription. One that is gone counts as removed.
func (p *Provider) StopChannel(ctx context.Context, cred connector.Credential, _, resourceID string) error {
	_, err := p.do(ctx, request{
		method: http.MethodDelete, url: p.subscriptionURL(resourceID), token: cred.AccessToken.Reveal(),
	})
	if connector.CodeOf(toError(err)) == connector.CodeNotFound {
		return nil
	}
	return toError(err)
}

func (p *Provider) subscriptionURL(id string) string {
	return p.graph("/subscriptions/" + url.PathEscape(id))
}

// subscriptionOf reads id and expirationDateTime and nothing else of the answer.
func subscriptionOf(answer []byte) (connector.WatchResult, error) {
	var doc struct {
		ID      string `json:"id"`
		Expires string `json:"expirationDateTime"`
	}
	if err := json.Unmarshal(answer, &doc); err != nil || doc.ID == "" {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	expires, err := time.Parse(time.RFC3339Nano, doc.Expires)
	if err != nil {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return connector.WatchResult{ResourceID: doc.ID, Expires: expires.UTC()}, nil
}
