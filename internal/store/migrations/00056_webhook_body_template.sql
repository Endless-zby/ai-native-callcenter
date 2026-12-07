-- SPDX-License-Identifier: Apache-2.0
-- A subscription may carry a JSON body template with {placeholder} paths.
-- Empty keeps the fixed WebhookCdrDelivery body.

-- +goose Up
ALTER TABLE webhook_subscriptions ADD COLUMN body_template text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE webhook_subscriptions DROP COLUMN body_template;
