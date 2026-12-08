-- SPDX-License-Identifier: Apache-2.0

-- A finished AI call is checked once for callbacks the conversation promised
-- but did not persist. This row is both the durable work queue and its audit:
-- a process restart loses neither the work nor the model answer, and a lease
-- lets a later worker take over a job whose owner disappeared.

-- +goose Up
CREATE TABLE callback_reconcile_jobs (
    call_id               uuid PRIMARY KEY,
    status                varchar(16) NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'RUNNING', 'RETRY', 'DONE', 'FAILED')),
    attempts              int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at       timestamptz NOT NULL DEFAULT now(),
    worker_id             text NOT NULL DEFAULT '',
    claim_token           uuid,
    lease_until           timestamptz,
    flow_revision_id      uuid,
    prompt_version        varchar(32) NOT NULL DEFAULT '',
    model                 text NOT NULL DEFAULT '',
    expected_count        int NOT NULL DEFAULT 0 CHECK (expected_count >= 0),
    existing_count        int NOT NULL DEFAULT 0 CHECK (existing_count >= 0),
    created_count         int NOT NULL DEFAULT 0 CHECK (created_count >= 0),
    created_callback_ids  uuid[] NOT NULL DEFAULT '{}',
    model_output          jsonb,
    last_error            text NOT NULL DEFAULT '',
    created_at            timestamptz NOT NULL DEFAULT now(),
    started_at            timestamptz,
    completed_at          timestamptz,
    CONSTRAINT callback_reconcile_jobs_running_lease_check CHECK (
        (status = 'RUNNING' AND claim_token IS NOT NULL AND lease_until IS NOT NULL)
        OR status <> 'RUNNING'
    )
);

CREATE INDEX idx_callback_reconcile_jobs_queue
    ON callback_reconcile_jobs (next_attempt_at, created_at)
    WHERE status IN ('PENDING', 'RETRY');

CREATE INDEX idx_callback_reconcile_jobs_expired_lease
    ON callback_reconcile_jobs (lease_until)
    WHERE status = 'RUNNING';

COMMENT ON TABLE callback_reconcile_jobs IS '通话结束后的回访自动对账任务，同时作为持久化任务队列和处理审计记录';
COMMENT ON COLUMN callback_reconcile_jobs.call_id IS '通话ID，一通电话最多创建一条回访对账任务';
COMMENT ON COLUMN callback_reconcile_jobs.status IS '任务状态：PENDING待执行、RUNNING执行中、RETRY等待重试、DONE已完成、FAILED彻底失败';
COMMENT ON COLUMN callback_reconcile_jobs.attempts IS '任务已被Worker抢占执行的次数，包括租约过期后的重新执行';
COMMENT ON COLUMN callback_reconcile_jobs.next_attempt_at IS '下次允许Worker抢占执行的时间';
COMMENT ON COLUMN callback_reconcile_jobs.worker_id IS '当前执行任务的服务器进程标识，仅用于日志和排障';
COMMENT ON COLUMN callback_reconcile_jobs.claim_token IS '本次任务抢占令牌，用于阻止失去租约的旧Worker提交结果';
COMMENT ON COLUMN callback_reconcile_jobs.lease_until IS '当前Worker持有任务的租约截止时间，过期后其他Worker可以接管';
COMMENT ON COLUMN callback_reconcile_jobs.flow_revision_id IS '首次执行时固定的Flow发布版本ID，后续重试继续使用同一版本';
COMMENT ON COLUMN callback_reconcile_jobs.prompt_version IS '回访对账提示词版本，用于追踪不同判断规则产生的结果';
COMMENT ON COLUMN callback_reconcile_jobs.model IS '本次对账使用的文本模型名称';
COMMENT ON COLUMN callback_reconcile_jobs.expected_count IS '模型判断本通电话最终应存在的回访总数';
COMMENT ON COLUMN callback_reconcile_jobs.existing_count IS '调用模型前查询到的该通电话已有回访数量，包含全部状态';
COMMENT ON COLUMN callback_reconcile_jobs.created_count IS '本次自动补偿实际创建的回访数量';
COMMENT ON COLUMN callback_reconcile_jobs.created_callback_ids IS '本次自动补偿创建的回访ID列表';
COMMENT ON COLUMN callback_reconcile_jobs.model_output IS '模型返回并通过校验的结构化结果，用于审计判断内容和证据';
COMMENT ON COLUMN callback_reconcile_jobs.last_error IS '最近一次执行失败的原因，超过重试次数后保留最终错误';
COMMENT ON COLUMN callback_reconcile_jobs.created_at IS '任务首次创建时间';
COMMENT ON COLUMN callback_reconcile_jobs.started_at IS '任务最近一次被Worker抢占并开始执行的时间';
COMMENT ON COLUMN callback_reconcile_jobs.completed_at IS '任务最终完成或彻底失败的时间';

-- +goose Down
DROP TABLE callback_reconcile_jobs;
