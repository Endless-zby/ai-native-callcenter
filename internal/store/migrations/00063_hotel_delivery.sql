-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
CREATE TABLE hotels (
    id uuid PRIMARY KEY,
    platform_id text NOT NULL UNIQUE CHECK (char_length(platform_id) BETWEEN 1 AND 128),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    client_id text NOT NULL UNIQUE CHECK (client_id <> ''),
    client_secret text NOT NULL CHECK (client_secret <> ''),
    store_id text NOT NULL DEFAULT '',
    scene_code text NOT NULL DEFAULT '',
    case_type text NOT NULL DEFAULT '',
    start_point_id text NOT NULL DEFAULT '',
    start_point_name text NOT NULL DEFAULT '',
    is_delivery_enabled boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT is_delivery_enabled OR (store_id <> '' AND scene_code <> '' AND start_point_id <> ''))
);

CREATE TABLE hotel_delivery_orders (
    call_id uuid PRIMARY KEY REFERENCES callback_reconcile_jobs(call_id),
    hotel_id uuid NOT NULL REFERENCES hotels(id),
    flow_revision_id uuid NOT NULL,
    room_number text NOT NULL,
    remark text NOT NULL,
    store_id text NOT NULL,
    scene_code text NOT NULL,
    case_type text NOT NULL,
    start_point_id text NOT NULL,
    start_point_name text NOT NULL,
    end_point_id text NOT NULL DEFAULT '',
    vendor_order_id text,
    vendor_order_status integer,
    status text NOT NULL DEFAULT 'PENDING' CHECK (status IN (
        'PENDING', 'SUBMITTING', 'SUBMITTED', 'QUEUED', 'GOING_TO_PICKUP',
        'AT_PICKUP', 'WAITING_FOR_DELIVERY', 'DELIVERING', 'AT_ROOM',
        'COMPLETED', 'FAILED', 'CANCELED', 'NEEDS_REVIEW', 'SKIPPED'
    )),
    reason text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_until timestamptz,
    claim_token uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (hotel_id, vendor_order_id)
);
CREATE INDEX hotel_delivery_orders_created ON hotel_delivery_orders (created_at DESC, call_id DESC);
CREATE INDEX hotel_delivery_orders_hotel_created ON hotel_delivery_orders (hotel_id, created_at DESC, call_id DESC);
CREATE INDEX hotel_delivery_orders_work ON hotel_delivery_orders (next_attempt_at) WHERE status IN ('PENDING', 'SUBMITTING');

CREATE TABLE keenon_order_updates (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    hotel_id uuid NOT NULL REFERENCES hotels(id),
    nonce text NOT NULL,
    vendor_order_id text NOT NULL,
    order_status integer NOT NULL,
    is_at_pickup boolean NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (hotel_id, nonce)
);
CREATE INDEX keenon_order_updates_order ON keenon_order_updates (hotel_id, vendor_order_id, id);

-- +goose Down
DROP TABLE keenon_order_updates;
DROP TABLE hotel_delivery_orders;
DROP TABLE hotels;
