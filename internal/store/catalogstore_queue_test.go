// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
)

// A queue's extension is part of what the operator edits. The UPDATE used to
// leave ext_number alone, so a PUT that changed only the number reported
// success and changed nothing (the extension a queue was created with was
// permanent, and the public 6xxx dialplan depends on being able to move one).
func TestUpdatingAQueueChangesItsExtension(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)

	in := catalog.NewQueue()
	in.Name = "ext_update_test"
	in.ExtNumber = "7004"
	created, err := st.Catalog().CreateQueue(ctx, in, 0, 0)
	if err != nil {
		t.Fatalf("create queue: %v", err)
	}

	// A PUT that leaves extNumber out keeps the current one; it must not
	// blank a column the queue cannot live without.
	created.ExtNumber = ""
	kept, err := st.Catalog().UpdateQueue(ctx, created)
	if err != nil {
		t.Fatalf("update queue without extNumber: %v", err)
	}
	if kept.ExtNumber != "7004" {
		t.Errorf("extension after omitted update = %q, want 7004", kept.ExtNumber)
	}

	kept.ExtNumber = "6000"
	updated, err := st.Catalog().UpdateQueue(ctx, kept)
	if err != nil {
		t.Fatalf("update queue: %v", err)
	}
	if updated.ExtNumber != "6000" {
		t.Errorf("extension = %q, want 6000", updated.ExtNumber)
	}
}
