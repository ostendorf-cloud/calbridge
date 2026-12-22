// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

var _ connector.Watcher = (*Provider)(nil)

// Watch opens a push channel for the calendar (events.watch). The scope CalendarScope covers it.
// A notification has no body: it names the channel and the resource and nothing of an event.
func (p *Provider) Watch(ctx context.Context, cred connector.Credential, calendarID string, ch connector.Channel) (connector.WatchResult, error) {
	body, err := json.Marshal(struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Address string `json:"address"`
		Token   string `json:"token"`
	}{ID: ch.ID, Type: "web_hook", Address: ch.Address, Token: ch.Token})
	if err != nil {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	answer, err := p.do(ctx, request{
		method: http.MethodPost, url: p.calendar("/calendars/" + url.PathEscape(calendarID) + "/events/watch"),
		token: cred.AccessToken.Reveal(), header: jsonHeader, body: body,
	})
	if err != nil {
		return connector.WatchResult{}, toError(err)
	}
	// Google sends the expiration as a string of milliseconds since the epoch.
	var doc struct {
		ResourceID string          `json:"resourceId"`
		Expiration json.RawMessage `json:"expiration"`
	}
	if json.Unmarshal(answer, &doc) != nil || doc.ResourceID == "" {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	ms, err := strconv.ParseInt(unquote(doc.Expiration), 10, 64)
	if err != nil || ms <= 0 {
		return connector.WatchResult{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return connector.WatchResult{ResourceID: doc.ResourceID, Expires: time.UnixMilli(ms).UTC()}, nil
}

// RenewChannel returns connector.ErrNoRenewal: Google has no call that moves the end of a
// channel, so the caller replaces it.
func (p *Provider) RenewChannel(context.Context, connector.Credential, string, string) (connector.WatchResult, error) {
	return connector.WatchResult{}, connector.ErrNoRenewal
}

// unquote returns the text of a JSON string or number.
func unquote(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// StopChannel ends a push channel (channels.stop). A channel that Google no longer knows counts
// as stopped.
func (p *Provider) StopChannel(ctx context.Context, cred connector.Credential, channelID, resourceID string) error {
	body, err := json.Marshal(struct {
		ID         string `json:"id"`
		ResourceID string `json:"resourceId"`
	}{ID: channelID, ResourceID: resourceID})
	if err != nil {
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
	_, err = p.do(ctx, request{
		method: http.MethodPost, url: p.calendar("/channels/stop"), token: cred.AccessToken.Reveal(),
		header: jsonHeader, body: body,
	})
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusNotFound {
		return nil
	}
	return toError(err)
}
