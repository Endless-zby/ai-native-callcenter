# System Logs History API 数据分析交接说明

本文档面向需要通过系统日志分析模型调用、通话过程和工具执行情况的开发、测试、运维及数据分析人员。文档说明当前实现能够提供的数据、查询方式、分页规则、事件含义、内容重组方法和已知边界。

## 1. 适用范围

本文档对应应用接口：

```text
GET /api/v1/system-logs/history
```

该接口读取日志查看器配置目录中的 `aicc-*.log` 文件，返回应用原生日志记录。它是只读诊断接口，不会重新调用模型、修改会话状态或生成新的模型响应。

本文档不把日志字段描述成稳定业务 DTO。响应中的 `records` 是原生日志对象，不同事件拥有不同字段；新增诊断字段不一定构成 API 破坏性变更。

## 2. 数据安全

系统日志可能包含：

- 完整模型 instructions 和工具定义；
- 客户语音转写；
- 模型生成文本；
- 工具调用参数和工具结果；
- 电话号码、留言、订单号等业务信息；
- 通话、请求、通道和供应商响应标识。

这些数据属于敏感诊断数据。交付和分析时应遵守以下要求：

1. 只向获得授权的人员提供。
2. 不共享浏览器 Cookie、Session 或生产 API Key。
3. 优先提供限定时间和限定 `callId` 的数据，而不是整个日志目录。
4. 传输前根据业务要求脱敏电话号码、姓名、地址、订单号及工具结果。
5. 分析完成后按照项目的数据保留要求删除临时副本。

## 3. 前置条件与鉴权

通过应用访问时，调用方必须满足以下条件：

- 应用已配置非零的 `AICC_SYSTEM_LOGS_PORT`；
- 独立日志查看器正在本机对应端口运行；
- 调用凭据拥有 `logs:read` scope；
- 使用有效的应用 Session Cookie，或 `Authorization: Bearer <API_KEY>`。

不要把真实 Cookie 或 API Key 写入交接文档、脚本或工单。建议由接收方在自己的安全环境中注入凭据。

## 4. 请求参数

### 4.1 参数总表

| 参数 | 类型 | 是否可重复 | 匹配方式 | 说明 |
| --- | --- | --- | --- | --- |
| `text` | string | 否 | 不区分大小写的包含匹配 | 在整条日志序列化后的 JSON 文本中搜索。 |
| `event` | string | 否 | 不区分大小写的包含匹配 | 匹配 `event`；没有 `event` 时使用 `msg`，两者都没有时按 `RAW_LOG`。 |
| `events` | string[] | 是 | 不区分大小写的精确匹配，多个值为 OR | 用于选择一个或多个准确事件名。完全去掉该参数表示不按精确事件名过滤。 |
| `callId` | string | 否 | 不区分大小写的包含匹配 | 过滤应用通话 ID。若要求唯一通话，调用方应传完整 ID。 |
| `sipCallId` | string | 否 | 区分大小写的精确匹配 | 尝试解析到应用 `callId`；无法唯一解析时退回原始 `sipCallId` 精确匹配。 |
| `requestId` | string | 否 | 不区分大小写的包含匹配 | 过滤 HTTP/控制请求关联 ID。 |
| `channelId` | string | 否 | 不区分大小写的包含匹配 | 过滤 FreeSWITCH/SIP 通道 ID。 |
| `level` | string | 否 | 不区分大小写的精确匹配 | 常见值为 `INFO`、`WARN`、`ERROR`、`DEBUG`。缺失 level 的记录按 `INFO`。 |
| `group` | string | 否 | 事件分类匹配 | 支持 `http`、`call`、`ai`、`model`、`sse`、`viewer`、`other`。其中 `group=ai` 同时包含 model 类事件。 |
| `from` | ISO 8601 datetime | 否 | 包含边界 | 起始时间，必须携带时区，例如 `2026-12-10T00:00:00+08:00`。 |
| `to` | ISO 8601 datetime | 否 | 包含边界 | 结束时间，必须携带时区；不得早于 `from`。 |
| `limit` | integer | 否 | 1–500 | 每页最多返回的匹配记录数。缺省为 500，大于 500 会按 500 处理。 |
| `cursor` | string | 否 | 不透明游标 | 使用上一页的 `nextCursor`；调用方不得解析、拼接或自行生成。 |

### 4.2 查询全部事件

不带 `events`、`event`、`group` 以及其他筛选条件时，接口不会按事件类型过滤：

```text
GET /api/v1/system-logs/history?limit=500
```

“查询全部”不表示一次响应返回全部日志。调用方必须继续使用 `nextCursor` 分页，直到它为空。

页面默认勾选以下四个事件，所以页面发起的请求通常自动携带四个重复的 `events` 参数：

```text
events=MODEL_BOT_TRANSCRIPT
events=MODEL_CALLER_TRANSCRIPT
events=TOOL_CALL_HANDLED
events=TOOL_CALL_REQUESTED
```

这些值是页面默认筛选，不代表系统只记录四类事件。多个 `events` 之间是 OR，不是 AND。

### 4.3 常用查询

查询一通电话的全部日志：

```text
GET /api/v1/system-logs/history?callId=<完整CALL_ID>&limit=500
```

查询一通电话的 AI 和模型日志：

```text
GET /api/v1/system-logs/history?group=ai&callId=<完整CALL_ID>&limit=500
```

查询模型最终文本和用户最终转写：

```text
GET /api/v1/system-logs/history?callId=<完整CALL_ID>&events=MODEL_CALLER_TRANSCRIPT&events=MODEL_BOT_TRANSCRIPT&limit=500
```

查询带时区的时间范围：

```text
GET /api/v1/system-logs/history?from=2026-12-10T00%3A00%3A00%2B08%3A00&to=2026-12-10T23%3A59%3A59%2B08%3A00&limit=500
```

## 5. 成功响应

### 5.1 响应结构

```json
{
  "records": [
    {
      "time": "2026-12-10T10:00:00.123456789+08:00",
      "level": "INFO",
      "event": "MODEL_ROUND_FINISHED",
      "callId": "example-call-id",
      "logFile": "aicc-20261210-090000.log"
    }
  ],
  "nextCursor": "opaque-cursor-or-null",
  "scannedBytes": 4194304,
  "skippedLines": 0,
  "resolvedCallId": null,
  "warnings": []
}
```

### 5.2 外层字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `records` | object[] | 本页匹配的原生日志对象，顺序通常为从新到旧。 |
| `nextCursor` | string/null | 下一页不透明游标。非空时必须继续查询，即使本页记录少于 `limit`。 |
| `scannedBytes` | integer | 本次请求从日志文件扫描的字节数，不是累计值，也不是返回 JSON 大小。 |
| `skippedLines` | integer | 本次扫描跳过的超长或无法纳入扫描边界的日志行数量。大于零时数据可能不完整。 |
| `resolvedCallId` | string/null | 使用 `sipCallId` 时解析到的应用通话 ID；普通查询通常为空。 |
| `warnings` | string[] | SIP Call-ID 解析等过程产生的警告。非空时分析报告应保留这些警告。 |

## 6. 分页规则

历史查询同时受两个边界控制：

- 每页最多返回 500 条匹配记录；
- 每次请求最多扫描约 4 MiB 日志数据。

因此，本页即使没有达到 `limit`，仍可能返回 `nextCursor`。调用方必须以 `nextCursor` 是否为空作为结束条件，不能以 `records.length < limit` 判断结束。

正确分页流程：

1. 首次请求不传 `cursor`。
2. 读取响应中的 `records`。
3. 若 `nextCursor` 非空，在完全相同的筛选参数上增加或替换 `cursor`。
4. 重复到 `nextCursor` 为 `null` 或空值。
5. 累加每页 `skippedLines`，并保存每页 `warnings`。

伪代码：

```javascript
const base = new URLSearchParams({
  callId: "<完整CALL_ID>",
  limit: "500"
});

const records = [];
let cursor = null;
let skippedLines = 0;

do {
  const params = new URLSearchParams(base);
  if (cursor) params.set("cursor", cursor);

  const response = await fetch(
    "/api/v1/system-logs/history?" + params.toString(),
    { credentials: "include", cache: "no-store" }
  );
  if (!response.ok) throw new Error("history HTTP " + response.status);

  const page = await response.json();
  records.push(...page.records);
  skippedLines += page.skippedLines || 0;
  cursor = page.nextCursor || null;
} while (cursor);
```

游标包含日志文件位置和文件身份。查询期间日志文件被删除、替换或截断时，服务端可能返回 400。此时应丢弃旧游标并从第一页重新查询；不要尝试修复游标。

## 7. 错误响应

| HTTP 状态 | 含义 | 建议处理 |
| --- | --- | --- |
| 400 | 参数无效、时间没有时区、from 晚于 to、游标失效或日志文件发生变化 | 修正参数，或从第一页重新执行整个查询。 |
| 401 | 未登录或凭据无效 | 重新认证；不要自动向他人转发凭据。 |
| 403 | 凭据缺少 `logs:read` scope | 由管理员授予最小必要权限。 |
| 429 | 日志查看器扫描并发已满 | 稍后重试并限制并发；不要高频无退避重试。 |
| 503 | 独立日志查看器不可用，或日志目录无法读取 | 检查查看器服务、端口、日志目录和文件权限。 |

所有响应均设置 `Cache-Control: no-store`。客户端也不应缓存敏感日志。

## 8. records 开放联合类型与公共字段

### 8.1 为什么 records 不是一个固定对象

`records` 是原生日志对象数组。每条记录的具体结构由 `event` 决定，因此它是“开放联合类型”，不是单一 DTO：

```text
HistoryRecord =
  | HttpRequestCompletedRecord
  | CallOperationRequestedRecord
  | CallOperationResultRecord
  | CallCommandRequestedRecord
  | SwitchCommandResultRecord
  | PartyStateChangedRecord
  | SseOpenedRecord
  | SseClosedRecord
  | ModelContentRecord
  | ModelRoundRecord
  | ModelResponseLifecycleRecord
  | ToolCallRecord
  | AudioSummaryRecord
  | RawLogRecord
  | 其他应用原生日志
```

OpenAPI 当前将响应声明为 `object + additionalProperties`，所以分析程序必须：

1. 先读取 `event`；若没有 `event`，再读取 `msg`；两者都不存在时按 `RAW_LOG`；
2. 根据事件类型读取该类型字段；
3. 忽略并保留未知字段，不因新增字段解析失败；
4. 对未知事件按通用日志处理，不得丢弃整页；
5. 不把“字段缺失”转换成 false、0 或空字符串。

### 8.2 公共字段

以下字段可能出现在任意事件中，但除 `logFile` 外都不保证每条记录存在：

| 字段 | JSON 类型 | 是否必有 | 说明 |
| --- | --- | --- | --- |
| `time` | string | 条件必有 | 应用结构化日志的事件时间，通常为带时区 RFC 3339/RFC 3339 Nano。`RAW_LOG` 可能没有。 |
| `level` | string | 条件必有 | 常见为 `DEBUG`、`INFO`、`WARN`、`ERROR`；过滤时缺失值按 `INFO`。 |
| `event` | string | 否 | 结构化事件名，是判定记录类型的首选字段。 |
| `msg` | string | 否 | 人类可读日志消息。部分旧式日志以它作为事件分类来源。 |
| `message` | string | 否 | 部分错误或第三方日志使用的消息字段。 |
| `callId` | string | 否 | 应用通话聚合 ID。单通分析的首选关联键。 |
| `requestId` | string | 否 | HTTP 或控制请求关联 ID。 |
| `channelId` | string | 否 | FreeSWITCH/SIP 通道 ID；一个 `callId` 可关联多个通道。 |
| `partyId` | string | 否 | 通话参与方 ID；一个 `callId` 可包含客户、坐席等多个 party。 |
| `sipCallId` | string | 否 | SIP Call-ID，大小写敏感。 |
| `durationMs` | integer | 否 | 当前事件所描述操作的应用侧耗时，单位毫秒；不是端到端耗时。 |
| `error` | string/object | 否 | 错误描述。结构取决于日志来源，不应假定总是字符串。 |
| `logFile` | string | 是 | History 服务补充的来源文件名，例如 `aicc-20261210-090000.log`。 |

### 8.3 RAW_LOG

日志行不是 JSON 对象时，服务端不会丢弃它，而是转换为：

```json
{
  "level": "INFO",
  "event": "RAW_LOG",
  "msg": "原始日志行文本",
  "logFile": "aicc-20261210-090000.log"
}
```

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `level` | string | 是 | 固定为 `INFO`。 |
| `event` | string | 是 | 固定为 `RAW_LOG`。 |
| `msg` | string | 是 | UTF-8 解码后的原始行；非法 UTF-8 字节使用替换字符。 |
| `logFile` | string | 是 | 来源文件名。 |

`RAW_LOG` 没有结构化语义，只能作为文本证据，不能可靠提取 callId、状态或耗时。

### 8.4 HTTP_REQUEST_COMPLETED

表示一个普通 HTTP 请求已经从处理器返回或异常中止。成功的 SSE 长连接不产生这条普通完成日志。

| 字段 | JSON 类型 | 必有 | 值/说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `HTTP_REQUEST_COMPLETED`。 |
| `requestId` | string | 是 | 请求关联 ID。 |
| `method` | string | 是 | HTTP 方法，例如 `GET`、`POST`。 |
| `route` | string | 是 | 路由模板；没有匹配时为 `UNMATCHED`，不记录原始敏感 URL。 |
| `status` | integer | 是 | 最终 HTTP 状态码；请求正常返回但未显式写状态时按 200。 |
| `outcome` | string | 是 | `RETURNED`：处理器返回；`ABORTED`：处理器未正常返回。 |
| `durationMs` | integer | 是 | 请求进入中间件到结束的应用侧耗时。 |
| `responseBytes` | integer | 是 | 响应记录器观察到的已写字节数。 |
| `isCanceled` | boolean | 是 | 记录时请求 context 是否已取消。 |

该事件不包含请求体、响应体或查询参数。`status=2xx` 也不证明下游电话设备或模型完成了业务动作。

### 8.5 CALL_OPERATION_REQUESTED

表示一个已校验的 HTTP 通话控制请求进入现有 Service 调用。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `CALL_OPERATION_REQUESTED`。 |
| `requestId` | string | 是 | 发起该操作的 HTTP 请求 ID。 |
| `callId` | string | 是 | 被控制的应用通话 ID。 |
| `operation` | string | 是 | 对应路由模板，用于区分应答、保持、取回、挂断等操作。 |

该事件表示操作请求到达 Service，不表示交换机接受或实际状态改变。

### 8.6 CALL_OPERATION_RESULT

表示 HTTP 通话控制调用返回。

| 字段 | JSON 类型 | 必有 | 值/说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `CALL_OPERATION_RESULT`。 |
| `requestId` | string | 是 | 与请求事件相同。 |
| `callId` | string | 是 | 被控制的通话 ID。 |
| `operation` | string | 是 | 与请求事件相同的路由模板。 |
| `outcome` | string | 是 | `ACCEPTED`、`UNCONFIRMED` 或 `FAILED`。 |
| `durationMs` | integer | 是 | Service 调用耗时。 |

`UNCONFIRMED` 表示 ESL 超时：命令可能稍后仍被执行。不得自动重试挂断或转接，应继续检查实际 party 状态或后台任务结果。

### 8.7 CALL_COMMAND_REQUESTED

表示 Coordinator 已将业务操作解析到具体交换机通道，并准备调用 Adapter。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `CALL_COMMAND_REQUESTED`。 |
| `callId` | string | 是 | 应用通话 ID。 |
| `channelId` | string | 是 | 实际被控制的通道 ID。 |
| `operation` | string | 是 | 结构化操作名，例如 `ANSWER`、`HOLD`、`RETRIEVE`；其他控制操作按实现扩展。 |

应使用 `callId + channelId` 区分同一通话中的不同腿。

### 8.8 SWITCH_COMMAND_RESULT

表示 Adapter 向 FreeSWITCH 发出的选定命令已经返回或超时。

| 字段 | JSON 类型 | 必有 | 值/说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `SWITCH_COMMAND_RESULT`。 |
| `command` | string | 是 | 经过清理的命令名称，不含完整敏感命令参数。 |
| `outcome` | string | 是 | `ACCEPTED`、`UNCONFIRMED` 或 `FAILED`。 |
| `durationMs` | integer | 是 | Adapter 等待命令结果的耗时。 |
| `channelId` | string | 条件必有 | 对选定通话控制命令记录，最长 128 字符；其他 DEBUG 命令可能没有。 |

`ACCEPTED` 是交换机命令层结果，不等于被叫接听、客户听到音频或最终业务成功。

### 8.9 PARTY_STATE_CHANGED

只有 party 状态实际改变时才产生；非法或重复转换不会伪造状态事件。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `PARTY_STATE_CHANGED`。 |
| `callId` | string | 是 | 通话 ID。 |
| `partyId` | string | 是 | 发生变化的参与方 ID。 |
| `channelId` | string | 是 | 该参与方的通道 ID；部分边界状态可能为空字符串。 |
| `fromState` | string | 是 | 变化前的 party 状态。 |
| `state` | string | 是 | 变化后的 party 状态。 |
| `trigger` | string | 是 | 触发状态机转换的内部标准化原因。 |
| `cause` | string | 是 | 释放原因；非释放转换通常为空值。 |

这是一条 party 级事件，不是整个 call 的最终状态。分析通话结束必须检查所有相关 party 和最终 CDR。

### 8.10 SSE_OPENED

表示应用事件流连接已建立。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `SSE_OPENED`。 |
| `requestId` | string | 是 | 当前 SSE 请求 ID。 |
| `replayedEvents` | integer | 是 | 建连时从内存环重放的事件数量。 |
| `isReset` | boolean | 是 | resume 点是否已离开内存环、客户端是否需要重新同步快照。 |

### 8.11 SSE_CLOSED

表示应用事件流连接结束。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `SSE_CLOSED`。 |
| `requestId` | string | 是 | 与对应 `SSE_OPENED` 相同。 |
| `reason` | string | 是 | 应用观察到的关闭原因；具体值可随实现扩展。 |
| `durationMs` | integer | 是 | 连接持续时间。 |

SSE 打开、写入或监听器执行都不能证明浏览器最终完成渲染。

### 8.12 AUDIO_SUMMARY

在 AI 通话 teardown 时记录 RTP 健康统计。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `AUDIO_SUMMARY`。 |
| `framesSent` | integer | 是 | RTP 会话发送的帧数。 |
| `idleFrames` | integer | 是 | 发送侧空闲帧计数。 |
| `lateTicks` | integer | 是 | 发送时钟迟到 tick 数。 |
| `framesLost` | integer | 是 | 入站抖动统计判断的丢失帧数。 |
| `framesDroppedLate` | integer | 是 | 因过晚到达而丢弃的帧数。 |
| `framesFilled` | integer | 是 | 为维持时钟而填充的帧数。 |
| `framesDroppedRx` | integer | 是 | RTP 接收侧丢弃帧数。 |

这些是应用媒体边界统计，不是录音、逐帧跟踪或客户设备的收听证明。

### 8.13 其他原生日志

应用还会产生没有稳定大写 `event` 名称的诊断日志，例如 flow、RTP、SIP、首媒体、转接和挂断说明。History 会原样返回这些 JSON 对象。它们的字段是实现细节，不属于当前 OpenAPI 的封闭响应类型。

分析程序对这类记录应：

- 保存完整对象；
- 使用 `event` 或 `msg` 展示；
- 只在字段存在时读取；
- 不根据文本位置构造未经验证的业务结论；
- 在需要建立稳定数据产品前，先为目标事件补充正式结构化契约。

## 9. 模型调用相关事件

### 9.1 ModelContent 公共字段

以下事件通过同一个分片记录器写入，除各事件专属字段外，都包含：

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 具体模型事件名。 |
| `contentId` | string | 是 | 本次逻辑内容的 UUID。 |
| `contentParts` | integer | 是 | 总分片数，最小为 1。 |
| `contentPart` | integer | 是 | 当前分片号，从 1 开始。 |
| `content` | string | 是 | 当前 UTF-8 内容分片，每片最多约 16 KiB，不切断 UTF-8 字符。 |
| `contentFormat` | string | 条件必有 | `JSON` 或 `TEXT`。 |
| `callId` | string | 上下文必有 | 通常由通话 logger 自动附加；若是无通话上下文的模型日志则可能缺失。 |

必须先按第 11 节重组分片，再解析 `contentFormat=JSON` 的内容。

### 9.2 MODEL_MESSAGE_SENDING

表示应用已编码好一个模型控制消息，准备发送。它记录在网络写入之前。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_MESSAGE_SENDING`。 |
| `direction` | string | 是 | 固定为 `OUTBOUND`。 |
| `wireType` | string | 是 | 供应商协议消息类型，见下表。 |
| `contentFormat` | string | 是 | 当前为 `JSON`。 |
| `contentId/contentParts/contentPart/content` | mixed | 是 | ModelContent 分片字段。 |

Realtime 路径当前记录的 `wireType`：

| wireType | 内容及分析用途 |
| --- | --- |
| `session.update` | 会话配置、standing instructions、工具定义、音频/转写/语音参数；也是 Realtime prompt 的主要入参。 |
| `response.create` | 请求生成一轮响应；可能携带本轮临时 override instructions，也可能是沿用会话状态的空请求。 |
| `response.cancel` | 请求供应商取消仍在生成的响应。 |
| `conversation.item.create` | 创建文本 cue、工具结果或其他会话项。 |
| `conversation.item.delete` | 从供应商会话历史删除指定项。 |
| `conversation.item.truncate` | 将已播放一部分的输出截断到应用估算的播放位置。 |
| `input_audio_buffer.commit` | 提交供应商输入音频缓冲区；不包含音频正文日志。 |
| `input_audio_buffer.clear` | 清空输入音频缓冲区。 |

Doubao 路径当前记录的 `wireType`：

| wireType | 内容及分析用途 |
| --- | --- |
| `session.create` | 创建会话，包含初始 instructions 和工具等配置。 |
| `session.update` | 更新会话配置；可能再次携带完整工具定义。 |
| `speech_text_buffer.commit` | 要求模型准确说出的文本。 |
| `conversation.item.create` | 创建工具结果或文本会话项。 |
| `response.cancel` | 取消当前响应。 |
| `session.close` | 请求关闭会话。 |

限制：

- 该事件只证明应用准备并尝试发送，不能证明网络写入成功；
- 必须用相同 `contentId` 的 `MODEL_MESSAGE_RESULT` 检查本地发送结果；
- 即使结果为 `SENT`，仍不证明供应商接受或执行，需检查供应商确认、后续响应或 error；
- 音频字节不进入 `content`。

### 9.3 MODEL_MESSAGE_RESULT

表示 `MODEL_MESSAGE_SENDING` 对应消息的本地网络发送结果。

| 字段 | JSON 类型 | 必有 | 值/说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_MESSAGE_RESULT`。 |
| `contentId` | string | 是 | 与对应发送记录相同，是两类记录的关联键。 |
| `outcome` | string | 是 | `SENT`：连接发送方法成功；`FAILED`：发送方法报错。 |
| `durationMs` | integer | 是 | 编码完成后执行连接发送调用的耗时。 |

该事件不含供应商业务确认。分析“模型是否收到请求”时必须避免把 `SENT` 写成“模型已接受”。

### 9.4 MODEL_MESSAGE_RECEIVED

表示应用收到并选择保留的供应商协议消息。原始供应商 JSON 在重组后的 `content` 中，音频负载和 session 中的 `client_secret`/`api_key` 会被删除。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_MESSAGE_RECEIVED`。 |
| `direction` | string | 是 | 固定为 `INBOUND`。 |
| `wireType` | string | 是 | 供应商协议消息类型。 |
| `responseId` | string | 是 | 可为空字符串；能解析到响应时为供应商响应 ID。 |
| `itemId` | string | 是 | 可为空字符串；能解析到输出项时为供应商 item ID。 |
| `providerTurn` | integer | 条件必有 | 应用为该供应商会话计算的轮次序号。 |
| `promptId` | string | 条件必有 | 本轮开始时最近一次 session 配置的 `contentId`，可为空。 |
| `contentFormat` | string | 是 | 当前为 `JSON`。 |
| ModelContent 分片字段 | mixed | 是 | 原始协议 JSON 的安全副本。 |

Realtime 当前会保留的主要入站 `wireType`：

- `session.created`、`session.updated`；
- `response.audio_transcript.done`、`response.output_audio_transcript.done`；
- `response.text.done`、`response.output_text.done`；
- `response.function_call_arguments.done`；
- `conversation.item.input_audio_transcription.completed`、`conversation.item.input_audio_transcription.failed`；
- `conversation.item.created`、`conversation.item.added`、`conversation.item.retrieved`、`conversation.item.deleted`、`conversation.item.truncated`；
- `response.output_item.done`、`response.content_part.done`；
- `error`。

Doubao 当前还可能保留 `conversation.item.added`、`session.closed`、`response.canceled` 等协议消息。

未列出的高频音频 delta 不会作为完整协议 JSON 写入 History。文本 delta 会被聚合，而不是逐个 delta 返回。

### 9.5 MODEL_ROUND_STARTED

这是模型供应商响应轮次的开始记录，结构与 ModelContent 相同，`content` 保存触发开始的原始协议消息。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_ROUND_STARTED`。 |
| `direction` | string | 是 | 固定为 `INBOUND`。 |
| `wireType` | string | 是 | Realtime 通常为 `response.created`；Doubao 通常为 `response.output_audio.started`。 |
| `responseId` | string | 是 | 供应商响应 ID；供应商缺失时可能为空。 |
| `itemId` | string | 是 | 供应商输出项 ID，可为空。 |
| `providerTurn` | integer | 是 | 当前供应商会话内从 1 递增的轮次。 |
| `promptId` | string | 是 | 本轮创建时最后一次已尝试 session 配置的 `contentId`，可为空字符串。 |
| `contentFormat` | string | 是 | `JSON`。 |
| ModelContent 分片字段 | mixed | 是 | 原始开始消息。 |

`promptId` 表示最近一次尝试的配置，不单独证明该配置被供应商接受；应关联对应 `MODEL_MESSAGE_RESULT` 和 session 确认。

### 9.6 MODEL_ROUND_FINISHED

表示供应商协议报告一轮结束。它和 `MODEL_RESPONSE_FINISHED` 不在同一抽象层：前者是供应商协议观测，后者是应用会话处理观测。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_ROUND_FINISHED`。 |
| `direction` | string | 是 | 固定为 `INBOUND`。 |
| `wireType` | string | 是 | Realtime 为 `response.done`；Doubao 可能为 `response.output_audio.done` 或 `response.done`。 |
| `responseId` | string | 是 | 对应供应商响应 ID，可为空。 |
| `itemId` | string | 是 | 对应 item ID，可为空。 |
| `providerTurn` | integer | 条件必有 | 能关联当前轮次时存在。 |
| `promptId` | string | 条件必有 | 能关联当前轮次时存在。 |
| `generationMs` | integer | 条件必有 | 应用从观察到轮次开始到观察到结束的耗时。 |
| `firstAudioMs` | integer | 条件必有 | 轮次开始到第一段模型音频到达应用；没有音频时缺失。 |
| `callerToFirstAudioMs` | integer | 条件必有 | 已知用户停止说话时间且第一段音频不早于它时存在。 |
| `contentFormat` | string | 是 | `JSON`。 |
| ModelContent 分片字段 | mixed | 是 | 安全处理后的供应商结束消息，可能包含 status、usage 和错误详情。 |

`content` 内部字段由供应商协议决定，不是 History 固定 schema。解析器应先判断供应商/`wireType`，再读取字段；未知字段必须保留。

### 9.7 MODEL_CALLER_TRANSCRIPT

表示应用收到用户语音的最终转写。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_CALLER_TRANSCRIPT`。 |
| `itemId` | string | 是 | 供应商输入项 ID，可为空字符串。 |
| `isFinal` | boolean | 是 | 当前只在最终转写时记录，因此为 `true`。 |
| `contentFormat` | string | 是 | `TEXT`。 |
| ModelContent 分片字段 | mixed | 是 | 用户最终转写文本。 |

它是 ASR 文本，不是原始音频，也不保证每个字都准确。缺失转写不能证明用户没有说话。

### 9.8 MODEL_BOT_TRANSCRIPT

表示应用收到模型输出的最终文本。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_BOT_TRANSCRIPT`。 |
| `turn` | integer | 是 | 应用本地模型轮次编号。 |
| `isFinal` | boolean | 是 | 当前为 `true`。 |
| `isAside` | boolean | 是 | 是否为等待提示等旁白轮次。 |
| `isMuted` | boolean | 是 | 该轮是否被应用静音，不应当作客户听到。 |
| `contentFormat` | string | 是 | `TEXT`。 |
| ModelContent 分片字段 | mixed | 是 | 模型最终生成文本。 |

最终 transcript 只证明模型生成了这些字，不证明音频全部播放。判断播放应结合中断和 `MODEL_PLAYBACK_DRAINED`。

### 9.9 MODEL_RESPONSE_TEXT

保存没有正常形成最终 transcript 的文本，或长流中的阶段性片段。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_RESPONSE_TEXT`。 |
| `responseId` | string | 是 | 供应商响应 ID，可为空。 |
| `itemId` | string | Realtime 必有 | 供应商 item ID，可为空；Doubao 可能没有该字段。 |
| `wireType` | string | Realtime 必有 | 聚合来源，例如去掉 `.delta` 后的文本类型；Doubao 可能没有。 |
| `contentIndex` | integer | Realtime 必有 | 供应商内容段索引。 |
| `providerTurn` | integer | Doubao 条件必有 | Doubao 路径的供应商轮次。 |
| `promptId` | string | Doubao 条件必有 | Doubao 路径关联的配置内容 ID。 |
| `isFinal` | boolean | 是 | 固定为 `false`。 |
| `reason` | string | 是 | 常见为 `STREAM_CHUNK`、`RESPONSE_ENDED`、`PREEMPTED`；其他原因可扩展。 |
| `contentFormat` | string | 是 | `TEXT`。 |
| ModelContent 分片字段 | mixed | 是 | 尚未完成或分段保存的模型文本。 |

如果同一 turn/item 后续存在完整 `MODEL_BOT_TRANSCRIPT` 或 done 文本，分析时应识别重叠，不能把 partial 和 final 计算成两次回复。

### 9.10 MODEL_TOOL_ARGUMENTS

当前主要由 Doubao 协议边界单独记录完整工具参数；Realtime 的相同证据通常位于 `MODEL_MESSAGE_RECEIVED` 的 `response.function_call_arguments.done` 中。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_TOOL_ARGUMENTS`。 |
| `direction` | string | 是 | `INBOUND`。 |
| `wireType` | string | 是 | 当前为 `response.function_call_arguments.done`。 |
| `responseId` | string | 是 | 供应商响应 ID。 |
| `toolCallId` | string | 是 | 工具调用关联 ID。 |
| `toolName` | string | 是 | 模型请求的工具名称。 |
| `contentFormat` | string | 是 | `JSON`；内容也可能是 JSON 字符串形式的参数。 |
| ModelContent 分片字段 | mixed | 是 | 完整工具参数。 |

### 9.11 MODEL_CONTENT_FAILED

内容记录器无法生成 `contentId` 时产生。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_CONTENT_FAILED`。 |
| `level` | string | 是 | `WARN`。 |
| `msg` | string | 是 | 当前为无法标识模型内容的说明。 |

出现该事件表示某段模型内容没有正常写入，后续分析不得宣称对话或协议数据完整。

### 9.12 应用侧模型响应生命周期

这些事件来自 `aicall.Session`，描述应用如何处理模型轮次，不直接等同于供应商协议消息。

#### MODEL_RESPONSE_STARTED

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_RESPONSE_STARTED`。 |
| `turn` | integer | 是 | 应用本地轮次。 |
| `isSpokenLine` | boolean | 是 | 是否为应用要求模型说出的 authored line。 |

#### MODEL_RESPONSE_FINISHED

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_RESPONSE_FINISHED`。 |
| `turn` | integer | 是 | 应用本地轮次。 |
| `hasAudio` | boolean | 是 | 应用是否观察到该轮产生音频。 |
| `isAbandoned` | boolean | 是 | 该轮是否被供应商/会话标记为放弃。 |
| `isAside` | boolean | 是 | 是否为旁白轮次。 |

该事件表示模型停止生成，不表示客户已经听完。

#### MODEL_RESPONSE_INTERRUPTED

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_RESPONSE_INTERRUPTED`。 |
| `turn` | integer | 是 | 被中断的应用轮次。 |
| `reason` | string | 是 | 供应商标准化后的中断原因，例如语音打断；值可扩展。 |
| `isCurrent` | boolean | 是 | 中断事件是否属于当前活动轮次。 |

#### MODEL_PLAYBACK_DRAINED

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `MODEL_PLAYBACK_DRAINED`。 |
| `turn` | integer | 是 | 对应应用轮次。 |
| `hasAudio` | boolean | 是 | 该轮是否产生音频。 |
| `isAside` | boolean | 是 | 是否为旁白轮次。 |

它表示应用播放队列已排空，不是物理设备收听证明。

### 9.13 模型入参判定

模型入参不是单一字段。完整分析至少关联：

1. `MODEL_MESSAGE_SENDING(session.create/session.update)`：会话级 instructions、工具和音频配置；
2. `MODEL_MESSAGE_SENDING(response.create)`：本轮临时 override；
3. `MODEL_MESSAGE_SENDING(conversation.item.create)`：工具结果、cue 和会话项；
4. `MODEL_CALLER_TRANSCRIPT`：应用最终收到的用户文本证据；
5. 相同 `contentId` 的 `MODEL_MESSAGE_RESULT`：本地发送结果。

音频输入本身不记录，因此不能仅凭 History 重放完整模型请求。

### 9.14 模型出参判定

模型出参至少关联：

1. `MODEL_ROUND_STARTED/FINISHED`：供应商轮次、状态、usage 和时延；
2. `MODEL_MESSAGE_RECEIVED`：供应商保留的终止协议消息；
3. `MODEL_BOT_TRANSCRIPT`：最终模型文本；
4. `MODEL_RESPONSE_TEXT`：未完成或分段文本；
5. `MODEL_TOOL_ARGUMENTS` 或 function-call 协议消息：工具请求参数；
6. `TOOL_CALL_REQUESTED/HANDLED`：应用是否执行及结果。

### 9.15 模型、供应商和参数识别

实际供应商和模型可能来自部署 Profile、每通电话的模型配置和供应商会话响应。分析时按以下证据优先级核实：

1. 当前通话对应的 `session.created/session.updated` 原始响应；
2. 当前通话发出的 `session.create/session.update` 原始请求；
3. 同一通话上下文中的结构化 provider/model 字段；
4. 部署配置的 `AICC_PROVIDER` 和 `AICC_PROVIDER_MODEL`，仅作为默认值。

不要仅凭最终回复风格推断模型。部分供应商会忽略或只回显 model 字段；Doubao 的引擎由协议客户端选择，`AICC_PROVIDER_MODEL` 不适用于该路径。

### 9.16 Token 和性能指标

供应商若在 `response.done` 中返回 usage，原始内容可能包含：

- input/prompt tokens；
- output/completion tokens；
- total tokens；
- 供应商特有的缓存 token 明细。

当前接口不把 usage 归一化为固定顶层字段，分析程序需要解析 `MODEL_ROUND_FINISHED.content` 中的供应商 JSON。供应商不返回的字段不能补造。

性能字段：

| 字段 | 准确含义 |
| --- | --- |
| `generationMs` | 应用观察到供应商响应创建到 response.done 的时间。 |
| `firstAudioMs` | 响应创建到第一段模型音频到达应用的时间。不是文本模型的首 token 时间。 |
| `callerToFirstAudioMs` | 应用观察到用户停止说话到第一段模型音频到达的时间。 |

只有同时存在可靠 token usage 和 `generationMs` 时，分析方才能自行计算近似 tokens/s；语音流的该比率不能与纯文本推理服务直接比较。

## 10. 工具调用相关事件

### 10.1 TOOL_CALL_REQUESTED

表示模型工具请求已进入应用工具处理链。工具名和调用 ID 会截断到最多 128 字符后写入日志。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `TOOL_CALL_REQUESTED`。 |
| `callId` | string | 是 | 当前 AI 通话 ID，由通话 logger 上下文附加。 |
| `turn` | integer | 是 | 发出该工具请求的应用模型轮次。 |
| `tool` | string | 是 | 标准化后的工具名称，日志中最长 128 字符。 |
| `toolCallId` | string | 是 | 模型供应商提供的工具调用 ID，日志中最长 128 字符。 |
| `node` | string | 是 | 工具到达时 flow 所在节点 ID。 |

该事件不包含完整参数。参数应从相同 `callId + toolCallId` 的 `MODEL_TOOL_ARGUMENTS` 或 `MODEL_MESSAGE_RECEIVED` 原始 function-call 消息取得。

### 10.2 TOOL_CALL_HANDLED

该事件由 deferred 日志在工具处理函数退出时写入，所以只要进程正常执行到函数退出就应出现。

| 字段 | JSON 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `event` | string | 是 | 固定为 `TOOL_CALL_HANDLED`。 |
| `callId` | string | 是 | 当前 AI 通话 ID。 |
| `turn` | integer | 是 | 与请求相同的应用模型轮次。 |
| `tool` | string | 是 | 与请求相同的工具名称。 |
| `toolCallId` | string | 是 | 与请求相同的工具调用 ID。 |
| `node` | string | 是 | 工具被判断时的原节点。 |
| `movedTo` | string | 是 | 工具导致 flow 移动后的目标节点；没有移动时为空字符串。 |
| `isGuardRefusal` | boolean | 是 | `true` 表示工具被应用保护规则拒绝，没有按模型请求执行原业务动作。 |
| `isOk` | boolean | 是 | 应用依据工具输出判断的成功标志。拒绝、业务失败或异常通常为 false。 |
| `durationMs` | integer | 是 | 从开始处理到退出的应用侧耗时。 |

`isOk=true` 只说明工具输出满足应用成功判断，不证明外部系统后续状态永久成功。`isGuardRefusal=true` 时应优先报告“被保护规则拒绝”，不能只写“工具失败”。

### 10.3 工具参数

工具参数有两种记录路径：

1. `MODEL_TOOL_ARGUMENTS`：字段见 9.10，`content` 是完整参数文本；
2. `MODEL_MESSAGE_RECEIVED`：重组 `content` 后，在供应商 JSON 的 function-call item 中读取：
   - `call_id`：与 `toolCallId` 对应；
   - `name`：工具名；
   - `arguments`：模型生成的参数，通常是 JSON 字符串。

`arguments` 是不可信的模型输出。解析失败、字段缺失或不符合工具 schema 时，应报告原始值和解析错误，不能擅自修复后当作模型原始参数。

### 10.4 工具结果

`TOOL_CALL_HANDLED` 只记录摘要状态，不记录完整工具业务结果。完整结果通常位于：

```text
event = MODEL_MESSAGE_SENDING
wireType = conversation.item.create
```

重组并解析 `content` 后，常见结构是：

- `item.type=function_call_output`，`item.call_id` 对应工具调用，`item.output` 为结果；
- 或 item 的 `role=tool`，`content[].text` 保存工具结果。

结果 JSON 的业务字段由具体工具定义，History 接口不对其建立统一 schema。常见的 `ok`、`code`、`hint`、`message` 等字段只能按目标工具契约解释。

### 10.5 关联与缺失处理

工具调用必须按 `callId + toolCallId` 关联，不要仅依赖时间相邻关系。一个模型响应可以请求多个工具，第一项工具还可能改变 flow 节点。

状态判断：

- 只有 `TOOL_CALL_REQUESTED`：应用收到请求，但没有找到完成证据；
- 存在 `TOOL_CALL_HANDLED` 且 `isGuardRefusal=true`：请求被业务保护规则拒绝；
- `isGuardRefusal=false + isOk=true`：应用工具处理返回成功；
- `isGuardRefusal=false + isOk=false`：工具处理没有成功；
- 找到发送给模型的结果：只能说明应用尝试把该结果发送给模型；
- 还需关联 `MODEL_MESSAGE_RESULT` 才能判断本地发送是否成功；
- 即便发送为 `SENT`，仍不能证明供应商采用了结果。

## 11. 长内容分片与重组

完整 prompt、协议 JSON 或转写可能拆成多条记录。相关字段：

| 字段 | 含义 |
| --- | --- |
| `contentId` | 一段逻辑内容的唯一关联 ID。 |
| `contentPart` | 当前分片序号，从 1 开始。 |
| `contentParts` | 预期总分片数。 |
| `contentFormat` | 常见值为 `JSON` 或 `TEXT`。 |
| `content` | 当前分片文本。 |

正确重组算法：

1. 以 `callId + contentId` 分组，不能仅按 `contentId`。
2. 按数字 `contentPart` 升序排列。
3. 检查分片数量是否等于 `contentParts`。
4. 检查分片序号是否从 1 连续到 `contentParts`。
5. 完整时直接连接各分片 `content`，不要添加换行。
6. 缺片时保留已有内容，并在分析结果中明确标记“不完整”；不得静默拼接后宣称完整。
7. `contentFormat=JSON` 时，在完整拼接后再执行 JSON 解析。

示例：

```javascript
function assemble(records) {
  const groups = new Map();

  for (const record of records) {
    if (!record.callId || !record.contentId || typeof record.content !== "string") continue;
    const key = record.callId + "\\n" + record.contentId;
    if (!groups.has(key)) groups.set(key, new Map());
    groups.get(key).set(record.contentPart || 1, record);
  }

  const result = [];
  for (const parts of groups.values()) {
    const ordered = [...parts.entries()].sort((a, b) => a[0] - b[0]);
    const first = ordered[0][1];
    const expected = first.contentParts || 1;
    const complete =
      ordered.length === expected &&
      ordered.every(([part], index) => part === index + 1);

    result.push({
      ...first,
      isComplete: complete,
      content: ordered.map(([, record]) => record.content).join(
        complete ? "" : "\\n[缺失日志片段]\\n"
      )
    });
  }
  return result;
}
```

## 12. 组装模型执行时间线

若需要生成类似“LLM → 工具 → LLM”的执行时间线，建议使用以下关联键：

| 层级 | 主关联键 | 辅助字段 |
| --- | --- | --- |
| 通话 | `callId` | DID、channelId、时间 |
| 模型轮次 | `responseId` | `providerTurn`、`promptId` |
| 模型内容项 | `itemId` | `responseId`、`wireType` |
| 工具调用 | `toolCallId` | `tool`/`toolName`、turn、phase |
| 分片内容 | `callId + contentId` | `contentPart` |

推荐顺序：

1. 按 `callId` 分组。
2. 重组所有 `contentId` 分片。
3. 将 `MODEL_ROUND_STARTED` 与相同 `responseId` 的 `MODEL_ROUND_FINISHED` 配对。
4. 将工具参数、请求、处理结果和发送回模型的结果按 `toolCallId` 配对。
5. 按原始 `time` 排序；同一时间戳应保留原始读取顺序或事件因果关联。
6. 对缺少开始、结束或工具结果的步骤明确标记“不完整”，不要补造。

系统当前没有跨所有步骤统一生成的 execution ID。模型轮次可使用 `responseId`，工具步骤使用 `toolCallId`；若分析平台要求单一 ID，应在平台侧创建派生 ID，并标明它不是服务端原始字段。

## 13. 不能从当前日志可靠获得的内容

以下内容不能通过现有 History 可靠获得：

1. **供应商内部隐藏思考过程或 Chain of Thought。** 应用只能记录供应商实际返回的数据。
2. **供应商内部 prompt。** 应用能看到自己发送的 prompt，看不到供应商内部追加内容。
3. **未返回的 reasoning 配置或强度。** 当前语音调用链没有统一的 `thinking`/`reasoning_effort` 字段。
4. **真实文本首 token 时间。** 当前有 `firstAudioMs`，不能改名冒充首 token。
5. **用户确实听到了全部模型文本。** `MODEL_BOT_TRANSCRIPT` 表示模型生成了文本，不是物理播放证明；应结合 `isMuted`、中断和 `MODEL_PLAYBACK_DRAINED`。
6. **工具请求一定执行成功。** 必须找到并检查对应的 `TOOL_CALL_HANDLED`。
7. **模型供应商一定接受了请求。** `MODEL_MESSAGE_RESULT=SENT` 只表示本地传输成功，应结合供应商确认、响应或错误。
8. **原始音频。** 模型协议日志会移除音频负载。

如果供应商未来显式返回 `reasoning_summary` 等公开字段，可以保存并展示该返回字段，但不得将它描述为未公开的完整内部思考过程。

## 14. 数据完整性与分析口径

分析报告必须遵守以下口径：

- `skippedLines > 0`：注明日志可能不完整；
- `warnings` 非空：原样保留警告；
- 分页中途失败：不得把已取得的页面描述为完整结果；
- 日志缺失：只能说明“没有找到证据”，不能证明事件没有发生；
- 进程崩溃：可能缺少最终 summary 或 teardown 日志；
- 日志轮换或删除：只能分析仍在磁盘上的文件；
- 同一模型文本可能同时出现在流片段和最终 transcript：应按 turn/item 去重，不能计算成两轮；
- 日志时间是应用观察时间，不代表供应商内部推理阶段时间；
- 一个通话有多个 party/channel：不能仅靠相邻日志判断同一条腿；
- TURN_DONE/模型生成结束不等于 PLAYBACK_DONE/用户听完。

## 15. 建议交付包

向分析人员交付时，建议包含：

1. 本文档；
2. 通过接口完整分页取得的原始 JSON，推荐保存为 JSON Lines 或包含页元数据的 JSON；
3. 查询条件清单：
   - 接口环境；
   - 查询时间；
   - from/to；
   - callId/requestId/channelId；
   - group/event/events/level/text；
   - 是否从第一页查询到 `nextCursor=null`；
4. 汇总信息：
   - 总页数；
   - 总 records 数；
   - 累计 scannedBytes；
   - 累计 skippedLines；
   - 所有 warnings；
5. 脱敏说明；
6. 分析目标，例如“还原模型入出参”“统计工具成功率”或“生成每通执行时间线”。

不要只交付浏览器中当前可见的 500 条记录；它只是完整查询结果的一页。

## 16. 接收方验收清单

- [ ] 能访问文档和数据文件，而不是发送方电脑上的本地路径链接；
- [ ] 明确查询环境和时间范围；
- [ ] 已遍历到 `nextCursor` 为空；
- [ ] 保存了每页 `warnings` 和 `skippedLines`；
- [ ] 长内容已按 `callId + contentId + contentPart` 正确重组；
- [ ] 模型轮次按 `responseId` 关联；
- [ ] 工具调用按 `toolCallId` 关联；
- [ ] 未把 `firstAudioMs` 描述成首 token；
- [ ] 未把模型生成文本描述成用户完整听到；
- [ ] 未把 `SENT` 描述成供应商接受；
- [ ] 未声称获得隐藏思考过程；
- [ ] 已完成敏感字段脱敏和访问控制。

## 17. 实现依据

本说明依据当前仓库中的以下实现：

- `docs/openapi.json`：接口路径、参数、鉴权和 HTTP 状态；
- `internal/httpapi/system_logs_handlers.go`：应用鉴权后的反向代理、参数转发和错误映射；
- `tools/log-viewer/server.py`：过滤、分页、扫描限制、响应结构和游标行为；
- `tools/log-viewer/index.html`：页面默认事件和 History 查询参数；
- `internal/provider/contentlog.go`：Realtime 模型消息、轮次、内容和时延日志；
- `docs/logging.md`：日志语义、模型事件说明及已知边界。

实现发生变化时，应同步更新本文档；尤其要核对 History 响应结构、事件名称、扫描上限和模型协议日志字段。
