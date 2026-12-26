-- SPDX-License-Identifier: Apache-2.0
-- name: ListHotels :many
SELECT * FROM hotels ORDER BY name, id;

-- name: GetHotel :one
SELECT * FROM hotels WHERE id = $1;

-- name: CreateHotel :one
INSERT INTO hotels (id, platform_id, name, client_id, client_secret)
VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: UpdateHotel :one
UPDATE hotels SET name = $2, client_id = $3, client_secret = $4, store_id = $5,
    scene_code = $6, case_type = $7, start_point_id = $8, start_point_name = $9,
    is_delivery_enabled = $10,
    delivery_enabled_at = CASE WHEN $10 THEN coalesce(delivery_enabled_at, clock_timestamp()) END,
    updated_at = clock_timestamp()
WHERE id = $1 AND updated_at = $11
RETURNING *;

-- name: DiscoverHotelDeliveries :execrows
INSERT INTO hotel_delivery_orders (call_id, hotel_id, flow_revision_id, room_number, remark,
    store_id, scene_code, case_type, start_point_id, start_point_name)
SELECT j.call_id, h.id, j.flow_revision_id, '', '',
       h.store_id, h.scene_code, h.case_type, h.start_point_id, h.start_point_name
FROM hotels h
JOIN callback_reconcile_jobs j ON j.completed_at >= h.delivery_enabled_at
JOIN call_platform_bindings b ON b.id = j.call_id AND b.platform_id = h.platform_id
JOIN cdrs c ON c.call_id = j.call_id
WHERE h.is_delivery_enabled AND c.ended_at >= h.delivery_enabled_at
  AND j.status = 'DONE' AND j.model_output IS NOT NULL AND j.flow_revision_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM callbacks cb WHERE cb.call_id = j.call_id AND btrim(cb.message) <> '')
  AND EXISTS (SELECT 1 FROM work_orders wo WHERE wo.call_id = j.call_id AND wo.category = 'DELIVERY')
  AND NOT EXISTS (SELECT 1 FROM hotel_delivery_orders o WHERE o.call_id = j.call_id)
ORDER BY j.completed_at, j.call_id
LIMIT 100
ON CONFLICT (call_id) DO NOTHING;

-- name: GetHotelDelivery :one
SELECT o.*, h.name AS hotel_name FROM hotel_delivery_orders o JOIN hotels h ON h.id = o.hotel_id
WHERE o.call_id = $1;

-- name: ListHotelDeliveries :many
SELECT o.*, h.name AS hotel_name FROM hotel_delivery_orders o JOIN hotels h ON h.id = o.hotel_id
WHERE (sqlc.narg('hotel_id')::uuid IS NULL OR o.hotel_id = sqlc.narg('hotel_id'))
  AND (sqlc.arg('status')::text = '' OR o.status = sqlc.arg('status'))
  AND o.created_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity')
  AND o.created_at < coalesce(sqlc.narg('to_at')::timestamptz, 'infinity')
ORDER BY o.created_at DESC, o.call_id DESC
LIMIT sqlc.arg('page_limit') OFFSET sqlc.arg('page_offset');

-- name: CountHotelDeliveries :one
SELECT count(*) FROM hotel_delivery_orders o
WHERE (sqlc.narg('hotel_id')::uuid IS NULL OR o.hotel_id = sqlc.narg('hotel_id'))
  AND (sqlc.arg('status')::text = '' OR o.status = sqlc.arg('status'))
  AND o.created_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity')
  AND o.created_at < coalesce(sqlc.narg('to_at')::timestamptz, 'infinity');

-- name: ClaimHotelDelivery :one
WITH candidate AS (
    SELECT call_id FROM hotel_delivery_orders
    WHERE status = 'PENDING' AND next_attempt_at <= now()
      AND (lease_until IS NULL OR lease_until <= now()) AND attempts < 3
    ORDER BY next_attempt_at, call_id FOR UPDATE SKIP LOCKED LIMIT 1
)
UPDATE hotel_delivery_orders o SET attempts = attempts + 1, lease_until = now() + interval '2 minutes',
    claim_token = sqlc.arg('claim_token'), updated_at = now()
FROM candidate WHERE o.call_id = candidate.call_id RETURNING o.*;

-- name: RecoverHotelDeliveries :execrows
UPDATE hotel_delivery_orders SET status = CASE WHEN status = 'SUBMITTING' THEN 'NEEDS_REVIEW' ELSE 'FAILED' END,
    reason = CASE WHEN status = 'SUBMITTING' THEN 'SUBMISSION_UNCERTAIN' ELSE 'WORKER_INTERRUPTED' END,
    claim_token = NULL, lease_until = NULL, updated_at = now()
WHERE lease_until <= now() AND (status = 'SUBMITTING' OR (status = 'PENDING' AND attempts >= 3));

-- name: SetHotelDeliveryPreparation :execrows
UPDATE hotel_delivery_orders SET status = sqlc.arg('status'), reason = sqlc.arg('reason'),
    next_attempt_at = now() + interval '30 seconds', claim_token = NULL, lease_until = NULL, updated_at = now()
WHERE call_id = sqlc.arg('call_id') AND claim_token = sqlc.arg('claim_token') AND status = 'PENDING';

-- name: SetHotelDeliveryWorkOrder :execrows
UPDATE hotel_delivery_orders SET room_number = sqlc.arg('room_number'), remark = sqlc.arg('remark'), updated_at = now()
WHERE call_id = sqlc.arg('call_id') AND claim_token = sqlc.arg('claim_token')
  AND status = 'PENDING' AND lease_until > now();

-- name: BeginHotelDeliverySubmission :execrows
UPDATE hotel_delivery_orders o SET status = 'SUBMITTING', end_point_id = sqlc.arg('end_point_id'), updated_at = now()
FROM hotels h WHERE o.call_id = sqlc.arg('call_id') AND o.claim_token = sqlc.arg('claim_token')
  AND o.status = 'PENDING' AND o.lease_until > now() AND o.hotel_id = h.id
  AND h.is_delivery_enabled AND h.updated_at = sqlc.arg('hotel_updated_at')
  AND h.delivery_enabled_at <= o.created_at
  AND (o.store_id, o.scene_code, o.case_type, o.start_point_id) =
      (h.store_id, h.scene_code, h.case_type, h.start_point_id);

-- name: FinishHotelDeliverySubmission :execrows
UPDATE hotel_delivery_orders SET status = sqlc.arg('status'), reason = sqlc.arg('reason'),
    vendor_order_id = sqlc.narg('vendor_order_id'), claim_token = NULL, lease_until = NULL, updated_at = now()
WHERE call_id = sqlc.arg('call_id') AND claim_token = sqlc.arg('claim_token') AND status = 'SUBMITTING';

-- name: LockKeenonOrder :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg('lock_key')::text, 0));

-- name: InsertKeenonOrderUpdate :execrows
INSERT INTO keenon_order_updates (hotel_id, nonce, vendor_order_id, order_status, is_at_pickup)
VALUES ($1,$2,$3,$4,$5) ON CONFLICT (hotel_id, nonce) DO NOTHING;

-- name: ListKeenonOrderUpdates :many
SELECT order_status, is_at_pickup FROM keenon_order_updates
WHERE hotel_id = $1 AND vendor_order_id = $2
ORDER BY id;

-- name: GetDeliveryByVendorOrder :one
SELECT * FROM hotel_delivery_orders WHERE hotel_id = $1 AND vendor_order_id = $2 FOR UPDATE;

-- name: SetHotelDeliveryStatus :exec
UPDATE hotel_delivery_orders SET status = $3, vendor_order_status = $4, updated_at = now()
WHERE hotel_id = $1 AND vendor_order_id = $2;

-- name: PurgeKeenonOrderUpdates :exec
DELETE FROM keenon_order_updates WHERE received_at < now() - interval '7 days';
