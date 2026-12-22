-- SPDX-License-Identifier: Apache-2.0

-- Work orders are reconstructed from a finished call's callbacks.  They keep
-- the callback shape, but are independent rows and may outnumber the
-- callbacks they came from.  The callback status column is reserved and is
-- deliberately nullable and unused.

-- +goose Up
CREATE TABLE work_orders (
    id                    uuid PRIMARY KEY,
    call_id               uuid NOT NULL,
    queue_id              uuid,
    phone_number          text NOT NULL,
    message               text NOT NULL CHECK (btrim(message) <> ''),
    category              varchar(32) NOT NULL CHECK (category IN (
        'DELIVERY', 'ROOM_SERVICE', 'FACILITY_REPAIR', 'COMPLAINT',
        'BOOKING_INQUIRY', 'OTHER'
    )),
    status                varchar(16),
    task_status           varchar(24) NOT NULL DEFAULT 'PENDING_RECEIPT' CHECK (task_status IN (
        'PENDING_RECEIPT', 'IN_PROGRESS', 'DONE', 'EXCEPTION'
    )),
    robot_delivery_status varchar(24) CHECK (robot_delivery_status IN (
        'PENDING', 'SUBMITTING', 'SUBMITTED', 'QUEUED', 'GOING_TO_PICKUP',
        'AT_PICKUP', 'WAITING_FOR_DELIVERY', 'DELIVERING', 'AT_ROOM',
        'COMPLETED', 'FAILED', 'CANCELED', 'NEEDS_REVIEW', 'SKIPPED'
    )),
    created_at            timestamptz NOT NULL DEFAULT now(),
    handled_by            uuid,
    handled_at            timestamptz,
    last_attempt_call_id  uuid,
    last_attempt_at       timestamptz,
    last_attempt_status   varchar(16)
);

CREATE INDEX idx_work_orders_created ON work_orders (created_at DESC, id DESC);
CREATE INDEX idx_work_orders_category_created ON work_orders (category, created_at DESC, id DESC);
CREATE INDEX idx_work_orders_task_status_created ON work_orders (task_status, created_at DESC, id DESC);

-- One durable generation job per finished call.  It is both the queue and the
-- call-level holder of the task status, so a status callback that arrives
-- while the model is still running is inherited by the rows it creates.
CREATE TABLE work_order_generation_jobs (
    call_id          uuid PRIMARY KEY,
    status           varchar(16) NOT NULL DEFAULT 'PENDING' CHECK (
        status IN ('PENDING', 'RUNNING', 'RETRY', 'DONE', 'FAILED')
    ),
    attempts         int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at  timestamptz NOT NULL DEFAULT now(),
    worker_id        text NOT NULL DEFAULT '',
    claim_token      uuid,
    lease_until      timestamptz,
    prompt_version   varchar(64) NOT NULL DEFAULT '',
    model            text NOT NULL DEFAULT '',
    task_status      varchar(24) NOT NULL DEFAULT 'PENDING_RECEIPT' CHECK (
        task_status IN ('PENDING_RECEIPT', 'IN_PROGRESS', 'DONE', 'EXCEPTION')
    ),
    last_error       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz,
    completed_at     timestamptz,
    CONSTRAINT work_order_generation_jobs_running_lease_check CHECK (
        (status = 'RUNNING' AND claim_token IS NOT NULL AND lease_until IS NOT NULL)
        OR status <> 'RUNNING'
    )
);

CREATE INDEX idx_work_order_generation_jobs_queue
    ON work_order_generation_jobs (next_attempt_at, created_at)
    WHERE status IN ('PENDING', 'RETRY');

CREATE INDEX idx_work_order_generation_jobs_expired_lease
    ON work_order_generation_jobs (lease_until)
    WHERE status = 'RUNNING';

-- An AI call's callback set is final only when callback reconciliation reaches
-- a terminal state.  Queue its work-order generation exactly then.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION enqueue_work_order_generation_for_reconciled_call()
RETURNS trigger AS $$
BEGIN
    IF NEW.status IN ('DONE', 'FAILED') THEN
        INSERT INTO work_order_generation_jobs (call_id) VALUES (NEW.call_id)
        ON CONFLICT (call_id) DO NOTHING;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_callback_reconcile_work_order_generation
AFTER UPDATE OF status ON callback_reconcile_jobs
FOR EACH ROW
WHEN (NEW.status IN ('DONE', 'FAILED'))
EXECUTE FUNCTION enqueue_work_order_generation_for_reconciled_call();

-- Robot delivery status is written by several workers and the vendor webhook.
-- Synchronising it at the table keeps every path from having to remember the
-- work-order copy.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION sync_work_order_robot_delivery_status()
RETURNS trigger AS $$
BEGIN
    UPDATE work_orders
    SET robot_delivery_status = NEW.status
    WHERE call_id = NEW.call_id
      AND category = 'DELIVERY'
      AND robot_delivery_status IS DISTINCT FROM NEW.status;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- Serialise a delivery-status write with work-order generation for the same
-- call.  Without this, an order inserted after generation read "no order" but
-- before its rows commit can miss the later status update.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION lock_work_order_delivery_sync()
RETURNS trigger AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.call_id::text, 0));
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_hotel_delivery_work_order_lock
BEFORE INSERT OR UPDATE OF status ON hotel_delivery_orders
FOR EACH ROW
EXECUTE FUNCTION lock_work_order_delivery_sync();

CREATE TRIGGER trg_hotel_delivery_work_order_status
AFTER INSERT OR UPDATE OF status ON hotel_delivery_orders
FOR EACH ROW
EXECUTE FUNCTION sync_work_order_robot_delivery_status();

-- +goose Down
DROP TRIGGER trg_hotel_delivery_work_order_lock ON hotel_delivery_orders;
DROP FUNCTION lock_work_order_delivery_sync();
DROP TRIGGER trg_hotel_delivery_work_order_status ON hotel_delivery_orders;
DROP FUNCTION sync_work_order_robot_delivery_status();
DROP TRIGGER trg_callback_reconcile_work_order_generation ON callback_reconcile_jobs;
DROP FUNCTION enqueue_work_order_generation_for_reconciled_call();
DROP TABLE work_order_generation_jobs;
DROP TABLE work_orders;
