// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/account"
)

// accountService is what the command needs of the accounts.
type accountService interface {
	Delete(ctx context.Context, accountID uuid.UUID) error
	Export(ctx context.Context, accountID uuid.UUID) (account.Export, error)
}

var _ accountService = (*account.Service)(nil)

// runAccount runs `account export ID` and `account delete ID --yes`. The export goes to stdout
// as JSON, and nothing else does.
func runAccount(ctx context.Context, svc accountService, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return usageError("account needs export or delete")
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "export":
		if len(args) != 1 {
			return usageError("account export takes one ID")
		}
		id, err := parseAccountID(args[0])
		if err != nil {
			return err
		}
		return accountExport(ctx, svc, id, stdout)
	case "delete":
		return accountDelete(ctx, svc, args, stdout)
	default:
		return usageError(fmt.Sprintf("unknown account command %q", sub))
	}
}

func parseAccountID(text string) (uuid.UUID, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil, usageError("the ID is not a UUID")
	}
	return id, nil
}

func accountExport(ctx context.Context, svc accountService, id uuid.UUID, stdout io.Writer) error {
	data, err := svc.Export(ctx, id)
	if err != nil {
		return explainAccount(err)
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(data)
}

func accountDelete(ctx context.Context, svc accountService, args []string, stdout io.Writer) error {
	// The ID comes first, the flag after it, so a flag set that stops at the first argument
	// would not see --yes. Parse the ID off the front.
	if len(args) == 0 {
		return usageError("account delete takes one ID and --yes")
	}
	text, rest := args[0], args[1:]
	fs := flag.NewFlagSet("account delete", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	yes := fs.Bool("yes", false, "confirm the deletion")
	if err := fs.Parse(rest); err != nil {
		return usageError(err.Error())
	}
	if fs.NArg() != 0 {
		return usageError("account delete takes one ID and --yes")
	}
	id, err := parseAccountID(text)
	if err != nil {
		return err
	}
	if !*yes {
		return usageError("account delete needs --yes: it deletes the account and its data for good")
	}
	if err := svc.Delete(ctx, id); err != nil {
		return explainAccount(err)
	}
	_, _ = fmt.Fprintf(stdout, "deleted %s\n", id)
	return nil
}

// explainAccount turns the errors of the accounts into a message for the operator.
func explainAccount(err error) error {
	if errors.Is(err, account.ErrNotFound) {
		return errors.New("there is no account with this ID")
	}
	if errors.Is(err, account.ErrConnected) {
		return errors.New("the account still has connected calendar accounts or copies in target calendars: disconnect them first")
	}
	return err
}
