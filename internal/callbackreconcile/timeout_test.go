// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"testing"
	"time"
)

func TestReconciliationLeavesThirtySecondsForTheModel(t *testing.T) {
	if defaultTimeout != 30*time.Second {
		t.Fatalf("defaultTimeout = %s, want 30s", defaultTimeout)
	}
}
