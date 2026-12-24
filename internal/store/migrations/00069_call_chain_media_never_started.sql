-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
UPDATE call_chain_events
SET event_code = 'MEDIA_NEVER_STARTED',
    stage = 'MEDIA',
    source_role = 'CALLER',
    target_role = 'AI_UAS',
    transport = 'RTP',
    status = 'NO_AUDIO'
WHERE event_code IN ('AICC_WARNING', 'AICC_ERROR')
  AND attributes->>'message' = 'media never started';

-- +goose Down
UPDATE call_chain_events
SET event_code = 'AICC_WARNING',
    stage = 'CALL',
    source_role = 'AICC',
    target_role = 'CALL',
    transport = 'INTERNAL',
    status = 'WARN'
WHERE event_code = 'MEDIA_NEVER_STARTED'
  AND attributes->>'message' = 'media never started';
