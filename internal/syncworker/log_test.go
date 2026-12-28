// SPDX-License-Identifier: Elastic-2.0

package syncworker

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

func TestDatabaseDiagnostics(t *testing.T) {
	t.Parallel()
	calendar := uuid.New()
	for _, local := range []bool{false, true} {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		err := &databaseError{operation: "save the run state", local: local, cause: fmt.Errorf("query: %w", &pgconn.PgError{Code: "40001", Message: "private detail"})}
		DatabaseLogger(logger, err, calendar).ErrorContext(t.Context(), "push trigger database error")
		line := buf.String()
		if !strings.Contains(line, `"operation":"save the run state"`) || !strings.Contains(line, `"sqlstate":"40001"`) ||
			strings.Contains(line, "private detail") != local || strings.Contains(line, calendar.String()) != local {
			t.Errorf("local=%v: %s", local, line)
		}
	}
}

func TestUncodedPassDiagnostics(t *testing.T) {
	t.Parallel()
	share := uuid.New()
	for _, id := range []*uuid.UUID{nil, &share} {
		var buf bytes.Buffer
		p := Passer{Logger: slog.New(slog.NewJSONHandler(&buf, nil))}
		p.log(t.Context(), sqlcgen.Connection{ShareID: id}, syncengine.Result{}, false, errors.New("private detail"), 0)
		line := buf.String()
		if !strings.Contains(line, `"code":"internal"`) || strings.Contains(line, "private detail") != (id == nil) {
			t.Errorf("share=%v: %s", id, line)
		}
	}
}
