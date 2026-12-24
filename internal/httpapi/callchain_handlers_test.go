// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"slices"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
)

func TestCallChainFilterCombinesThePrimaryIssueParameters(t *testing.T) {
	plural := []string{"MEDIA_NO_INBOUND_BEFORE_OPENING", "SIP_UPSTREAM_FAILURE"}
	singular := "QUEUE_NO_OFFER"
	filter := callChainFilter(api.ListCallChainParams{
		PrimaryIssueCodes: &plural,
		PrimaryIssueCode:  &singular,
	})
	want := append([]string(nil), plural...)
	want = append(want, singular)
	if !slices.Equal(filter.PrimaryIssueCodes, want) {
		t.Fatalf("primary issue codes = %v, want %v", filter.PrimaryIssueCodes, want)
	}
}
