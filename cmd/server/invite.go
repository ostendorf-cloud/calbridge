// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

// usageError is a wrong call of the command. The command answers it with the usage.
type usageError string

func (e usageError) Error() string { return string(e) }

// inviter is what the command needs of the invitations.
type inviter interface {
	Create(ctx context.Context, email, note string, ttl time.Duration) (invitation.Created, error)
	List(ctx context.Context) ([]invitation.Invitation, error)
	Revoke(ctx context.Context, id uuid.UUID) error
}

var _ inviter = (*invitation.Service)(nil)

// runInvite runs `invite create`, `invite list` and `invite revoke`. A token is printed once,
// as the link of the invitation, and only by `create`.
func runInvite(ctx context.Context, svc inviter, appURL string, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return usageError("invite needs create, list or revoke")
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "create":
		return inviteCreate(ctx, svc, appURL, args, stdout)
	case "list":
		if len(args) != 0 {
			return usageError("invite list takes no arguments")
		}
		return inviteList(ctx, svc, stdout)
	case "revoke":
		if len(args) != 1 {
			return usageError("invite revoke takes one ID")
		}
		return inviteRevoke(ctx, svc, args[0], stdout)
	default:
		return usageError(fmt.Sprintf("unknown invite command %q", sub))
	}
}

func inviteCreate(ctx context.Context, svc inviter, appURL string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("invite create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	email := fs.String("email", "", "the invited e-mail address")
	note := fs.String("note", "", "a note for the operator")
	ttl := fs.Duration("ttl", invitation.DefaultTTL, "how long the invitation is valid")
	if err := fs.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if fs.NArg() != 0 || *email == "" {
		return usageError("invite create needs --email")
	}
	if appURL == "" {
		return errors.New("CALBRIDGE_APP_URL is required to print the link of an invitation")
	}
	created, err := svc.Create(ctx, *email, *note, *ttl)
	if err != nil {
		return explain(err)
	}
	_, _ = fmt.Fprintf(stdout, "%s\n", invitation.Link(appURL, created.Token))
	return nil
}

func inviteList(ctx context.Context, svc inviter, stdout io.Writer) error {
	list, err := svc.List(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tEMAIL\tNOTE\tSTATE\tEXPIRES")
	for _, i := range list {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", i.ID, i.Email, i.Note, i.State(now), i.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return w.Flush()
}

func inviteRevoke(ctx context.Context, svc inviter, text string, stdout io.Writer) error {
	id, err := uuid.Parse(text)
	if err != nil {
		return usageError("the ID is not a UUID")
	}
	if err := svc.Revoke(ctx, id); err != nil {
		return explain(err)
	}
	_, _ = fmt.Fprintf(stdout, "revoked %s\n", id)
	return nil
}

// explain turns the errors of the invitations into a message for the operator.
func explain(err error) error {
	switch {
	case errors.Is(err, invitation.ErrEmail):
		return usageError("the e-mail address is not valid")
	case errors.Is(err, invitation.ErrTTL):
		return usageError(fmt.Sprintf("--ttl must be between 1m and %s", invitation.MaxTTL))
	case errors.Is(err, invitation.ErrNote):
		return usageError("the note is too long")
	case errors.Is(err, invitation.ErrNotFound):
		return errors.New("there is no invitation with this ID")
	case errors.Is(err, invitation.ErrUsed):
		return errors.New("the invitation is already used")
	}
	return err
}
