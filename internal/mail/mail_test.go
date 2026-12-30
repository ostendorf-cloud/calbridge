// SPDX-License-Identifier: Elastic-2.0

package mail_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/mail"
)

// fakeServer is a small SMTP server on the loopback address. It records what a client sends.
type fakeServer struct {
	ln       net.Listener
	roots    *x509.CertPool
	starttls bool
	// failRcpt makes the server refuse the recipient.
	failRcpt bool
	// hang makes the server stop answering after the greeting.
	hang bool

	mu       sync.Mutex
	mailFrom string
	rcpt     string
	data     string
	auth     string
	secured  bool
}

// newFakeServer starts the server. The options change it before it takes its first connection,
// so a test never writes a field the server goroutines read.
func newFakeServer(t *testing.T, options ...func(*fakeServer)) *fakeServer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{ln: ln, roots: pool, starttls: true}
	for _, option := range options {
		option(s)
	}
	tlsCfg := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn, tlsCfg)
		}
	}()
	return s
}

func (s *fakeServer) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *fakeServer) serve(conn net.Conn, tlsCfg *tls.Config) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(conn, format+"\r\n", args...) }
	say("220 localhost ready")
	if s.hang {
		time.Sleep(5 * time.Second)
		return
	}
	secured := false
	inData := false
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if inData && !strings.HasSuffix(line, "\r\n") {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if inData {
			if line == "." {
				inData = false
				s.mu.Lock()
				s.data = data.String()
				s.secured = secured
				s.mu.Unlock()
				say("250 queued")
				continue
			}
			data.WriteString(strings.TrimPrefix(line, ".") + "\r\n")
			continue
		}
		verb, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO":
			say("250-localhost")
			if s.starttls && !secured {
				say("250-STARTTLS")
			}
			say("250 AUTH PLAIN")
		case "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(conn, tlsCfg)
			if err := tc.HandshakeContext(context.Background()); err != nil {
				return
			}
			conn, r, secured = tc, bufio.NewReader(tc), true
			say = func(format string, args ...any) { _, _ = fmt.Fprintf(tc, format+"\r\n", args...) }
		case "AUTH":
			s.mu.Lock()
			s.auth = rest
			s.mu.Unlock()
			say("235 ok")
		case "MAIL":
			s.mu.Lock()
			s.mailFrom = rest
			s.mu.Unlock()
			say("250 ok")
		case "RCPT":
			if s.failRcpt {
				say("550 no such user")
				continue
			}
			s.mu.Lock()
			s.rcpt = rest
			s.mu.Unlock()
			say("250 ok")
		case "DATA":
			inData = true
			say("354 go")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 no")
		}
	}
}

func (s *fakeServer) sender() *mail.SMTP {
	return &mail.SMTP{
		Host: "127.0.0.1", Port: s.port(), From: "calbridge@example.org", Local: false, RootCAs: s.roots,
		Timeout: 3 * time.Second, Now: func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) },
	}
}

func TestSendWithSTARTTLS(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t)
	snd := s.sender()
	snd.Username, snd.Password = "mailer", "hunter2"

	err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "Ein Angebot für dich", Text: "Hallo Zoë,\nder Link: https://app.example.org/x\n"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.secured {
		t.Error("the message was sent before STARTTLS")
	}
	if !strings.Contains(s.mailFrom, "<calbridge@example.org>") || !strings.Contains(s.rcpt, "<anna@example.org>") {
		t.Errorf("envelope: from %q, to %q", s.mailFrom, s.rcpt)
	}
	wantAuth := "PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00mailer\x00hunter2"))
	if s.auth != wantAuth {
		t.Errorf("auth = %q", s.auth)
	}
	msg, err := netmail.ReadMessage(strings.NewReader(s.data))
	if err != nil {
		t.Fatalf("parse message: %v\n%s", err, s.data)
	}
	if got := msg.Header.Get("From"); got != `"Calbridge" <calbridge@example.org>` {
		t.Errorf("From = %q", got)
	}
	if got := msg.Header.Get("To"); got != "anna@example.org" {
		t.Errorf("To = %q", got)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Ein Angebot für dich" {
		t.Errorf("Subject = %q, %v", subject, err)
	}
	if got := msg.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := msg.Header.Get("Date"); !strings.Contains(got, "20 Dec 2026") {
		t.Errorf("Date = %q", got)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Hallo Zoë,\r\nder Link: https://app.example.org/x\r\n"; string(body) != want {
		t.Errorf("body = %q, want %q", body, want)
	}
}

func TestSendWithASenderName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		fromName string
	}{
		{"ASCII", "Team Calendar"},
		{"comma", "Calbridge, Team"},
		{"outside ASCII", "Zoës Kalender"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newFakeServer(t)
			snd := s.sender()
			snd.FromName = tt.fromName
			if err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if !strings.Contains(s.mailFrom, "<calbridge@example.org>") || strings.Contains(s.mailFrom, tt.fromName) {
				t.Errorf("envelope from = %q, want the plain address", s.mailFrom)
			}
			msg, err := netmail.ReadMessage(strings.NewReader(s.data))
			if err != nil {
				t.Fatalf("parse message: %v\n%s", err, s.data)
			}
			raw := msg.Header.Get("From")
			if strings.ContainsFunc(raw, func(r rune) bool { return r > unicode.MaxASCII }) {
				t.Errorf("From = %q, want ASCII only", raw)
			}
			from, err := netmail.ParseAddress(raw)
			if err != nil {
				t.Fatalf("parse From %q: %v", raw, err)
			}
			if from.Name != tt.fromName || from.Address != "calbridge@example.org" {
				t.Errorf("From = %q <%s>, want %q <calbridge@example.org>", from.Name, from.Address, tt.fromName)
			}
		})
	}
}

func TestSendRefusesAHeaderInTheSenderName(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t)
	snd := s.sender()
	snd.FromName = "Calbridge\r\nBcc: x@example.org"
	if err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"}); !errors.Is(err, mail.ErrMessage) {
		t.Errorf("error = %v, want ErrMessage", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data != "" {
		t.Error("the message was sent")
	}
}

func TestSendRefusesAServerWithoutSTARTTLS(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t, func(s *fakeServer) { s.starttls = false })
	snd := s.sender()
	snd.Username, snd.Password = "mailer", "hunter2"

	err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"})
	var sendErr *mail.ErrSend
	if !errors.As(err, &sendErr) || sendErr.Step != "starttls" {
		t.Fatalf("Send error = %v, want a failure at starttls", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auth != "" || s.data != "" {
		t.Error("the client sent the login or the message without TLS")
	}
}

func TestSendToALocalServerWithoutSTARTTLS(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t, func(s *fakeServer) { s.starttls = false })
	snd := s.sender()
	snd.Local = true
	if err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
}

func TestSendErrorsHoldNoSecretAndNoAddress(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t, func(s *fakeServer) { s.failRcpt = true })
	snd := s.sender()
	snd.Username, snd.Password = "mailer", "hunter2"

	err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "secret text"})
	var sendErr *mail.ErrSend
	if !errors.As(err, &sendErr) || sendErr.Step != "recipient" || sendErr.Code != 550 {
		t.Fatalf("Send error = %v, want a refusal of the recipient with 550", err)
	}
	for _, leak := range []string{"hunter2", "anna", "mailer", "secret text", "no such user"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("the error %q holds %q", err, leak)
		}
	}

	// The connection fails: nothing listens.
	dead := newFakeServer(t)
	_ = dead.ln.Close()
	snd = dead.sender()
	snd.Password = "hunter2"
	err = snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"})
	if err == nil || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("connect error = %v", err)
	}
}

func TestSendRefusesAnUntrustedCertificate(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t)
	snd := s.sender()
	snd.RootCAs = x509.NewCertPool()
	err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"})
	if err == nil {
		t.Fatal("Send accepted a certificate no root signed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data != "" {
		t.Error("the message was sent")
	}
}

func TestSendTimesOut(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t, func(s *fakeServer) { s.hang = true })
	snd := s.sender()
	snd.Timeout = 200 * time.Millisecond
	start := time.Now()
	err := snd.Send(t.Context(), mail.Message{To: "anna@example.org", Subject: "s", Text: "t"})
	if err == nil {
		t.Fatal("Send succeeded against a server that does not answer")
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("Send took %s", time.Since(start))
	}
}

func TestSendStopsOnACanceledContext(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.sender().Send(ctx, mail.Message{To: "anna@example.org", Subject: "s", Text: "t"}); err == nil {
		t.Fatal("Send succeeded with a canceled context")
	}
}

func TestSendRefusesABadMessage(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t)
	tests := []struct {
		name string
		msg  mail.Message
	}{
		{"no address", mail.Message{To: "", Subject: "s", Text: "t"}},
		{"a name in front", mail.Message{To: "Anna <anna@example.org>", Subject: "s", Text: "t"}},
		{"a header in the address", mail.Message{To: "anna@example.org\r\nBcc: x@example.org", Subject: "s", Text: "t"}},
		{"a line break in the subject", mail.Message{To: "anna@example.org", Subject: "s\r\nBcc: x@example.org", Text: "t", HTML: "<p>t</p>"}},
	}
	for _, tt := range tests {
		if err := s.sender().Send(t.Context(), tt.msg); !errors.Is(err, mail.ErrMessage) {
			t.Errorf("%s: error = %v, want ErrMessage", tt.name, err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data != "" {
		t.Error("a bad message was sent")
	}
}

func TestNewSMTPTakesTheConfiguration(t *testing.T) {
	t.Parallel()
	got := mail.NewSMTP(config.SMTP{Host: "localhost", Port: 25, Username: "u", Password: "p", From: "a@example.org", FromName: "Team"})
	if got.Host != "localhost" || got.Port != 25 || got.Username != "u" || got.Password != "p" || got.From != "a@example.org" || got.FromName != "Team" || !got.Local {
		t.Errorf("sender = %+v", got)
	}
	if got := mail.NewSMTP(config.SMTP{Host: "smtp.example.org", Port: 587, From: "a@example.org"}); got.Local {
		t.Error("a remote host is local")
	}
}

func TestSendAlternatives(t *testing.T) {
	t.Parallel()
	s := newFakeServer(t)
	sent := mail.Message{To: "alex@example.com", Subject: "Für Zoë", Text: "Grüße\n.Link", HTML: "<p>Grüße</p>\n"}
	if err := s.sender().Send(t.Context(), sent); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.Contains(s.mailFrom, "<calbridge@example.org>") || !strings.Contains(s.rcpt, "<alex@example.com>") {
		t.Fatal("unexpected envelope")
	}
	msg, err := netmail.ReadMessage(strings.NewReader(s.data))
	if err != nil {
		t.Fatal(err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != sent.Subject || msg.Header.Get("From") != `"Calbridge" <calbridge@example.org>` {
		t.Fatal("unexpected headers")
	}
	kind, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" || !strings.HasSuffix(s.data, "--"+params["boundary"]+"--\r\n") {
		t.Fatal("invalid multipart message")
	}
	reader := multipart.NewReader(msg.Body, params["boundary"])
	for _, want := range []struct{ kind, body string }{{"text/plain", sent.Text}, {"text/html", sent.HTML}} {
		part, err := reader.NextRawPart()
		if err != nil {
			t.Fatal(err)
		}
		if part.Header.Get("Content-Type") != want.kind+"; charset=utf-8" || part.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
			t.Fatal("invalid part headers")
		}
		body, err := io.ReadAll(quotedprintable.NewReader(part))
		if err != nil || string(body) != strings.ReplaceAll(want.body, "\n", "\r\n") {
			t.Errorf("unexpected %s body %q, %v", want.kind, body, err)
		}
	}
	if _, err := reader.NextRawPart(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected end of message, got %v", err)
	}
}
