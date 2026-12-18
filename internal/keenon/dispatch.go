// SPDX-License-Identifier: Apache-2.0

package keenon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rasonyang/ai-native-callcenter/internal/rclaw"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

type DeliveryReviewer interface {
	DeliveryEligible(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) (bool, error)
}

type WorkOrderLedger interface {
	GetCDR(context.Context, uuid.UUID) (store.CDR, error)
	ListCallbackMessagesForCall(context.Context, uuid.UUID) ([]string, error)
}

type Dispatch struct {
	client     *Client
	pool       *pgxpool.Pool
	q          *queries.Queries
	ledger     WorkOrderLedger
	workOrders *rclaw.WorkOrders
	reviewer   DeliveryReviewer
	log        *slog.Logger
}

func NewDispatch(client *Client, pool *pgxpool.Pool, ledger WorkOrderLedger, workOrders *rclaw.WorkOrders, reviewer DeliveryReviewer, log *slog.Logger) *Dispatch {
	return &Dispatch{client: client, pool: pool, q: queries.New(pool), ledger: ledger, workOrders: workOrders, reviewer: reviewer, log: log}
}

func (d *Dispatch) Queries() *queries.Queries { return d.q }
func (d *Dispatch) Client() *Client           { return d.client }

func CredentialsFor(hotel queries.Hotel) Credentials {
	return Credentials{ClientID: hotel.ClientID, ClientSecret: hotel.ClientSecret}
}

func (d *Dispatch) Run(ctx context.Context) {
	d.log.InfoContext(ctx, LogPrefix+"delivery worker started")
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	purge := time.NewTicker(time.Hour)
	defer purge.Stop()
	for ctx.Err() == nil {
		d.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-purge.C:
			if err := d.q.PurgeKeenonOrderUpdates(ctx); err != nil && ctx.Err() == nil {
				d.log.WarnContext(ctx, LogPrefix+"could not purge callback history", ErrorAttrs(err))
			}
		}
	}
}

func (d *Dispatch) drain(ctx context.Context) {
	if count, err := d.q.DiscoverHotelDeliveries(ctx); err != nil && ctx.Err() == nil {
		d.log.ErrorContext(ctx, LogPrefix+"could not enqueue reconciled calls", ErrorAttrs(err))
	} else if count > 0 {
		d.log.InfoContext(ctx, LogPrefix+"enqueued delivery orders", "count", count)
	}
	if count, err := d.q.RecoverHotelDeliveries(ctx); err != nil {
		if ctx.Err() == nil {
			d.log.ErrorContext(ctx, LogPrefix+"could not recover expired delivery orders", ErrorAttrs(err))
		}
		return
	} else if count > 0 {
		d.log.WarnContext(ctx, LogPrefix+"recovered expired delivery orders", "count", count)
	}
	for range 10 {
		token := uuid.New()
		order, err := d.q.ClaimHotelDelivery(ctx, &token)
		if errors.Is(err, pgx.ErrNoRows) || ctx.Err() != nil {
			return
		}
		if err != nil {
			d.log.ErrorContext(ctx, LogPrefix+"could not claim delivery order", ErrorAttrs(err))
			return
		}
		d.dispatch(ctx, order)
	}
}

func (d *Dispatch) dispatch(parent context.Context, order queries.HotelDeliveryOrder) {
	ctx, cancel := context.WithTimeout(WithLogContext(parent, order.HotelID, order.CallID), 75*time.Second)
	defer cancel()
	log := d.orderLogger(order)
	log.InfoContext(ctx, LogPrefix+"preparing delivery order", "storeId", order.StoreID, "sceneCode", order.SceneCode,
		"caseType", order.CaseType, "startPoint", order.StartPointID)

	hotel, err := d.q.GetHotel(ctx, order.HotelID)
	if err != nil {
		d.retry(parent, order, "HOTEL_LOOKUP_FAILED", err)
		return
	}
	if !hotel.IsDeliveryEnabled || order.CreatedAt.Time.Before(hotel.DeliveryEnabledAt.Time) {
		d.preparation(parent, order, "SKIPPED", "DELIVERY_DISABLED")
		return
	}
	if order.StoreID != hotel.StoreID || order.SceneCode != hotel.SceneCode ||
		order.CaseType != hotel.CaseType || order.StartPointID != hotel.StartPointID {
		d.preparation(parent, order, "SKIPPED", "CONFIGURATION_CHANGED")
		return
	}
	cdr, err := d.ledger.GetCDR(ctx, order.CallID)
	if err != nil {
		d.retry(parent, order, "READ_CDR_FAILED", err)
		return
	}
	if cdr.FlowID == nil {
		d.preparation(parent, order, "SKIPPED", "NO_CONFIRMED_DELIVERABLE")
		return
	}
	if order.Remark == "" && !d.prepareWorkOrder(ctx, parent, hotel.PlatformID, cdr, &order) {
		return
	}
	eligible, err := d.reviewer.DeliveryEligible(ctx, order.CallID, *cdr.FlowID, order.FlowRevisionID, order.Remark)
	if err != nil {
		d.retry(parent, order, "DELIVERY_REVIEW_FAILED", err)
		return
	}
	if !eligible {
		d.preparation(parent, order, "SKIPPED", "NO_CONFIRMED_DELIVERABLE")
		return
	}
	log.InfoContext(ctx, LogPrefix+"delivery eligibility confirmed", "flowRevisionId", order.FlowRevisionID)

	cred := CredentialsFor(hotel)
	points, err := d.client.Points(ctx, cred, order.SceneCode, order.CaseType)
	if err != nil {
		d.retry(parent, order, "POINT_LOOKUP_FAILED", err)
		return
	}
	endPoint, reason := matchRoom(points, order.RoomNumber, order.StartPointID)
	if reason != "" {
		d.preparation(parent, order, "SKIPPED", reason)
		return
	}
	access, err := d.client.Prepare(ctx, cred)
	if err != nil {
		d.retry(parent, order, "TOKEN_EXCHANGE_FAILED", err)
		return
	}
	if ctx.Err() != nil {
		d.retry(parent, order, "PREPARATION_TIMEOUT", ctx.Err())
		return
	}
	begun, err := d.q.BeginHotelDeliverySubmission(ctx, queries.BeginHotelDeliverySubmissionParams{
		EndPointID: endPoint, CallID: order.CallID, ClaimToken: order.ClaimToken, HotelUpdatedAt: hotel.UpdatedAt,
	})
	if err != nil {
		log.ErrorContext(ctx, LogPrefix+"could not record delivery submission", ErrorAttrs(err))
		return
	}
	if begun != 1 {
		d.preparation(parent, order, "SKIPPED", "CONFIGURATION_CHANGED")
		return
	}
	log.InfoContext(ctx, LogPrefix+"room point matched and submission recorded",
		"roomNumber", order.RoomNumber, "startPoint", order.StartPointID, "endPoint", endPoint)
	vendorID, err := d.client.CreateOrder(ctx, access, Order{
		StoreID: order.StoreID, StartPoint: order.StartPointID, EndPoint: endPoint, EndPointName: order.RoomNumber, Remark: order.Remark,
	})
	finish := queries.FinishHotelDeliverySubmissionParams{CallID: order.CallID, ClaimToken: order.ClaimToken}
	switch {
	case errors.Is(err, ErrRejected):
		finish.Status, finish.Reason = "FAILED", "VENDOR_REJECTED"
	case err != nil:
		finish.Status, finish.Reason = "NEEDS_REVIEW", "SUBMISSION_UNCERTAIN"
	default:
		finish.Status, finish.VendorOrderID = "SUBMITTED", &vendorID
	}
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer stop()
	updated, saveErr := d.finish(saveCtx, order.HotelID, finish)
	if saveErr != nil {
		log.ErrorContext(saveCtx, LogPrefix+"could not store submission result", "vendorOrderId", vendorID,
			"status", finish.Status, "reason", finish.Reason, ErrorAttrs(saveErr))
		return
	}
	if !updated {
		log.WarnContext(saveCtx, LogPrefix+"submission result not applied after claim expired", "vendorOrderId", vendorID,
			"status", finish.Status, "reason", finish.Reason)
		return
	}
	if err != nil {
		log.WarnContext(saveCtx, LogPrefix+"delivery submission did not complete", "status", finish.Status,
			"reason", finish.Reason, ErrorAttrs(err))
		return
	}
	log.InfoContext(saveCtx, LogPrefix+"delivery submission saved", "vendorOrderId", vendorID, "status", finish.Status)
}

func (d *Dispatch) orderLogger(order queries.HotelDeliveryOrder) *slog.Logger {
	return d.log.With("hotelId", order.HotelID, "callId", order.CallID, "attempt", order.Attempts)
}

func (d *Dispatch) prepareWorkOrder(ctx, parent context.Context, platformID string, cdr store.CDR, order *queries.HotelDeliveryOrder) bool {
	messages, err := d.ledger.ListCallbackMessagesForCall(ctx, order.CallID)
	if err != nil {
		d.retry(parent, *order, "READ_CALLBACKS_FAILED", err)
		return false
	}
	room, remark, count, reason := d.workOrders.Prepare(platformID, cdr, messages)
	if reason != "" {
		d.preparation(parent, *order, "SKIPPED", reason)
		return false
	}
	updated, err := d.q.SetHotelDeliveryWorkOrder(ctx, queries.SetHotelDeliveryWorkOrderParams{
		CallID: order.CallID, ClaimToken: order.ClaimToken, RoomNumber: room, Remark: remark,
	})
	if err != nil {
		d.orderLogger(*order).ErrorContext(ctx, LogPrefix+"could not store work order", ErrorAttrs(err))
		return false
	}
	if updated != 1 {
		return false
	}
	order.RoomNumber, order.Remark = room, remark
	d.orderLogger(*order).InfoContext(ctx, LogPrefix+"work order prepared", "roomNumber", room, "messageCount", count,
		"remarkBytes", len(remark))
	return true
}

func matchRoom(points []Point, room, startID string) (string, string) {
	ids := 0
	startMatches := 0
	var destination string
	for _, point := range points {
		if point.PointID == startID {
			startMatches++
		}
		if point.PointName == room {
			ids++
			destination = point.PointID
		}
	}
	switch {
	case startMatches == 0:
		return "", "PICKUP_POINT_MISSING"
	case startMatches > 1:
		return "", "PICKUP_POINT_AMBIGUOUS"
	case ids == 0:
		return "", "ROOM_POINT_MISSING"
	case ids != 1:
		return "", "ROOM_POINT_AMBIGUOUS"
	case destination == "":
		return "", "ROOM_POINT_MISSING"
	case destination == startID:
		return "", "ROOM_IS_PICKUP_POINT"
	default:
		return destination, ""
	}
}

func (d *Dispatch) retry(ctx context.Context, order queries.HotelDeliveryOrder, reason string, err error) {
	status := "PENDING"
	if order.Attempts >= 3 {
		status = "FAILED"
	}
	d.orderLogger(order).WarnContext(ctx, LogPrefix+"delivery preparation failed", "status", status, "reason", reason, ErrorAttrs(err))
	d.preparation(ctx, order, status, reason)
}

func (d *Dispatch) preparation(parent context.Context, order queries.HotelDeliveryOrder, status, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	updated, err := d.q.SetHotelDeliveryPreparation(ctx, queries.SetHotelDeliveryPreparationParams{
		CallID: order.CallID, ClaimToken: order.ClaimToken, Status: status, Reason: reason,
	})
	if err != nil {
		d.orderLogger(order).ErrorContext(ctx, LogPrefix+"could not record delivery preparation status",
			"status", status, "reason", reason, ErrorAttrs(err))
	} else if updated == 1 && status == "SKIPPED" {
		d.orderLogger(order).InfoContext(ctx, LogPrefix+"delivery skipped", "status", status, "reason", reason,
			"roomNumber", order.RoomNumber)
	}
}

func (d *Dispatch) finish(ctx context.Context, hotelID uuid.UUID, finish queries.FinishHotelDeliverySubmissionParams) (bool, error) {
	if finish.VendorOrderID == nil {
		updated, err := d.q.FinishHotelDeliverySubmission(ctx, finish)
		return updated == 1, err
	}
	var saved bool
	var outcome orderUpdateOutcome
	err := d.withOrderLock(ctx, hotelID, *finish.VendorOrderID, func(q *queries.Queries) error {
		updated, err := q.FinishHotelDeliverySubmission(ctx, finish)
		if err != nil || updated == 0 {
			return err
		}
		saved = true
		outcome, err = applyOrderUpdates(ctx, q, hotelID, *finish.VendorOrderID)
		return err
	})
	if err == nil && outcome.changed {
		d.log.InfoContext(ctx, LogPrefix+"applied buffered callbacks after submission", "hotelId", hotelID,
			"callId", finish.CallID, "vendorOrderId", *finish.VendorOrderID, "status", outcome.status,
			"vendorOrderStatus", outcome.vendorStatus)
	}
	return saved, err
}

// pickupLogisticsStatus is the logistics state Keenon reports when the robot
// has reached the point where the goods are handed over ("到达放物点").
const pickupLogisticsStatus = 505

// CallbackFingerprint is the identity of one pushed callback: the hash of its
// raw body. Keenon's interface document defines no signature and no nonce for
// the callbacks it pushes, so the body is the only thing that tells one push
// from another. A re-sent body collapses into the record it already has, while
// each new order status carries different bytes and is recorded. Replays are
// harmless even when they are stored twice: newestOrderStatus keeps the highest
// rank.
func CallbackFingerprint(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// OrderUpdate is an order status as Keenon pushes it, with the shapes the
// interface document uses already reduced to one.
type OrderUpdate struct {
	OrderNo     string
	OrderStatus int32
	AtPickup    bool
}

// ParseOrderUpdate reads a pushed callback body. The document shows this
// callback flat and its siblings of the same family inside a `data` envelope,
// so both shapes are read. An order number that arrives as a bare JSON number
// is read as its digits instead of failing the whole callback.
func ParseOrderUpdate(body []byte) (OrderUpdate, error) {
	var envelope struct {
		OrderNo json.RawMessage `json:"orderNo"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return OrderUpdate{}, errors.New("callback body is not JSON")
	}
	payload := body
	if isEmptyJSON(envelope.OrderNo) && !isEmptyJSON(envelope.Data) {
		payload = envelope.Data
	}
	var fields struct {
		OrderNo       json.RawMessage `json:"orderNo"`
		OrderStatus   json.RawMessage `json:"orderStatus"`
		LogisticsList json.RawMessage `json:"logisticsList"`
	}
	if err := json.Unmarshal(payload, &fields); err != nil {
		return OrderUpdate{}, errors.New("callback payload is not an order status")
	}
	orderNo, err := orderNumber(fields.OrderNo)
	if err != nil {
		return OrderUpdate{}, err
	}
	status, err := orderStatusCode(fields.OrderStatus)
	if err != nil {
		return OrderUpdate{}, err
	}
	return OrderUpdate{OrderNo: orderNo, OrderStatus: status, AtPickup: atPickupPoint(fields.LogisticsList)}, nil
}

func isEmptyJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || string(trimmed) == "null"
}

// orderNumber accepts the order id as text, which is how Keenon's own receipt
// carries it, and as a bare number, which is how the callback's siblings carry
// their identifiers.
func orderNumber(raw json.RawMessage) (string, error) {
	if isEmptyJSON(raw) {
		return "", errors.New("orderNo is missing")
	}
	var number string
	if trimmed := bytes.TrimSpace(raw); trimmed[0] == '"' {
		if err := json.Unmarshal(raw, &number); err != nil {
			return "", errors.New("orderNo is not an order id")
		}
	} else {
		var digits json.Number
		if err := json.Unmarshal(raw, &digits); err != nil {
			return "", errors.New("orderNo is not an order id")
		}
		number = digits.String()
	}
	if number == "" || strings.TrimSpace(number) != number || len(number) > 128 || strings.ContainsRune(number, 0) {
		return "", errors.New("orderNo is not an order id")
	}
	return number, nil
}

func orderStatusCode(raw json.RawMessage) (int32, error) {
	var code int64
	if isEmptyJSON(raw) || json.Unmarshal(raw, &code) != nil || code < 1 || code > math.MaxInt32 {
		return 0, errors.New("orderStatus is not an order status code")
	}
	return int32(code), nil
}

func atPickupPoint(raw json.RawMessage) bool {
	var items []struct {
		LogisticsStatus int32 `json:"logisticsStatus"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		if item.LogisticsStatus == pickupLogisticsStatus {
			return true
		}
	}
	return false
}

// RecordUpdate stores one pushed order status and applies it. fingerprint is
// the callback's identity: a body that was already recorded is acknowledged
// without applying anything, so a vendor retry changes nothing.
func (d *Dispatch) RecordUpdate(ctx context.Context, hotelID uuid.UUID, fingerprint, orderID string, code int32, atPickup bool) error {
	log := d.log.With("hotelId", hotelID, "vendorOrderId", orderID, "orderStatus", code, "isAtPickup", atPickup)
	var inserted int64
	var outcome orderUpdateOutcome
	err := d.withOrderLock(ctx, hotelID, orderID, func(q *queries.Queries) error {
		var err error
		inserted, err = q.InsertKeenonOrderUpdate(ctx, queries.InsertKeenonOrderUpdateParams{
			HotelID: hotelID, Nonce: fingerprint, VendorOrderID: orderID, OrderStatus: code, IsAtPickup: atPickup,
		})
		if err != nil {
			return err
		}
		outcome, err = applyOrderUpdates(ctx, q, hotelID, orderID)
		return err
	})
	if err != nil {
		log.ErrorContext(ctx, LogPrefix+"could not persist Keenon callback", "httpStatus", 503, ErrorAttrs(err))
		return err
	}
	event := "callback stored without a matching order"
	switch {
	case outcome.changed:
		event = "callback updated delivery status"
	case inserted == 0:
		event = "duplicate callback acknowledged"
	case outcome.callID != uuid.Nil:
		event = "callback left delivery status unchanged"
	}
	log.InfoContext(ctx, LogPrefix+event, "httpStatus", 200, "callId", outcome.callID, "status", outcome.status,
		"vendorOrderStatus", outcome.vendorStatus)
	return nil
}

func (d *Dispatch) withOrderLock(ctx context.Context, hotelID uuid.UUID, orderID string, action func(*queries.Queries) error) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.q.WithTx(tx)
	if err := q.LockKeenonOrder(ctx, "keenon:"+hotelID.String()+":"+orderID); err != nil {
		return err
	}
	if err := action(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type orderUpdateOutcome struct {
	callID       uuid.UUID
	status       string
	vendorStatus *int32
	changed      bool
}

func applyOrderUpdates(ctx context.Context, q *queries.Queries, hotelID uuid.UUID, orderID string) (orderUpdateOutcome, error) {
	order, err := q.GetDeliveryByVendorOrder(ctx, queries.GetDeliveryByVendorOrderParams{HotelID: hotelID, VendorOrderID: &orderID})
	if errors.Is(err, pgx.ErrNoRows) {
		return orderUpdateOutcome{}, nil
	}
	if err != nil {
		return orderUpdateOutcome{}, err
	}
	updates, err := q.ListKeenonOrderUpdates(ctx, queries.ListKeenonOrderUpdatesParams{HotelID: hotelID, VendorOrderID: orderID})
	if err != nil {
		return orderUpdateOutcome{}, err
	}
	status, raw := newestOrderStatus(order.Status, order.VendorOrderStatus, updates)
	outcome := orderUpdateOutcome{callID: order.CallID, status: status, vendorStatus: raw}
	if status == order.Status && (raw == order.VendorOrderStatus || (raw != nil && order.VendorOrderStatus != nil && *raw == *order.VendorOrderStatus)) {
		return outcome, nil
	}
	outcome.changed = true
	return outcome, q.SetHotelDeliveryStatus(ctx, queries.SetHotelDeliveryStatusParams{
		HotelID: hotelID, VendorOrderID: &orderID, Status: status, VendorOrderStatus: raw,
	})
}

func newestOrderStatus(status string, raw *int32, updates []queries.ListKeenonOrderUpdatesRow) (string, *int32) {
	for _, update := range updates {
		next := vendorStatus(update.OrderStatus, update.IsAtPickup)
		if next == "" {
			if raw == nil {
				raw = &update.OrderStatus
			}
			continue
		}
		if rank(next) > rank(status) {
			status, raw = next, &update.OrderStatus
		}
	}
	return status, raw
}

func vendorStatus(code int32, atPickup bool) string {
	switch code {
	case 100:
		return "QUEUED"
	case 109:
		if atPickup {
			return "AT_PICKUP"
		}
		return "GOING_TO_PICKUP"
	case 110:
		return "WAITING_FOR_DELIVERY"
	case 111:
		return "DELIVERING"
	case 114:
		return "AT_ROOM"
	case 180:
		return "COMPLETED"
	case 190:
		return "FAILED"
	case 193, 390:
		return "CANCELED"
	default:
		return ""
	}
}

func rank(status string) int {
	if status == "FAILED" || status == "CANCELED" || status == "COMPLETED" {
		return 9
	}
	return statusRanks[status]
}

var statusRanks = map[string]int{"QUEUED": 1, "GOING_TO_PICKUP": 2, "AT_PICKUP": 3,
	"WAITING_FOR_DELIVERY": 4, "DELIVERING": 5, "AT_ROOM": 6}
