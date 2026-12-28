// SPDX-License-Identifier: Elastic-2.0

package problem

import "testing"

func TestTargetNotWritable(t *testing.T) {
	if ErrTargetNotWritable.Title != "Calbridge cannot write the target calendar" || ErrTargetNotWritable.Code != "target_not_writable" {
		t.Errorf("unexpected problem: %+v", ErrTargetNotWritable)
	}
}
