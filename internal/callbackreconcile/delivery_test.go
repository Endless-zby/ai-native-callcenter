// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import "testing"

func TestDeliveryValidationRequiresEvidenceInBothTheCallAndWorkOrder(t *testing.T) {
	customers := map[int]string{7: "请送两瓶水，也帮我看一下空调"}
	allowed := []string{"矿泉水"}
	workOrder := "1. 送两瓶矿泉水\n2. 空调不制冷"
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"customer and work order", `{"items":[{"item":"矿泉水","customerSeq":7,"customerExcerpt":"请送两瓶水","workOrderExcerpt":"送两瓶矿泉水"}]}`, true},
		{"no delivery", `{"items":[]}`, false},
		{"wrong transcript line", `{"items":[{"item":"矿泉水","customerSeq":8,"customerExcerpt":"请送两瓶水","workOrderExcerpt":"送两瓶矿泉水"}]}`, false},
		{"not on the list", `{"items":[{"item":"可乐","customerSeq":7,"customerExcerpt":"请送两瓶水","workOrderExcerpt":"送两瓶矿泉水"}]}`, false},
		{"not in order", `{"items":[{"item":"矿泉水","customerSeq":7,"customerExcerpt":"请送两瓶水","workOrderExcerpt":"三瓶矿泉水"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateDeliveryEvidence(tc.raw, workOrder, allowed, customers)
			if err != nil || got != tc.want {
				t.Fatalf("eligible = %t, %v; want %t", got, err, tc.want)
			}
		})
	}
}
