// SPDX-License-Identifier: Elastic-2.0

// Package mailtest has a sender for tests that records what it is asked to send.
package mailtest

import (
	"context"
	"sync"

	"github.com/ostendorf-cloud/calbridge/internal/mail"
)

// Recorder is a mail.Sender that keeps every message and sends nothing.
type Recorder struct {
	mu       sync.Mutex
	messages []mail.Message
	// Err is returned by Send. The message is not recorded then.
	Err error
}

// Send records the message, or returns Err.
func (r *Recorder) Send(_ context.Context, msg mail.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return r.Err
	}
	r.messages = append(r.messages, msg)
	return nil
}

// Messages returns a copy of the recorded messages, in the order they were sent.
func (r *Recorder) Messages() []mail.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]mail.Message(nil), r.messages...)
}

// SetErr changes the error that Send returns. Nil makes Send work again.
func (r *Recorder) SetErr(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Err = err
}
