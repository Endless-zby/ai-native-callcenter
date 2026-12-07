// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

type fakeQuotaMeter struct {
	tokens   int
	refusals int
}

func (m *fakeQuotaMeter) TokensUsed(n int) { m.tokens += n }
func (m *fakeQuotaMeter) QuotaRefused()    { m.refusals++ }

func TestAccountQuotaMeterAttributesTokens(t *testing.T) {
	base := &fakeQuotaMeter{}
	var accountID string
	var recorded int
	meter := accountQuotaMeter{
		base: base, accountID: "account-1",
		record: func(id, callID string, n int) { accountID, recorded = id, n },
	}
	meter.TokensUsed(123)
	meter.QuotaRefused()
	if base.tokens != 123 || base.refusals != 1 {
		t.Fatalf("base meter = %+v", base)
	}
	if accountID != "account-1" || recorded != 123 {
		t.Fatalf("attribution = %q %d", accountID, recorded)
	}
}
