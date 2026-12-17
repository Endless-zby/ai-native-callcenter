// SPDX-License-Identifier: Apache-2.0

package keenon

import (
	"crypto/md5"
	"encoding/hex"
	"strconv"
	"testing"
	"time"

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

func TestKeenonSignatureIsBoundToHotelAndRawBody(t *testing.T) {
	now := time.UnixMilli(1640995200000)
	stamp := strconv.FormatInt(now.UnixMilli(), 10)
	raw := []byte("{ \"orderNo\": \"123\", \"orderStatus\": 109 }")
	const nonce, secret = "abc123def456", "fake-test-secret"
	rawDigest := md5.Sum([]byte("body=" + string(raw) + "&nonce=" + nonce + "&timestamp=" + stamp + "&" + secret))
	signature := hex.EncodeToString(rawDigest[:])
	if !IsValidSignature(now, secret, stamp, nonce, signature, raw) {
		t.Fatal("documented signature was rejected")
	}
	if IsValidSignature(now, "another-hotel", stamp, nonce, signature, raw) {
		t.Fatal("signature authenticated another hotel")
	}
	if IsValidSignature(now, secret, stamp, nonce, signature, []byte("{\"orderNo\":\"123\",\"orderStatus\":109}")) {
		t.Fatal("signature authenticated a changed body")
	}
	if IsValidSignature(now.Add(6*time.Minute), secret, stamp, nonce, signature, raw) {
		t.Fatal("signature outside the timestamp window was accepted")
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
