// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// Push notifications.
//
// A Graph subscription makes Graph POST to the notification address
// whenever an event of the calendar changes. A notification names the
// subscription and the changed resource and is only a hint, so it does
// nothing but say that the reconcile loop should read the calendar now. A
// lost, late or forged notification costs at most a delay, because the
// loop reads the calendar on its own schedule as well.
//
// Every subscription gets its own random clientState. Graph sends it back
// in each notification, and a notification whose value does not match is
// refused, so an address that leaks lets nobody trigger a pass on someone
// else's subscription.
//
// Graph validates the address while the subscription is created: it POSTs
// to it with a validationToken query parameter and expects the token echoed
// back as plain text. That answer is the HTTP layer's job, see
// internal/httpapi.

// subscriptionLifetime is how long a subscription is asked to live. It is
// well below the longest lifetime the documentation names for calendar
// events, so the request is never refused for being too long, and the
// renewal loop has days of slack.
const subscriptionLifetime = 48 * time.Hour

var (
	// ErrUnknownSubscription reports a notification for a subscription this
	// process does not hold. It is the answer after a restart, since the
	// subscription state lives in memory only.
	ErrUnknownSubscription = errors.New("microsoft notification names an unknown subscription")
	// ErrBadClientState reports a notification whose clientState does not
	// match.
	ErrBadClientState = errors.New("microsoft notification carries a wrong client state")
	// ErrInsecureAddress reports a notification address that is not HTTPS,
	// which Graph refuses.
	ErrInsecureAddress = errors.New("microsoft notification address must be an https url")
)

// Sink is called with the calendar id of an accepted notification. It
// returns quickly: it only wakes the reconcile loop.
type Sink func(connection, calendarID string)

type subscriptionKey struct{ connection, calendarID string }

type subscription struct {
	id          string
	clientState string
	expires     time.Time
	cred        Credential
	key         subscriptionKey
}

// Watcher keeps the push subscriptions of a connector: it creates them,
// renews them before they expire, deletes them and verifies the
// notifications that arrive for them. Its state is in memory.
type Watcher struct {
	conn    *Connector
	address string
	sink    Sink

	mu    sync.Mutex
	byKey map[subscriptionKey]*subscription
	byID  map[string]*subscription
}

// NewWatcher returns a Watcher whose subscriptions deliver to address,
// which must be an HTTPS URL. sink is called for each accepted
// notification.
func NewWatcher(conn *Connector, address string, sink Sink) (*Watcher, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, ErrInsecureAddress
	}
	if conn == nil || sink == nil {
		return nil, fmt.Errorf("watcher needs a connector and a sink: %w", ErrNotConfigured)
	}

	return &Watcher{
		conn:    conn,
		address: address,
		sink:    sink,
		byKey:   map[subscriptionKey]*subscription{},
		byID:    map[string]*subscription{},
	}, nil
}

type subscriptionRequest struct {
	ChangeType         string `json:"changeType"`
	NotificationURL    string `json:"notificationUrl"`
	Resource           string `json:"resource"`
	ExpirationDateTime string `json:"expirationDateTime"`
	ClientState        string `json:"clientState"`
}

type subscriptionRenewal struct {
	ExpirationDateTime string `json:"expirationDateTime"`
}

type subscriptionResponse struct {
	ID                 string `json:"id"`
	ExpirationDateTime string `json:"expirationDateTime"`
}

// resourceOf returns the resource a subscription for the calendar's events
// names. The id is written into a JSON body and not into a path, so a
// character that would change the resource is refused instead of escaped.
func resourceOf(calendarID string) (string, error) {
	if calendarID == "" || strings.ContainsAny(calendarID, "/?#\\ \t\r\n") {
		return "", fmt.Errorf("microsoft calendar id %q cannot name a subscription resource: %w",
			calendarID, provider.ErrUnknownCalendar)
	}

	return "/me/calendars/" + calendarID + "/events", nil
}

// Watch creates a subscription for the calendar's events. A calendar that
// already has one keeps it, and takes the credential the call carries, so
// a rotated refresh token reaches the renewal.
func (w *Watcher) Watch(ctx context.Context, cred provider.Credential, calendarID string) error {
	mc, err := asCredential(cred)
	if err != nil {
		return err
	}
	key := subscriptionKey{connection: mc.Connection(), calendarID: calendarID}

	w.mu.Lock()
	held := w.byKey[key]
	if held != nil {
		held.cred = mc
	}
	w.mu.Unlock()
	if held != nil {
		return nil
	}

	sub, err := w.open(ctx, mc, key)
	if err != nil {
		return err
	}

	// A concurrent Watch for the same calendar may have installed a
	// subscription while this one was opening. The first one stays, and
	// this one is deleted at Graph, because nothing else would ever delete
	// it.
	w.mu.Lock()
	_, lost := w.byKey[key]
	if !lost {
		w.install(sub)
	}
	w.mu.Unlock()

	if lost {
		return w.stop(ctx, sub)
	}

	return nil
}

// open creates a subscription at Graph and returns it, without recording
// it.
func (w *Watcher) open(ctx context.Context, mc Credential, key subscriptionKey) (*subscription, error) {
	resource, err := resourceOf(key.calendarID)
	if err != nil {
		return nil, err
	}
	state, err := randomState()
	if err != nil {
		return nil, err
	}

	asked := w.conn.now().Add(subscriptionLifetime)
	var res subscriptionResponse
	err = w.conn.do(ctx, mc, request{
		method: http.MethodPost,
		path:   "/subscriptions",
		body: subscriptionRequest{
			ChangeType:         "created,updated,deleted",
			NotificationURL:    w.address,
			Resource:           resource,
			ExpirationDateTime: asked.UTC().Format(time.RFC3339),
			ClientState:        state,
		},
	}, &res)
	if err != nil {
		return nil, writeError("subscribe to microsoft calendar", provider.ErrUnknownCalendar, err)
	}
	if res.ID == "" {
		return nil, fmt.Errorf("microsoft subscription answer names no id: %w", ErrServer)
	}

	return &subscription{
		id:          res.ID,
		clientState: state,
		expires:     grantedExpiry(res.ExpirationDateTime, asked),
		cred:        mc,
		key:         key,
	}, nil
}

// grantedExpiry reads the expiry Graph granted. It may be earlier than the
// one asked for, and an answer that names none or an unreadable one counts
// as the one asked for.
func grantedExpiry(granted string, asked time.Time) time.Time {
	t, err := time.Parse(time.RFC3339, granted)
	if err != nil || t.After(asked) {
		return asked
	}

	return t
}

// install records a subscription in place of the one it replaces, if any.
// The caller holds the lock.
func (w *Watcher) install(sub *subscription) {
	if old := w.byKey[sub.key]; old != nil {
		delete(w.byID, old.id)
	}
	w.byKey[sub.key] = sub
	w.byID[sub.id] = sub
}

// stop deletes a subscription at Graph. One Graph no longer knows is
// deleted already.
func (w *Watcher) stop(ctx context.Context, sub *subscription) error {
	err := w.conn.do(ctx, sub.cred, request{
		method: http.MethodDelete,
		path:   "/subscriptions/" + segment(sub.id),
	}, nil)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrGone) {
		return fmt.Errorf("delete microsoft subscription: %w", err)
	}

	return nil
}

// Unwatch deletes the calendar's subscription, as the teardown of an edge
// does. A calendar with none is already unwatched. The subscription leaves
// the registry first, so its notifications stop being accepted even where
// the delete request fails.
func (w *Watcher) Unwatch(ctx context.Context, cred provider.Credential, calendarID string) error {
	mc, err := asCredential(cred)
	if err != nil {
		return err
	}
	key := subscriptionKey{connection: mc.Connection(), calendarID: calendarID}

	w.mu.Lock()
	sub := w.byKey[key]
	if sub != nil {
		delete(w.byKey, key)
		delete(w.byID, sub.id)
		sub.cred = mc
	}
	w.mu.Unlock()

	if sub == nil {
		return nil
	}

	return w.stop(ctx, sub)
}

// RenewDue extends every subscription that expires within margin. A
// subscription Graph no longer holds is created again, which gives it a new
// id and a new clientState. It continues past a failure and returns all of
// them.
func (w *Watcher) RenewDue(ctx context.Context, margin time.Duration) error {
	deadline := w.conn.now().Add(margin)

	w.mu.Lock()
	var due []*subscription
	for _, sub := range w.byKey {
		if !sub.expires.After(deadline) {
			due = append(due, sub)
		}
	}
	w.mu.Unlock()

	var errs []error
	for _, sub := range due {
		if err := w.renew(ctx, sub); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// renew extends one subscription, or replaces it where Graph lost it.
func (w *Watcher) renew(ctx context.Context, sub *subscription) error {
	w.mu.Lock()
	cred := sub.cred
	w.mu.Unlock()

	asked := w.conn.now().Add(subscriptionLifetime)
	var res subscriptionResponse
	err := w.conn.do(ctx, cred, request{
		method: http.MethodPatch,
		path:   "/subscriptions/" + segment(sub.id),
		body:   subscriptionRenewal{ExpirationDateTime: asked.UTC().Format(time.RFC3339)},
	}, &res)

	switch {
	case err == nil:
		w.mu.Lock()
		if w.byID[sub.id] == sub {
			sub.expires = grantedExpiry(res.ExpirationDateTime, asked)
		}
		w.mu.Unlock()

		return nil
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrGone):
		return w.replace(ctx, sub, cred)
	default:
		return fmt.Errorf("renew microsoft subscription: %w", err)
	}
}

// replace opens a new subscription for a lost one and installs it, unless
// the calendar was unwatched meanwhile.
func (w *Watcher) replace(ctx context.Context, lost *subscription, cred Credential) error {
	fresh, err := w.open(ctx, cred, lost.key)
	if err != nil {
		return err
	}

	w.mu.Lock()
	current := w.byKey[lost.key] == lost
	if current {
		w.install(fresh)
	}
	w.mu.Unlock()

	if !current {
		return w.stop(ctx, fresh)
	}

	return nil
}

// Run renews subscriptions every interval until ctx ends. Each failure goes
// to onError, which may be nil, and never ends the loop: the reconcile loop
// covers the notifications a failed renewal loses.
func (w *Watcher) Run(ctx context.Context, interval, margin time.Duration, onError func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.RenewDue(ctx, margin); err != nil && onError != nil {
				onError(err)
			}
		}
	}
}

// Notify verifies one notification and, when it is accepted, calls the
// sink. The arguments are the subscriptionId and the clientState the
// notification carries.
//
// A notification is accepted when its subscription is held and its
// clientState matches in constant time. Graph numbers no notification, so a
// replay cannot be told from a first delivery. It costs one pass, and the
// pass is idempotent.
func (w *Watcher) Notify(subscriptionID, clientState string) error {
	w.mu.Lock()
	sub, ok := w.byID[subscriptionID]
	if !ok {
		w.mu.Unlock()

		return ErrUnknownSubscription
	}
	match := subtle.ConstantTimeCompare([]byte(clientState), []byte(sub.clientState)) == 1
	key := sub.key
	w.mu.Unlock()

	if !match {
		return ErrBadClientState
	}
	w.sink(key.connection, key.calendarID)

	return nil
}

// randomState returns a fresh clientState.
func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}
