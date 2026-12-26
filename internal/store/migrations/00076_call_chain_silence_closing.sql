-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
UPDATE call_chain_events
SET event_code = 'SILENCE_CLOSING',
    stage = 'HANGUP',
    source_role = 'AICC',
    target_role = 'CALL',
    transport = 'INTERNAL',
    status = ''
WHERE event_code = 'AICC_WARNING'
  AND attributes->>'message' = 'phase declares no NO_INPUT rule; closing the call after repeated silence';

-- +goose Down
UPDATE call_chain_events
SET event_code = 'AICC_WARNING',
    stage = 'CALL',
    source_role = 'AICC',
    target_role = 'CALL',
    transport = 'INTERNAL',
    status = 'WARN'
WHERE event_code = 'SILENCE_CLOSING'
  AND attributes->>'message' = 'phase declares no NO_INPUT rule; closing the call after repeated silence';
