-- name: EnqueueCallbackReconcile :exec
INSERT INTO callback_reconcile_jobs (call_id, next_attempt_at)
VALUES ($1, now())
ON CONFLICT (call_id) DO NOTHING;

-- name: ListCallbackReconciliations :many
SELECT *
FROM callback_reconcile_jobs
WHERE (sqlc.arg('status')::text = '' OR status = sqlc.arg('status'))
  AND (sqlc.narg('call_id')::uuid IS NULL OR call_id = sqlc.narg('call_id'))
  AND (sqlc.narg('has_created_callbacks')::boolean IS NULL
       OR (sqlc.narg('has_created_callbacks')::boolean AND created_count > 0)
       OR (NOT sqlc.narg('has_created_callbacks')::boolean AND created_count = 0))
  AND created_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity'::timestamptz)
  AND created_at <  coalesce(sqlc.narg('to_at')::timestamptz,   'infinity'::timestamptz)
ORDER BY created_at DESC, call_id DESC
LIMIT sqlc.arg('page_limit') OFFSET sqlc.arg('page_offset');

-- name: CountCallbackReconciliations :one
SELECT count(*)
FROM callback_reconcile_jobs
WHERE (sqlc.arg('status')::text = '' OR status = sqlc.arg('status'))
  AND (sqlc.narg('call_id')::uuid IS NULL OR call_id = sqlc.narg('call_id'))
  AND (sqlc.narg('has_created_callbacks')::boolean IS NULL
       OR (sqlc.narg('has_created_callbacks')::boolean AND created_count > 0)
       OR (NOT sqlc.narg('has_created_callbacks')::boolean AND created_count = 0))
  AND created_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity'::timestamptz)
  AND created_at <  coalesce(sqlc.narg('to_at')::timestamptz,   'infinity'::timestamptz);

-- name: GetCallbackReconciliation :one
SELECT * FROM callback_reconcile_jobs WHERE call_id = $1;

-- name: ClaimCallbackReconcile :one
WITH candidate AS (
    SELECT call_id
    FROM callback_reconcile_jobs
    WHERE ((status IN ('PENDING', 'RETRY') AND next_attempt_at <= now())
        OR (status = 'RUNNING' AND lease_until <= now()))
      AND callback_reconcile_jobs.attempts < sqlc.arg('max_attempts')
    ORDER BY callback_reconcile_jobs.next_attempt_at, callback_reconcile_jobs.created_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE callback_reconcile_jobs AS j
SET status = 'RUNNING', attempts = j.attempts + 1,
    worker_id = sqlc.arg('worker_id'), claim_token = sqlc.arg('claim_token'),
    started_at = now(), lease_until = sqlc.arg('lease_until'), last_error = ''
FROM candidate
WHERE j.call_id = candidate.call_id
RETURNING j.*;

-- name: FailExhaustedCallbackReconciles :execrows
UPDATE callback_reconcile_jobs
SET status = 'FAILED', worker_id = '', claim_token = NULL, lease_until = NULL,
    last_error = 'the last worker disappeared after the final allowed attempt',
    completed_at = now()
WHERE status = 'RUNNING' AND lease_until <= now()
  AND attempts >= sqlc.arg('max_attempts');

-- name: PinCallbackReconcileFlowRevision :execrows
UPDATE callback_reconcile_jobs
SET flow_revision_id = sqlc.arg('flow_revision_id'),
    prompt_version = sqlc.arg('prompt_version'), model = sqlc.arg('model')
WHERE call_id = sqlc.arg('call_id') AND status = 'RUNNING'
  AND claim_token = sqlc.arg('claim_token');

-- name: LockCallbackReconcile :one
SELECT status, claim_token
FROM callback_reconcile_jobs
WHERE call_id = $1
FOR UPDATE;

-- name: FinishCallbackReconcile :execrows
UPDATE callback_reconcile_jobs
SET status = 'DONE', worker_id = '', claim_token = NULL, lease_until = NULL,
    flow_revision_id = sqlc.arg('flow_revision_id'), prompt_version = sqlc.arg('prompt_version'),
    model = sqlc.arg('model'), expected_count = sqlc.arg('expected_count'),
    existing_count = sqlc.arg('existing_count'), created_count = sqlc.arg('created_count'),
    created_callback_ids = sqlc.arg('created_callback_ids'), model_input = sqlc.arg('model_input'),
    model_output = sqlc.arg('model_output'),
    last_error = '', completed_at = now()
WHERE call_id = sqlc.arg('call_id') AND status = 'RUNNING'
  AND claim_token = sqlc.arg('claim_token');

-- name: SkipCallbackReconcile :execrows
UPDATE callback_reconcile_jobs
SET status = 'DONE', worker_id = '', claim_token = NULL, lease_until = NULL,
    prompt_version = sqlc.arg('prompt_version'), model = sqlc.arg('model'), completed_at = now()
WHERE call_id = sqlc.arg('call_id') AND status = 'RUNNING'
  AND claim_token = sqlc.arg('claim_token');

-- name: FailCallbackReconcile :execrows
UPDATE callback_reconcile_jobs
SET status = sqlc.arg('status')::varchar(16), worker_id = '', claim_token = NULL, lease_until = NULL,
    next_attempt_at = sqlc.arg('next_attempt_at'), last_error = sqlc.arg('last_error'),
    completed_at = CASE WHEN sqlc.arg('status')::varchar(16) = 'FAILED'::varchar(16) THEN now() ELSE NULL END
WHERE call_id = sqlc.arg('call_id') AND status = 'RUNNING'
  AND claim_token = sqlc.arg('claim_token');

-- name: RecordCallbackReconcileAttempt :exec
INSERT INTO callback_reconcile_attempts (
    call_id, attempt, status, worker_id, started_at, completed_at,
    model_input, raw_output, error
)
VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
ON CONFLICT (call_id, attempt) DO UPDATE SET
    status = EXCLUDED.status,
    worker_id = EXCLUDED.worker_id,
    started_at = EXCLUDED.started_at,
    completed_at = EXCLUDED.completed_at,
    model_input = EXCLUDED.model_input,
    raw_output = EXCLUDED.raw_output,
    error = EXCLUDED.error;

-- name: ListCallbackReconcileAttempts :many
SELECT * FROM callback_reconcile_attempts
WHERE call_id = $1
ORDER BY attempt;
