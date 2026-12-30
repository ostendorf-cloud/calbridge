// SPDX-License-Identifier: Elastic-2.0

// Package mail sends email.
//
// Neither an error nor a log line of this package holds a recipient address, a password or the
// text of a message.
package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ostendorf-cloud/calbridge/internal/brand"
	"github.com/ostendorf-cloud/calbridge/internal/config"
)

// Message is one mail to one recipient.
type Message struct {
	// To is a bare address like name@example.org.
	To string
	// Subject is one line of text.
	Subject string
	// Text is the body, as UTF-8 plain text.
	Text string
	HTML string
}

// Sender sends a message. An error means the message may not have been sent.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// ErrMessage is the error of a message that is not valid: an address that is not one, a line
// break in the subject, or a control character in the sender name.
var ErrMessage = errors.New("mail: the message is not valid")

// ErrSend is the error of a message that could not be sent. It names the step that failed and,
// when the server answered, its reply code. It never holds the address or the text.
type ErrSend struct {
	Step string
	Code int
}

func (e *ErrSend) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("mail: sending failed at %s (reply %d)", e.Step, e.Code)
	}
	return fmt.Sprintf("mail: sending failed at %s", e.Step)
}

// DefaultTimeout is how long one message may take, from the connection to the end.
const DefaultTimeout = 30 * time.Second

// SMTP sends mail through an SMTP server with STARTTLS.
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password string
	// From is the plain sender address, for the envelope and the header From.
	From string
	// FromName is the name in the header From. The default is brand.Name.
	FromName string
	// Local lets the connection run without STARTTLS. It is for a server on this machine in
	// development. Every other server has to offer STARTTLS.
	Local bool
	// Timeout is the time for one message. The default is DefaultTimeout.
	Timeout time.Duration
	// RootCAs are the roots that sign the certificate of the server. The default is the
	// system roots. A test sets its own.
	RootCAs *x509.CertPool
	// Now is the clock for the Date header. The default is the wall clock.
	Now func() time.Time
}

// Send sends the message.
func (s *SMTP) Send(ctx context.Context, msg Message) error {
	to, err := checkAddress(msg.To)
	if err != nil {
		return ErrMessage
	}
	from, err := checkAddress(s.From)
	if err != nil || strings.ContainsAny(msg.Subject, "\r\n") || strings.ContainsFunc(s.FromName, unicode.IsControl) {
		return ErrMessage
	}
	body, err := s.compose(from, to, msg)
	if err != nil {
		return ErrMessage
	}

	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return &ErrSend{Step: "connect"}
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	// The deadline covers a server that stops answering. This covers a canceled context.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	client, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return stepError("greeting", err)
	}
	defer func() { _ = client.Close() }()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: s.Host, RootCAs: s.RootCAs, MinVersion: tls.VersionTLS12}); err != nil {
			return stepError("starttls", err)
		}
	} else if !s.Local {
		return &ErrSend{Step: "starttls"}
	}
	if s.Username != "" {
		// PlainAuth refuses to send the password over a connection without TLS, except to
		// a server on this machine.
		if err := client.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return stepError("auth", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return stepError("sender", err)
	}
	if err := client.Rcpt(to); err != nil {
		return stepError("recipient", err)
	}
	w, err := client.Data()
	if err != nil {
		return stepError("data", err)
	}
	if _, err := w.Write(body); err != nil {
		_ = w.Close()
		return stepError("data", err)
	}
	if err := w.Close(); err != nil {
		return stepError("data", err)
	}
	// The server accepted the message at the end of the data. A failed goodbye changes nothing.
	_ = client.Quit()
	return nil
}

// NewSMTP returns the sender for the mail server of the configuration.
func NewSMTP(cfg config.SMTP) *SMTP {
	return &SMTP{
		Host: cfg.Host, Port: cfg.Port, Username: cfg.Username, Password: cfg.Password.Reveal(),
		From: cfg.From, FromName: cfg.FromName, Local: cfg.Local(),
	}
}

// stepError turns an error of the SMTP client into an ErrSend that keeps the reply code only.
func stepError(step string, err error) error {
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		return &ErrSend{Step: step, Code: tpErr.Code}
	}
	return &ErrSend{Step: step}
}

// checkAddress accepts a bare address and returns it.
func checkAddress(text string) (string, error) {
	addr, err := netmail.ParseAddress(text)
	if err != nil || addr.Name != "" || addr.Address != text || strings.ContainsAny(text, "\r\n<>") {
		return "", ErrMessage
	}
	return text, nil
}

func (s *SMTP) compose(from, to string, msg Message) ([]byte, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	name := s.FromName
	if name == "" {
		name = brand.Name
	}
	var b strings.Builder
	b.WriteString("From: " + (&netmail.Address{Name: name, Address: from}).String() + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", msg.Subject) + "\r\n")
	b.WriteString("Date: " + now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	if msg.HTML == "" {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		if err := writeBody(&b, msg.Text); err != nil {
			return nil, err
		}
	} else if err := writeAlternatives(&b, msg); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

func writeAlternatives(dst *strings.Builder, msg Message) error {
	parts := multipart.NewWriter(dst)
	dst.WriteString("Content-Type: " + mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": parts.Boundary()}) + "\r\n\r\n")
	for _, body := range []struct{ kind, content string }{{"text/plain", msg.Text}, {"text/html", msg.HTML}} {
		header := make(textproto.MIMEHeader)
		header.Set("Content-Type", body.kind+"; charset=utf-8")
		header.Set("Content-Transfer-Encoding", "quoted-printable")
		part, err := parts.CreatePart(header)
		if err != nil {
			return err
		}
		if err = writeBody(part, body.content); err != nil {
			return err
		}
	}
	return parts.Close()
}

func writeBody(dst io.Writer, body string) error {
	w := quotedprintable.NewWriter(dst)
	if _, err := io.WriteString(w, body); err != nil {
		return err
	}
	return w.Close()
}
