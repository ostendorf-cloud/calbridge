// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/govue/ratelimit"

	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

// GoogleWebhookPath is where Google's push notifications arrive. The
// address a channel is opened with is the public base URL plus this path.
const GoogleWebhookPath = "/api/v1/hooks/google"

const (
	// maxWebhookBodyBytes bounds a notification's body. Google sends none,
	// so anything above this is not Google. The handler never reads the
	// body: the bound refuses a request that declares more, and caps what
	// a read of the rest could take.
	maxWebhookBodyBytes = 1024

	// maxWebhookChannelIDBytes bounds a channel id used as a rate limit
	// key. Google's own are far shorter. A longer value shares one bucket
	// with the empty id, so a flood of long junk cannot grow the key set.
	maxWebhookChannelIDBytes = 128

	// maxWebhookKeys bounds the per channel limiter's key set. A flood of
	// random channel ids each gets a bucket of its own, and the global
	// bucket is what bounds that flood.
	maxWebhookKeys = 10_000
)

// PushNotifier verifies one Google push notification and wakes the
// reconcile loop. *google.Watcher implements it.
type PushNotifier interface {
	Notify(channelID, token, messageNumber, resourceState string) error
}

// WebhookLimits is the budget of the Google push webhook, two token
// buckets. The Channel pair is kept per channel id and the Global pair is
// kept for the whole route. Both are required: NewHandler refuses to mount
// the route without them, so the route is never reachable unthrottled.
type WebhookLimits struct {
	ChannelBurst int
	ChannelPer   time.Duration
	GlobalBurst  int
	GlobalPer    time.Duration
}

// valid reports whether every field names a usable bucket. A zero burst
// would refuse every notification and a zero period has no rate, and
// neither is a budget.
func (l WebhookLimits) valid() bool {
	return l.ChannelBurst > 0 && l.ChannelPer > 0 && l.GlobalBurst > 0 && l.GlobalPer > 0
}

// webhookLimiter is the two buckets of one route.
type webhookLimiter struct {
	channel *ratelimit.Limiter
	global  *ratelimit.Limiter
}

// ErrWebhookBudget reports a push webhook, Google's or Microsoft's, that
// has no usable rate limit budget. NewHandler returns it rather than mount
// the route without a limiter.
var ErrWebhookBudget = errors.New("httpapi: a push webhook needs a rate limit budget, per channel and global")

// newWebhookLimiter builds the limiter or refuses an invalid budget.
func newWebhookLimiter(l WebhookLimits) (*webhookLimiter, error) {
	if !l.valid() {
		return nil, ErrWebhookBudget
	}

	return &webhookLimiter{
		channel: ratelimit.New(l.ChannelBurst, l.ChannelPer, maxWebhookKeys),
		// One key, so one bucket for the whole route.
		global: ratelimit.New(l.GlobalBurst, l.GlobalPer, 1),
	}, nil
}

// take spends one token from the channel's bucket and then from the global
// one, and reports how long a refused caller should wait. The channel
// bucket goes first, so a channel that is over its own budget stops at its
// own bucket and cannot spend the whole route's.
func (w *webhookLimiter) take(channelID string) (bool, time.Duration) {
	if len(channelID) > maxWebhookChannelIDBytes {
		channelID = ""
	}

	if ok, wait := w.channel.Take(channelID); !ok {
		return false, wait
	}

	return w.global.Take("")
}

// googleWebhook answers one notification. It is mounted outside the CSRF
// protector and the session: Google sends no cookie and no token a
// browser would, only the headers the channel's own random token rides in.
//
//   - A notification carries no change data and the body is never read.
//     The only effect of an accepted one is to start a pass.
//   - A body that declares more than maxWebhookBodyBytes is 413.
//   - Over the budget, per channel or for the whole route, is 429 with a
//     Retry-After. The limiter runs before the notifier, so a flood spends
//     no more than two bucket reads.
//   - An unknown channel is 204, the same answer an accepted notification
//     gets, so the response says nothing about which channel ids exist. A
//     wrong token on a known channel is 403.
//   - A replay is 204. Answering success keeps Google from resending a
//     message that was already acted on.
//   - Nothing from the request is written to the response or the log. The
//     token least of all.
func googleWebhook(notifier PushNotifier, limiter *webhookLimiter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxWebhookBodyBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)

			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)

		channelID := r.Header.Get(google.HeaderChannelID)

		if ok, wait := limiter.take(channelID); !ok {
			w.Header().Set("Retry-After", retryAfter(wait))
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}

		err := notifier.Notify(
			channelID,
			r.Header.Get(google.HeaderChannelToken),
			r.Header.Get(google.HeaderMessageNumber),
			r.Header.Get(google.HeaderResourceState),
		)

		switch {
		case err == nil,
			errors.Is(err, google.ErrReplayedNotification),
			errors.Is(err, google.ErrUnknownChannel):
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, google.ErrBadChannelToken):
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
}

// retryAfter renders a wait as whole seconds, rounded up and never below
// one, the form Retry-After takes.
func retryAfter(wait time.Duration) string {
	seconds := max(1, int(math.Ceil(wait.Seconds())))

	return strconv.Itoa(seconds)
}
