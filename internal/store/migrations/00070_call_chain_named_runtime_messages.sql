-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
UPDATE call_chain_events
SET event_code = 'MODEL_AUDIO_DROPPED',
    stage = 'MEDIA',
    source_role = 'AI_UAS',
    target_role = 'CALLER',
    transport = 'RTP',
    status = 'DROPPED'
WHERE event_code = 'AICC_WARNING'
  AND attributes->>'message' = 'dropped model audio: the send queue is full';

UPDATE call_chain_events
SET event_code = 'SERVICE_RESTART_CALL_INTERRUPTED',
    stage = 'CALL',
    source_role = 'AICC',
    target_role = 'FS',
    transport = 'ESL',
    status = 'FAILED'
WHERE event_code = 'AICC_WARNING'
  AND attributes->>'message' = 'could not stamp the caller''s channel';

-- +goose Down
UPDATE call_chain_events
SET event_code = 'AICC_WARNING',
    stage = 'CALL',
    source_role = 'AICC',
    target_role = 'CALL',
    transport = 'INTERNAL',
    status = 'WARN'
WHERE event_code = 'MODEL_AUDIO_DROPPED'
  AND attributes->>'message' = 'dropped model audio: the send queue is full';

UPDATE call_chain_events
SET event_code = 'AICC_WARNING',
    stage = 'CALL',
    source_role = 'AICC',
    target_role = 'CALL',
    transport = 'INTERNAL',
    status = 'WARN'
WHERE event_code = 'SERVICE_RESTART_CALL_INTERRUPTED'
  AND attributes->>'message' = 'could not stamp the caller''s channel';
