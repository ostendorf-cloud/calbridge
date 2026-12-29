// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/google"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
)

const checkTimeout = 5 * time.Minute

// checkProvider is what the check needs of a provider.
type checkProvider interface {
	checkReader
	// CanWrite reports whether the granted scopes allow writing copies.
	CanWrite(scopes []string) bool
}

// withCanWrite adds the CanWrite of a provider package to a provider.
type withCanWrite struct {
	checkReader
	canWrite func(scopes []string) bool
}

// checkReader is what the check needs of a provider besides CanWrite.
type checkReader interface {
	connector.Authorizer
	connector.Reader
}

func (w withCanWrite) CanWrite(scopes []string) bool { return w.canWrite(scopes) }

// runConnectorCheck is the operator command `connector-check microsoft|google`. It signs in
// once in the browser, reads the calendars and two passes of one calendar, and prints
// IDs and counts, never event content. Nothing is stored.
func runConnectorCheck(ctx context.Context, stdout io.Writer, args []string) error {
	if len(args) == 0 || (args[0] != "microsoft" && args[0] != "google") {
		return usageError("connector-check needs a provider: microsoft or google")
	}
	name := args[0]
	fs := flag.NewFlagSet("connector-check "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.Int("port", 8765, "port of the loopback redirect")
	calendar := fs.String("calendar", "", "calendar ID, by default the default calendar of the account")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		return usageError("connector-check " + name + " takes --port and --calendar")
	}
	if *port < 1 || *port > 65535 {
		return usageError("--port must be between 1 and 65535")
	}
	redirect := fmt.Sprintf("http://localhost:%d/callback", *port)
	provider, err := newCheckProvider(name, redirect)
	if err != nil {
		return usageError(err.Error())
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return fmt.Errorf("listen on the loopback address: %w", err)
	}
	defer func() { _ = ln.Close() }()
	return checkConnector(ctx, stdout, provider, ln, *calendar, time.Now)
}

// newCheckProvider builds the provider from its settings. The settings are required: the
// command checks a connector, so one that is off is an error.
func newCheckProvider(name, redirect string) (checkProvider, error) {
	if name == "google" {
		cfg, err := config.LoadGoogleCalendar(os.LookupEnv)
		if err != nil {
			return nil, err
		}
		return withCanWrite{google.New(cfg, redirect), google.CanWrite}, nil
	}
	cfg, err := config.LoadMicrosoft(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	return withCanWrite{microsoft.New(cfg, redirect), microsoft.CanWrite}, nil
}

// checkConnector runs the sign-in on the listener and the reads that follow.
func checkConnector(ctx context.Context, stdout io.Writer, p checkProvider, ln net.Listener, calendarID string, now func() time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	state, verifier := connector.NewVerifier(), connector.NewVerifier()
	_, _ = fmt.Fprintf(stdout, "Open this address in a browser and sign in:\n%s\n", p.AuthCodeURL(state, verifier))
	code, err := waitForCode(ctx, ln, state)
	if err != nil {
		return err
	}
	cred, account, err := p.Exchange(ctx, code, verifier)
	if err != nil {
		return fmt.Errorf("exchange the code: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "account: id=%s address=%s\n", account.ID, account.Email)
	if p.CanWrite(cred.Scopes) {
		_, _ = fmt.Fprintln(stdout, "write: granted")
	} else {
		_, _ = fmt.Fprintln(stdout, "write: not granted, connect again and allow writing")
	}

	calendars, err := p.Calendars(ctx, cred)
	if err != nil {
		return fmt.Errorf("list calendars: %w", err)
	}
	calendars = slices.DeleteFunc(calendars, func(c connector.Calendar) bool { return c.Hidden })
	for _, c := range calendars {
		_, _ = fmt.Fprintf(stdout, "calendar: id=%s name=%q role=%s\n", c.ID, c.Name, c.Role)
	}
	if calendarID == "" {
		if len(calendars) == 0 {
			return errors.New("the account has no calendar")
		}
		calendarID = calendars[0].ID
	}
	_, _ = fmt.Fprintf(stdout, "reading calendar %s\n", calendarID)

	var cursor *connector.Cursor
	for pass := 1; pass <= 2; pass++ {
		changes, err := p.Changes(ctx, cred, calendarID, cursor, now())
		if err != nil {
			return fmt.Errorf("read pass %d: %w", pass, err)
		}
		marked := 0
		for _, e := range changes.Events {
			if e.Marker != "" {
				marked++
			}
		}
		_, _ = fmt.Fprintf(stdout, "pass %d: full=%t events=%d removed=%d marked=%d\n",
			pass, changes.Full, len(changes.Events), len(changes.Removed), marked)
		cursor = &changes.Next
	}
	return nil
}

// waitForCode serves the redirect on the listener until the code arrives.
func waitForCode(ctx context.Context, ln net.Listener, state string) (string, error) {
	type result struct {
		code string
		err  error
	}
	results := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var res result
		switch {
		case subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1:
			http.Error(w, "wrong state", http.StatusBadRequest)
			return
		case q.Get("error") != "":
			res.err = fmt.Errorf("the sign-in ended with the error %q", q.Get("error"))
		case q.Get("code") == "":
			http.Error(w, "no code", http.StatusBadRequest)
			return
		default:
			res.code = q.Get("code")
		}
		_, _ = io.WriteString(w, "You can close this window.\n")
		select {
		case results <- res:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	select {
	case res := <-results:
		return res.code, res.err
	case <-ctx.Done():
		return "", fmt.Errorf("wait for the sign-in: %w", ctx.Err())
	}
}
