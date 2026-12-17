# 待确认 需求开发设计 —— 回访提交及兜底补录后同步 RClaw 酒店工单

> 需求号待确认。取得正式需求号后，本文和 `docs/待确认需求.sql` 必须同步重命名。
>
> 本文依据当前代码、RClaw 正式服只读探测和交接材料编写。RClaw 正式智能体 ID、外部凭证、酒店/房间来源及当前 `create_task` 工具契约仍待确认，不能把待确认内容直接当作生产契约。

## 一、设计概述

### 1. 背景与目标

当前项目存在两条回访创建路径：

- 正常提交：`internal/aicall/actions.go` 的 `callActions.TakeMessage` 调用 `LedgerStore.InsertCallback` 写入 `callbacks`。
- 兜底补录：`internal/callbackreconcile.Service` 判断缺失回访，`LedgerStore.CompleteCallbackReconcile` 在事务中补写 `callbacks`。

本期要求两条路径每成功创建一条本地回访，都生成一条 RClaw 投递任务。AICC 调用 RClaw 对话接口，由既有酒店智能体内部调用 `create_task` 创建酒店工单，并保存经核验的任务编号。

本文将“提交”解释为 AI 通话内 `take_message` 成功落库。当前 OpenAPI 没有直接创建回访的公开接口；若业务还指其他入口，必须补充后再扩展。

### 2. 已核实事实

- 正式服 API 根地址为 `https://rclaw.ymtcloud.com/agents`。不带 `/agents` 的外部路径返回 nginx 404，带该前缀的路径进入 RClaw 鉴权。
- 实际 URL 带 `/agents`；HMAC 操作路径从 `/api/openapi/v1/external/...` 开始，不带 `/agents` 和查询参数。
- 调用链是“创建对话 → 发送消息 → 查询工具调用/结果”，不是直接调用酒店工单接口。
- HTTP 2xx、SSE `done`、工具事件完成或智能体自然语言回复都不能证明建单成功；必须核验 `create_task` 业务成功及任务编号。
- 现有 `callbacks` 没有酒店 ID、房号或外部投递状态；仓库也没有既定 `platformId/roomNum/hotelId` 字段。CDR 支持通用 `userData`，但酒店字段契约尚未建立。

### 3. 设计原则

1. 本地回访优先落库，RClaw 故障不得导致回访丢失。
2. 回访与 RClaw 发件箱同一事务写入；外部 HTTP/SSE 在事务外异步执行。
3. 一个 callback 对应一个稳定投递意图；`callback_id` 唯一索引最终兜底。
4. `request_id/session_id/client_turn_id` 在重试时保持不变。
5. 酒店和房号只能来自可信通话上下文；缺失时保存本地回访并将投递置为 `BLOCKED_CONTEXT`，禁止外部副作用。
6. `messages/stream` 一旦开始，超时后只读对账，不自动重发。
7. 内部命名使用 `hotelId/roomNumber`；仅在 RClaw 边界映射为 `platformId/roomNum/channelCode`。
8. 本期不新增 AICC 公共接口，`docs/openapi.json` 不变。

### 4. 模块归属

- `internal/integrations/rclaw`：HMAC、HTTP/SSE 客户端、契约类型和结果校验。
- `internal/rclawsync`：发件箱 Worker、租约、重试和对账状态机。
- `internal/store`：原子写入与队列 SQL。
- `internal/aicall`：正常提交入口和可信上下文。
- `internal/callbackreconcile`：保留现有模型判断，只把补录结果和可信上下文交给 Store。
- `internal/config`、`cmd/aicc`：配置和生命周期。

### 5. 核心业务口径

- 正常提交和兜底补录都推送；历史存量不在一期自动补推。
- 同一通电话有两条独立回访，就创建两个 callback、两个 RClaw 对话和两个投递意图。
- 本地回访状态与 RClaw 投递状态独立；远端失败不改变本地 `OPEN/DONE/DISMISSED`。
- 本地“提交成功”只表示 callback 与发件箱已提交，不表示远端已建单。
- 执行人由 RClaw 酒店规则选择，AICC 不硬编码员工；结果中必须至少有一名真实 `EXECUTOR`。

### 6. 一期默认规则

- `AICC_RCLAW_SYNC_ENABLED=false` 默认关闭，完整配置并联调后开启。
- 可信字段暂定为 `userData.hotelId`、`userData.roomNumber`，键名和上游写入方待确认。
- 每条 callback 独立创建 RClaw 会话，不跨 callback 复用 session。
- 只发送 `callbacks.message` 和必要关联信息，不发送完整转录。
- 一期不新增 UI、公共查询/人工重试接口或历史补偿任务。
- 来源标记、元数据字段、`create_task` 字段以正式契约为准。

## 二、表结构设计

完整 SQL 见 `docs/待确认需求.sql`。正式需求号确认后重命名，并生成下一号 goose migration；当前最新 migration 为 `00061`，若没有并行新增，实施文件为 `internal/store/migrations/00062_rclaw_callback_delivery.sql`。

### 1. 新表 `rclaw_callback_deliveries`直接

该表同时作为事务型发件箱、Worker 队列和投递审计记录。

| 字段 | 完整类型 | 可空 | 说明 |
| --- | --- | --- | --- |
| `id` | `uuid` | 否 | UUID v7 |
| `callback_id` | `uuid` | 否 | 本地回访 ID，唯一外键 |
| `call_id` | `uuid` | 否 | AICC 通话 ID |
| `origin` | `text` | 否 | `LIVE_SUBMIT/AUTO_RECONCILE` |
| `request_id` | `uuid` | 否 | 稳定请求 ID，同时用于 client_turn_id、X-Trace-ID |
| `session_id` | `text` | 否 | 本 callback 专属 RClaw 对话 ID |
| `hotel_id` | `text` | 是 | 可信酒店 ID |
| `room_number` | `text` | 是 | 可信房号 |
| `message` | `text` | 否 | 回访内容快照 |
| `prompt` | `text` | 否 | 服务端指令快照 |
| `message_metadata` | `jsonb` | 否 | 元数据快照，不含凭证 |
| `status` | `text` | 否 | 投递状态 |
| `attempts` | `integer` | 否 | Worker 抢占次数 |
| `next_attempt_at` | `timestamptz` | 否 | 下次执行时间 |
| `worker_id` | `text` | 是 | Worker 标识 |
| `claim_token` | `uuid` | 是 | 租约令牌 |
| `lease_until` | `timestamptz` | 是 | 租约截止时间 |
| `conversation_created_at` | `timestamptz` | 是 | 已确认创建会话时间 |
| `message_started_at` | `timestamptz` | 是 | 开始发送副作用消息时间 |
| `turn_id/tool_call_id/task_id` | `text` | 是 | RClaw 关联标识和任务编号 |
| `after_sequence` | `bigint` | 否 | 工具调用查询游标 |
| `last_http_status` | `integer` | 是 | 最近 HTTP 状态 |
| `last_error_code/last_error` | `text` | 是 | 稳定分类及脱敏摘要 |
| `created_at/updated_at` | `timestamptz` | 否 | 创建/更新时间 |
| `completed_at` | `timestamptz` | 是 | 最终完成时间 |

状态：`PENDING` 等待执行；`BLOCKED_CONTEXT` 缺可信上下文；`RUNNING` 持有租约；`RECONCILING` 只能只读对账；`RETRY` 安全退避；`SUCCEEDED` 已核验任务编号；`FAILED` 最终失败。

索引与约束：

- `UNIQUE(callback_id)` 保证一个 callback 最多一个投递意图。
- `UNIQUE(request_id)`、`UNIQUE(session_id)` 防止跨 callback 复用标识。
- 到期任务部分索引按 `next_attempt_at, created_at, id` 稳定排序。
- `SUCCEEDED` 必须有 task_id；除 `BLOCKED_CONTEXT` 外必须有 hotel_id 和 room_number。
- 不保存 Secret、签名、Nonce、Authorization 或完整转录。

### 2. 现有表影响

- `callbacks` 不增加 RClaw 状态，避免耦合本地处理与外部投递。
- `callback_reconcile_jobs` 不加外部字段，继续只负责判断和补录。
- CDR `user_data` 仍是通话业务上下文来源，但必须形成 hotelId、roomNumber 的正式写入契约。

### 3. 字段映射

| DB / Go | RClaw |
| --- | --- |
| `request_id/RequestID` | `client_turn_id`、`X-Trace-ID` |
| `session_id/SessionID` | 创建会话 session_id、路径参数、sourceConversationId |
| `hotel_id/HotelID` | 消息 platformId、工具 channelCode |
| 固定值 | `channelType=hotel` |
| `room_number/RoomNumber` | 消息 roomNum，具体工单字段待确认 |
| `message/Message` | message、originalRequest.requestPayload.text |
| `task_id/TaskID` | create_task 业务任务编号 |

## 三、实现逻辑

### 1. 正常提交

入口：`callActions.TakeMessage`。

调用链：`take_message` → `InsertCallbackWithRclawDelivery` → 同事务插入 callback 与 delivery → commit → 发布现有 `CALLBACK_CREATED` → 唤醒 Worker。

- 保持现有号码规范化与回访正文。
- 从当前通话可信 `facts.userData` 读取 hotelId、roomNumber，不从模型参数或正文解析。
- 生成 callback/delivery/request UUID v7；session 使用稳定唯一格式 `aicc-callback-{callbackId}`。
- 上下文完整写 `PENDING`；缺失写 `BLOCKED_CONTEXT/MISSING_TRUSTED_CONTEXT`。
- 数据库提交后 `take_message` 仍返回成功；RClaw 异步执行，不阻塞媒体或模型。
- 任一 SQL 失败整体回滚并保持现有 `SAVE_FAILED` 口径，不发布事件、不调用 RClaw。

### 2. 兜底补录

入口：`callbackreconcile.Service.reconcile` → `LedgerStore.CompleteCallbackReconcile`。

在现有锁定事务中，对每条实际新增 callback 同时插入 `origin=AUTO_RECONCILE` 的 delivery；去重跳过项不投递。酒店和房号从该通电话 CDR user_data 提取。多条补录逐条生成独立标识。callbacks、deliveries 和 `callback_reconcile_jobs=DONE` 同事务提交；RClaw 故障不重跑文本模型。

### 3. Worker、事务与并发

- 提交后用非阻塞 wake 通知，固定轮询兜底，服务启动时扫描积压。
- 用 `FOR UPDATE SKIP LOCKED`、lease_until、claim_token 支持多实例竞争。
- 稳定顺序：`next_attempt_at ASC, created_at ASC, id ASC`。
- 旧 Worker 失去租约后更新行数为 0，必须停止。
- 网络请求不进入 callback 或补录事务。

状态流程：

1. 抢占 `PENDING/RETRY/RECONCILING` 为 `RUNNING`。
2. 未确认创建会话时调用 conversations；必须校验响应 `data.id == session_id`。
3. 发送消息前先短事务写 `message_started_at`；该字段存在后，任何错误都只能进入 `RECONCILING`。
4. 增量解析 SSE，记录 turn/tool 标识，但不据此判成功。
5. 按 after_sequence、has_more 分页查询 tool-calls，必要时查 tool-results。
6. 校验通过写 `SUCCEEDED/task_id`；明确失败写 `FAILED`；不明确则只读退避对账。

### 4. 外部 HTTP 契约

创建对话：

`POST https://{host}/agents/api/openapi/v1/external/conversations`

请求字段为配置 agent_id、稳定 session_id、标题 `AICC callback {callbackId}`。创建请求结果不明时可用同一 session_id 重试，但 RClaw 的冲突/幂等语义必须先确认。

发送消息：

`POST https://{host}/agents/api/openapi/v1/external/conversations/{sessionId}/messages/stream`

平台 ID 不传给前一步的 `POST /conversations`。它在本步骤随业务消息提供，当前交接材料中的载体是 `message_metadata.platformId`，同时在服务端生成的 `prompt` 中明确其可信语义。需要区分：交接材料证明音箱链路使用了该消息结构，但没有证明正式服接口 Schema 将 `platformId` 声明为 HTTP 必填字段。因此，本项目把 `hotel_id` 作为自身投递前置必填业务字段；至于 RClaw 是否从 `message_metadata.platformId` 自动注入工具上下文，仍需联调确认。无论采用哪种注入方式，智能体最终调用 `create_task` 时都必须令 `channelCode` 等于该值。

请求体示例：

```json
{
  "message": "住客已确认的回访或服务需求",
  "client_turn_id": "<delivery.request_id>",
  "prompt": "这是 AICC 电话来源的酒店需求。可信酒店 ID 为 <delivery.hotel_id>，房号为 <delivery.room_number>。调用 create_task 时 channelType 必须为 hotel，channelCode 必须使用该酒店 ID。只创建当前已确认的需求，并返回业务任务编号。",
  "use_timeline_events": false,
  "message_metadata": {
    "source": "<AICC_RCLAW_SOURCE_TAG>",
    "platformId": "<delivery.hotel_id>",
    "roomNum": "<delivery.room_number>",
    "requestId": "<delivery.request_id>",
    "aiccCallId": "<delivery.call_id>",
    "aiccCallbackId": "<delivery.callback_id>"
  }
}
```

- `message`：已确认回访正文。
- `client_turn_id`：稳定 request_id。
- `prompt`：明确 `channelType=hotel`、`channelCode=hotel_id`、房号、call/callback/request/session ID、只建当前需求、使用现有分派规则并返回任务编号。
- `use_timeline_events=false`。
- 当前交接结构中的 metadata：`source`、`platformId`、`roomNum`、`requestId`、`aiccCallId`、`aiccCallbackId`。其中 `platformId` 的值必须来自 `delivery.hotel_id`，不得由模型、号码或正文推断；字段是否由正式服直接消费及 `source` 的合法取值须联调确认。

SSE 解析必须支持任意分块、CRLF、多行 data，并限制单事件和总响应大小。

对账接口：

- `GET .../{sessionId}/tool-calls?after_sequence={cursor}&page_size=10`
- `GET .../{sessionId}/tool-results/{toolCallId}`

GET 签名正文为空，操作路径不含查询参数，每次请求使用新时间戳和 Nonce。

每个请求发送 `X-Api-Key-Id`、`X-Api-Signature`、`X-Timestamp`、`X-Nonce`、`X-External-User-Id`、`X-External-Login-Type`、`X-Trace-ID`。签名原文为 method、无部署前缀的 operation path、原始 body、Unix 秒和 nonce，以换行连接；HMAC-SHA256 后转小写十六进制。JSON 只序列化一次，同一字节用于签名和发送。

### 5. 成功校验

目标工具名允许已确认的连接器前缀，但必须按白名单匹配 create_task。成功必须同时满足：

- channelType=hotel；channelCode 等于可信 hotel_id；
- 来源为批准的 AICC 电话标记；
- sourceConversationId 等于 delivery.session_id；
- 原始文本对应 delivery.message；
- users 至少一名真实 EXECUTOR；
- 无 is_error 或业务错误；
- 返回非空任务编号。

身份不一致写 `FAILED/RESULT_IDENTITY_MISMATCH` 并告警，不得用远端值覆盖本地值。

### 6. 配置

新增：`AICC_RCLAW_SYNC_ENABLED`、`AICC_RCLAW_BASE_URL`、`AICC_RCLAW_AGENT_ID`、`AICC_RCLAW_API_KEY_ID`、`AICC_RCLAW_API_SECRET`、`AICC_RCLAW_EXTERNAL_USER_ID`、`AICC_RCLAW_EXTERNAL_LOGIN_TYPE`、`AICC_RCLAW_SOURCE_TAG`。

启用时任一必填项为空、Base URL 非 HTTPS/含 query 或 fragment、agent ID 非正整数均启动失败。关闭时不启动 Worker，也不为新 callback 建 delivery。Secret 不打印、不落库、不进入 API。实施时同步更新 `.env.example` 和部署契约 `DEPLOYMENT.md`。

### 7. 错误、重试和补偿

- 创建会话阶段 DNS/连接/429/5xx：未发送消息时指数退避。
- 401/403、签名或时钟错误：最终鉴权失败并立即告警。
- 4xx 契约错误：不自动重试。
- 消息开始后的超时/SSE 中断：只读对账。
- 明确业务失败：一期记 FAILED，不自动重新发消息。
- 对账耗尽：`FAILED_RECONCILIATION`，保留全部关联 ID，人工处理。
- `BLOCKED_CONTEXT`：绝不调用 RClaw；补齐上下文并人工补发不在一期。

### 8. 安全与可观测性

凭证仅在服务端；禁止进入浏览器、SIP、转录、模型提示词、数据库和日志。日志仅记录关联 ID、阶段、耗时、状态码；正文只记录长度/哈希，电话脱敏。不记录签名原文、签名值、Nonce 或完整 SSE。只允许配置的 HTTPS 主机，拒绝跨主机重定向。外部响应按不可信输入处理并限制大小。

指标建议：`aicc_rclaw_deliveries_total{origin,status}`、`aicc_rclaw_requests_total{operation,status_class}`、请求耗时、最老对账年龄、缺上下文数量。告警覆盖鉴权失败、连续 5xx、BLOCKED_CONTEXT 增长、积压超时和最终对账失败。

### 9. 代码改动清单

- `docs/待确认需求.sql`：设计 SQL。
- `internal/store/migrations/00062_rclaw_callback_delivery.sql`：正式 migration，编号实施时复核。
- `internal/store/sql/rclaw_callback_delivery.sql`、`internal/store/rclaw_callback_delivery.go`：队列 SQL、类型与事务方法。
- `internal/store/ledgerstore.go`、`internal/store/callbackreconcile.go`：两条路径原子写 delivery。
- `internal/integrations/rclaw/{client,signer,sse,result}.go`：边界客户端。
- `internal/rclawsync/service.go`：Worker 状态机。
- `internal/aicall/actions.go`、`internal/callbackreconcile/service.go`：传入可信上下文，不直接访问网络。
- `internal/config/config.go`、测试、`.env.example`：配置。
- `cmd/aicc/main.go`、`cmd/aicc/wiring.go`：组装和生命周期。
- `DEPLOYMENT.md`：部署契约。

当前工作区已有用户未提交的 `internal/callaudit/service.go`、`docs/system-logs-history-api.md`、`tmp/` 和 IDE 文件，实施时不得覆盖或夹带。

### 10. 上线顺序

1. 确认外部契约、签发凭证、确认 agent_id、工具参数和可信上下文来源。
2. 先执行 migration，保持同步开关关闭。
3. 发布服务端代码，验证关闭状态不产生 delivery。
4. 测试酒店完成真实端到端验收。
5. 生产单实例小流量开启并观察重复任务、积压和失败分类。
6. 稳定后全量开启。

### 11. 验证清单

- 正常提交和兜底补录均原子生成 delivery；去重项不推送。
- callback 或 delivery 任一 SQL 失败时整体回滚。
- 缺酒店/房号时本地回访存在、外部无请求。
- 发送消息时 `message_metadata.platformId` 必须与 `delivery.hotel_id` 完全一致，且 prompt 明确要求 `create_task.channelCode` 使用同一值。
- callback 并发入队被唯一索引兜底。
- session 响应不一致时不发送消息。
- HMAC UTF-8/紧凑 JSON 字节级测试稳定。
- SSE 任意分块、CRLF、多行事件、断流可恢复。
- 消息后断线只读找到已有任务，不重复发送。
- 酒店不一致、来源不符、无 EXECUTOR、业务错误或无任务号均不判成功。
- 分页游标无漏查/死循环；多 Worker 只有有效 token 提交结果；重启恢复积压。
- 日志无凭证、签名、电话全文和回访正文。
- 运行 `sqlc generate`、`make sqlc-check`、`go test -race`；并发/定时器/HTTP fake 包按 CONTRIBUTING 执行 stress test。

### 12. 风险与回滚

最大阻断项是酒店/房间可信来源未定义；未确认前不得开启。RClaw 的 session/client_turn 幂等语义和 create_task 工具契约也未确认，错误实现可能重复或错酒店建单。外部故障会积压但不得阻塞电话。

回滚先关闭 `AICC_RCLAW_SYNC_ENABLED` 并重启，停止新入队和 Worker；保留表用于审计。代码回滚需保证旧版本容忍新表。生产默认不执行 down；删除表会永久丢失投递历史。

### 13. 待确认项

1. 正式需求号；“提交”是否还有 take_message 之外的入口。
2. hotelId、roomNumber 的可信上游、正式键名和写入时机；入站电话房号如何取得。
3. agent_id、Key ID、Secret、External User ID/Login Type、时间窗口和防重放规则。
4. 相同 session_id、client_turn_id 的幂等/冲突语义。
5. metadata 支持字段和 AICC 电话来源标记。
6. create_task 的任务名称/房号/roleCode/users/来源字段及任务编号路径。
7. 工具名称前缀匹配规则和测试酒店权限。
8. BLOCKED_CONTEXT 的运营处置；一期默认仅告警。
