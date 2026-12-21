// SPDX-License-Identifier: Elastic-2.0

package syncworker_test

import (
	"os"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}
