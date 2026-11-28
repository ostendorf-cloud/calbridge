// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// Push notifications.
//
// events.watch opens a channel: Google then POSTs to the channel's address
// whenever the calendar's events change. A notification carries no change
// data, only headers, so it does nothing but say that the reconcile loop
// should read the calendar now. A lost, late or forged notification costs
// at most a delay, because the loop reads the calendar on its own schedule
// as well.
//
// Every channel gets its own random token. Google echoes it in
// X-Goog-Channel-Token, and a notification whose token does not match is
// refused, so an address that leaks lets nobody trigger a pass on
// someone else's channel.

// The headers a notification carries.
const (
	HeaderChannelID     = "X-Goog-Channel-ID"
	HeaderChannelToken  = "X-Goog-Channel-Token"
	HeaderMessageNumber = "X-Goog-Message-Number"
	HeaderResourceState = "X-Goog-Resource-State"
)

// stateSync is the resource state of the first message on a new channel.
// It confirms the channel and reports no change.
const stateSync = "sync"

// defaultLifetime is how long a channel is assumed to live when Google's
// answer names no expiration. It is short on purpose: renewing early costs
// a request, renewing late costs notifications.
const defaultLifetime = 24 * time.Hour

var (
	// ErrUnknownChannel reports a notification for a channel this process
	// does not hold. It is the answer after a restart, since channel state
	// lives in memory only.
	ErrUnknownChannel = errors.New("google notification names an unknown channel")
	// ErrBadChannelToken reports a notification whose token does not match.
	ErrBadChannelToken = errors.New("google notification carries a wrong channel token")
	// ErrReplayedNotification reports a message number that is not newer
	// than the last one accepted on the channel.
	ErrReplayedNotification = errors.New("google notification is a replay")
	// ErrInsecureAddress reports a notification address that is not HTTPS,
	// which Google refuses.
	ErrInsecureAddress = errors.New("google notification address must be an https url")
)

// Sink is called with the calendar id of an accepted notification. It
// returns quickly: it only wakes the reconcile loop.
type Sink func(connection, calendarID string)

type channelKey struct{ connection, calendarID string }

type channel struct {
	id         string
	token      string
	resourceID string
	expires    time.Time
	lastNumber int64
	cred       Credential
	key        channelKey
}

// Watcher keeps the push channels of a connector: it opens them, renews
// them before they expire, stops them, and verifies the notifications
// that arrive on them. Its state is in memory.
type Watcher struct {
	conn    *Connector
	address string
	sink    Sink

	mu    sync.Mutex
	byKey map[channelKey]*channel
	byID  map[string]*channel
}

// NewWatcher returns a Watcher whose channels deliver to address, which
// must be an HTTPS URL. sink is called for each accepted notification.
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
		byKey:   map[channelKey]*channel{},
		byID:    map[string]*channel{},
	}, nil
}

type watchRequest struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Address string `json:"address"`
	Token   string `json:"token"`
}

type watchResponse struct {
	ID         string `json:"id"`
	ResourceID string `json:"resourceId"`
	// Expiration is milliseconds since the epoch, as a string.
	Expiration string `json:"expiration"`
}

type stopRequest struct {
	ID         string `json:"id"`
	ResourceID string `json:"resourceId"`
}

// Watch opens a channel on the calendar. A calendar that already has a
// live channel keeps it.
func (w *Watcher) Watch(ctx context.Context, cred provider.Credential, calendarID string) error {
	gc, err := asCredential(cred)
	if err != nil {
		return err
	}
	key := channelKey{connection: gc.Connection(), calendarID: calendarID}

	w.mu.Lock()
	_, held := w.byKey[key]
	w.mu.Unlock()
	if held {
		return nil
	}

	ch, err := w.open(ctx, gc, key)
	if err != nil {
		return err
	}

	// A concurrent Watch for the same calendar may have installed a channel
	// while this one was opening. The first one stays, and this one is
	// stopped at Google, because nothing else would ever stop it.
	w.mu.Lock()
	_, lost := w.byKey[key]
	if !lost {
		w.install(ch)
	}
	w.mu.Unlock()

	if lost {
		return w.stop(ctx, ch)
	}

	return nil
}

// open creates a channel at Google and returns it, without recording it.
func (w *Watcher) open(ctx context.Context, gc Credential, key channelKey) (*channel, error) {
	id, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	token, err := randomToken()
	if err != nil {
		return nil, err
	}

	var res watchResponse
	err = w.conn.do(ctx, gc, request{
		method: http.MethodPost,
		path:   eventsPath(key.calendarID) + "/watch",
		body:   watchRequest{ID: id, Type: "web_hook", Address: w.address, Token: token},
	}, &res)
	if err != nil {
		return nil, writeError("watch google calendar", provider.ErrUnknownCalendar, err)
	}
	if res.ResourceID == "" {
		return nil, fmt.Errorf("google watch answer names no resource: %w", ErrServer)
	}

	expires := w.conn.now().Add(defaultLifetime)
	if ms, perr := strconv.ParseInt(res.Expiration, 10, 64); perr == nil && ms > 0 {
		expires = time.UnixMilli(ms)
	}

	return &channel{id: id, token: token, resourceID: res.ResourceID, expires: expires, cred: gc, key: key}, nil
}

// install records a channel in place of the one it replaces, if any.
// The caller holds the lock.
func (w *Watcher) install(ch *channel) {
	if old := w.byKey[ch.key]; old != nil {
		delete(w.byID, old.id)
	}
	w.byKey[ch.key] = ch
	w.byID[ch.id] = ch
}

// stop tells Google to end a channel. A channel Google no longer knows is
// stopped already.
func (w *Watcher) stop(ctx context.Context, ch *channel) error {
	err := w.conn.do(ctx, ch.cred, request{
		method: http.MethodPost,
		path:   "/channels/stop",
		body:   stopRequest{ID: ch.id, ResourceID: ch.resourceID},
	}, nil)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrGone) {
		return fmt.Errorf("stop google channel: %w", err)
	}

	return nil
}

// Unwatch stops the calendar's channel, as the teardown of an edge does.
// A calendar with no channel is already unwatched. The channel leaves the
// registry first, so its notifications stop being accepted even where the
// stop request fails.
func (w *Watcher) Unwatch(ctx context.Context, cred provider.Credential, calendarID string) error {
	gc, err := asCredential(cred)
	if err != nil {
		return err
	}
	key := channelKey{connection: gc.Connection(), calendarID: calendarID}

	w.mu.Lock()
	ch := w.byKey[key]
	if ch != nil {
		delete(w.byKey, key)
		delete(w.byID, ch.id)
	}
	w.mu.Unlock()

	if ch == nil {
		return nil
	}

	return w.stop(ctx, ch)
}

// RenewDue replaces every channel that expires within margin. The new
// channel opens before the old one stops, so no change falls between
// them. It continues past a failure and returns all of them.
func (w *Watcher) RenewDue(ctx context.Context, margin time.Duration) error {
	deadline := w.conn.now().Add(margin)

	w.mu.Lock()
	var due []*channel
	for _, ch := range w.byKey {
		if !ch.expires.After(deadline) {
			due = append(due, ch)
		}
	}
	w.mu.Unlock()

	var errs []error
	for _, old := range due {
		fresh, err := w.open(ctx, old.cred, old.key)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		w.mu.Lock()
		current := w.byKey[old.key] == old
		if current {
			w.install(fresh)
		}
		w.mu.Unlock()

		// A channel unwatched while it was renewed is stopped, not kept.
		toStop := old
		if !current {
			toStop = fresh
		}
		if err := w.stop(ctx, toStop); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// Run renews channels every interval until ctx ends. Each failure goes to
// onError, which may be nil, and never ends the loop: the reconcile loop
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
// sink. The arguments are the values of the four headers.
//
// A notification is accepted when its channel is held, its token matches
// in constant time, and its message number is newer than the last one
// accepted on that channel. A "sync" message confirms a new channel and
// is accepted without calling the sink.
func (w *Watcher) Notify(channelID, token, messageNumber, resourceState string) error {
	w.mu.Lock()
	ch, ok := w.byID[channelID]
	if !ok {
		w.mu.Unlock()

		return ErrUnknownChannel
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(ch.token)) != 1 {
		w.mu.Unlock()

		return ErrBadChannelToken
	}
	number, err := strconv.ParseInt(messageNumber, 10, 64)
	if err != nil || number <= ch.lastNumber {
		w.mu.Unlock()

		return ErrReplayedNotification
	}
	ch.lastNumber = number
	key := ch.key
	w.mu.Unlock()

	if resourceState == stateSync {
		return nil
	}
	w.sink(key.connection, key.calendarID)

	return nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}

	return hex.EncodeToString(b), nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}
