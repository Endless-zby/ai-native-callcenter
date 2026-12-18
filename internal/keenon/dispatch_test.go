// SPDX-License-Identifier: Apache-2.0

package keenon

import (
	"crypto/sha256"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

func TestRoomMatchingPreservesLeadingZeroesAndRejectsDuplicates(t *testing.T) {
	points := []Point{{PointID: "front", PointName: "Front desk"}, {PointID: "room1", PointName: "0801"},
		{PointID: "room2", PointName: "801"}}
	if id, reason := matchRoom(points, "0801", "front"); id != "room1" || reason != "" {
		t.Fatalf("room selection = %q / %q", id, reason)
	}
	points = append(points, Point{PointID: "room3", PointName: "0801"})
	if id, reason := matchRoom(points, "0801", "front"); id != "" || reason != "ROOM_POINT_AMBIGUOUS" {
		t.Fatalf("duplicate room = %q / %q", id, reason)
	}
	if _, reason := matchRoom(points, "801", "missing"); reason != "PICKUP_POINT_MISSING" {
		t.Fatalf("missing pickup = %q", reason)
	}
}

// The document defines no signature to verify and no nonce to replay-check, so
// a body's own bytes are the identity of one push.
func TestCallbackFingerprintIdentifiesTheBody(t *testing.T) {
	queued := []byte(`{"orderNo":"16014290363287945","orderStatus":100}`)
	delivering := []byte(`{"orderNo":"16014290363287945","orderStatus":111}`)
	if CallbackFingerprint(queued) == CallbackFingerprint(delivering) {
		t.Fatal("two order statuses share one fingerprint")
	}
	if got, again := CallbackFingerprint(queued), CallbackFingerprint(append([]byte(nil), queued...)); got != again {
		t.Fatalf("a re-sent body changed its fingerprint: %s then %s", got, again)
	}
	if got := CallbackFingerprint(queued); len(got) != sha256.Size*2 {
		t.Fatalf("fingerprint is not a hex sha256: %q", got)
	}
}

func TestParseOrderUpdateReadsBothDocumentedShapes(t *testing.T) {
	flat := []byte(`{"orderNo":"20221229213425091","orderStatus":100,"logisticsList":[{"logisticsNo":"20221229213425612","cabin":1,"cabinType":1,"logisticsStatus":501}]}`)
	envelope := []byte(`{"bizType":"HotelOrderStatus","clientId":"tianmao","data":{"orderNo":"20221229213425091","orderStatus":100,"logisticsList":[{"logisticsNo":"20221229213425612","cabin":1,"cabinType":1,"logisticsStatus":501}]}}`)
	for name, body := range map[string][]byte{"flat": flat, "envelope": envelope} {
		update, err := ParseOrderUpdate(body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if update.OrderNo != "20221229213425091" || update.OrderStatus != 100 || update.AtPickup {
			t.Fatalf("%s: update = %+v", name, update)
		}
	}
	// Keenon's receipt carries the order id as text, but its siblings carry
	// identifiers as bare numbers; a number must not fail the callback.
	numeric := []byte(`{"orderNo":16014290363287945,"orderStatus":109,"logisticsList":[{"logisticsStatus":505}]}`)
	update, err := ParseOrderUpdate(numeric)
	if err != nil {
		t.Fatalf("numeric order number: %v", err)
	}
	if update.OrderNo != "16014290363287945" || update.OrderStatus != 109 || !update.AtPickup {
		t.Fatalf("numeric order number: update = %+v", update)
	}
}

func TestParseOrderUpdateRejectsWhatCannotAdvanceAnOrder(t *testing.T) {
	rejected := map[string]string{
		"empty body":         ``,
		"not json":           `orderNo=123`,
		"no order number":    `{"orderStatus":100}`,
		"blank order number": `{"orderNo":"  ","orderStatus":100}`,
		"non-text order id":  `{"orderNo":true,"orderStatus":100}`,
		"no status":          `{"orderNo":"123"}`,
		"zero status":        `{"orderNo":"123","orderStatus":0}`,
		"negative status":    `{"orderNo":"123","orderStatus":-1}`,
		"status above int32": `{"orderNo":"123","orderStatus":2147483648}`,
		"status as text":     `{"orderNo":"123","orderStatus":"100"}`,
	}
	for name, body := range rejected {
		if _, err := ParseOrderUpdate([]byte(body)); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func TestPickupAndRoomArrivalAreDistinct(t *testing.T) {
	if got := vendorStatus(109, true); got != "AT_PICKUP" {
		t.Fatalf("arrival at pickup = %s", got)
	}
	if got := vendorStatus(114, false); got != "AT_ROOM" {
		t.Fatalf("arrival at room = %s", got)
	}
	if rank("AT_PICKUP") >= rank("DELIVERING") || rank("AT_ROOM") >= rank("COMPLETED") ||
		rank("CANCELED") != rank("COMPLETED") {
		t.Fatal("regressive or conflicting terminal callbacks may replace the delivery state")
	}
}

func TestEarlyRepeatedAndOutOfOrderKeenonUpdatesAdvanceOnce(t *testing.T) {
	inbox := []queries.ListKeenonOrderUpdatesRow{
		{OrderStatus: 109, IsAtPickup: true},
		{OrderStatus: 100},
		{OrderStatus: 109, IsAtPickup: true},
		{OrderStatus: 111},
		{OrderStatus: 110},
		{OrderStatus: 180},
		{OrderStatus: 114},
	}
	status, raw := newestOrderStatus("SUBMITTED", nil, inbox)
	if status != "COMPLETED" || raw == nil || *raw != 180 {
		t.Fatalf("replayed inbox left status %s, vendor code %v", status, raw)
	}
	again, repeated := newestOrderStatus(status, raw, inbox)
	if again != status || repeated != raw {
		t.Fatal("replaying settled updates changed the order")
	}
}
