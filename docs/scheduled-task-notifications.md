# Scheduled task notifications

Scheduled tasks use a durable delivery queue. There are two task types:

- `BOT_QUEUE_UNAVAILABLE` watches the agents in a bot flow's enabled inbound
  fallback queues. Each task selects one channel: `SMS`, `WEBHOOK`, or
  `DSH_WORKBENCH`.
- `CALL_CHAIN_MONITOR` scans the call-chain read model for warnings and errors.
  It selects one or both of `SMS` and `DSH_WORKBENCH`.

Existing SMS tasks keep their configuration and history when the application
migrates the database.

## Call-chain monitoring

A call-chain task scans `call_chain_summary` and `call_chain_anomalies` in
increments. The scan interval (`scanIntervalSec`, 60 to 86400 seconds, default
300) is set on the task; the background worker checks due tasks once a minute.
`lastCheckedAt` records the last scan. The task starts at enable time, so it
does not replay the historical call chain on creation, and enabling a disabled
task starts a new window.

An incremental scan reads summaries whose `updated_at` advanced within the
task's interval. The cursor keeps one minute of overlap, and a delivery row is
the durable deduplication record: one finding (`taskId`, `callId`,
`anomalyCode`, `anomalyOccurredAt`) produces at most one delivery for a
selected channel and recipient, even when a later call-chain rebuild recreates
the anomaly. Only `WARN`, `ERROR`, and `CRITICAL` anomalies produce
notifications; informational findings are ignored.

An alert contains the caller, callee, call ID, error type, code, and reason.
The server renders the SMS body for the channel's configured signature and
trims the reason when needed to stay within the platform limit. For DSH, the
title and body are generated from the same fields; `dshNotification.title` and
`dshNotification.text` are not used by a call-chain task. The delivery history
keeps the call and anomaly snapshot, the channel, recipient, status, attempts,
provider message ID, and last error.

Channels are multi-select. For a call-chain task:

- `channels` lists the selected channels, and `channel` mirrors the first one
  for clients that still read the legacy field.
- `recipients` is the SMS audience. It is empty when SMS is not selected.
- `dshRecipients` is the DSH audience. `dshNotification.channelCode` and
  `dshNotification.targetType` describe the destination; `USER` requires raw
  employee UIDs, `DEPARTMENT` requires exact department names, and `ALL`
  requires exactly `[ALL]`.
- `window` is not used by a call-chain task, and `thresholdSec` is absent.

For example:

```json
{
  "name": "通话链路监听任务",
  "type": "CALL_CHAIN_MONITOR",
  "isEnabled": true,
  "channel": "SMS",
  "channels": ["SMS", "DSH_WORKBENCH"],
  "scanIntervalSec": 300,
  "recipients": ["13800138000"],
  "dshRecipients": ["2078974"],
  "dshNotification": { "targetType": "USER", "channelCode": "10190" }
}
```

The test-notification endpoint sends a synthetic warning through every
selected channel and recipient. It is rate-limited to one request per minute
per task by the same rule as the other task types. Existing queue-availability
tasks, including DSH tasks that keep their audience in `recipients`, are
unchanged.

## DSH workbench

Configure the backend environment, then restart the application:

```dotenv
AICC_SCHEDULED_TASK_DSH_MCP_URL=https://workbench.example.com/api/mcp/connectors/your-connector-id
AICC_SCHEDULED_TASK_DSH_MCP_TOKEN=your-bearer-token
```

The token is the bearer value without the `Bearer ` prefix. Keep it in the
deployment's secret environment, outside Git. Both values are required for the
channel to appear as configured. The endpoint must support Streamable HTTP MCP
and authorize the `voice_notify` tool. Listing a tool does not establish that the
credential may invoke it. An invalid credential is reported in delivery history.

In **Manage / Scheduled tasks**, create or edit a task and choose **DSH workbench**.
The monitored bot, availability threshold and daily window work as for SMS.
Enter the **Hotel channel number**, for example `10190`. The channel type is
`hotel` and notifications are sent as `SYSTEM`. Both the recipient UID and hotel
channel number come from the task form, never from a shared deployment default.
Choose an audience:

| Audience | Recipients | Delivery behavior |
| --- | --- | --- |
| `USER` | Raw numeric employee UIDs, up to 10 | One delivery per user in the selected hotel |
| `DEPARTMENT` | Exact department names, up to 10 | Includes descendants; one delivery per department |
| `ALL` | The UI fills `ALL` automatically | One delivery to everyone in the selected hotel channel |

Avoid overlapping departments, as the tool is invoked separately for each
department. Enter a raw UID such as `2078974`; the backend sends the tool a
`userId` of `2078974_hotel_10190` when the channel number is `10190`. Do not enter
the composite ID in the form. UIDs and channel numbers remain strings, preserving
leading zeros. Obtain UIDs and exact department names from the workbench administrator.
Organization lookup is not required; some
connector credentials expose `resolve_assignee_user` but forbid invoking it.

Optional title and content apply to both alerts and tests. Empty values use the
default task and queue message. The maximum lengths are 200 and 2000 Unicode
characters respectively. Test notifications really send to the chosen audience,
including everyone when `ALL` is selected. Tests are rate limited to once per
minute per task and are available even when automatic monitoring is disabled.

API clients can use the same existing task endpoints. Example request body:

```json
{
  "name": "Front desk availability",
  "type": "BOT_QUEUE_UNAVAILABLE",
  "flowId": "0199f3a2-7c41-7d22-9b1e-000000000001",
  "thresholdSec": 1800,
  "isEnabled": true,
  "channel": "DSH_WORKBENCH",
  "recipients": ["2078974"],
  "dshNotification": {
    "targetType": "USER",
    "channelCode": "10190",
    "title": "Front desk unavailable",
    "text": "Please check agent availability and phone registration."
  }
}
```

DSH tasks require `dshNotification.channelCode` (1 to 40 digits). Employee UIDs
contain 1 to 60 digits. Legacy tasks without a channel number remain readable;
edit them to supply their hotel channel before saving or testing. Already queued
legacy deliveries fail before contacting MCP rather than using an inferred hotel.
For `ALL`,
send `"recipients": ["ALL"]` and `"targetType": "ALL"`. The MCP URL and token are
never accepted from browser requests or returned by the task API.

## Delivery and failure handling

The backend initializes an MCP session, sends `notifications/initialized`, then
calls `tools/call` with `name=voice_notify`. It accepts JSON and SSE responses,
uses the negotiated protocol and session headers, and closes stateful sessions.
It uses `senderType=SYSTEM`, `channelType=hotel` and the task's `channelCode`.
For example, a USER notification contains:

```json
{
  "senderType": "SYSTEM",
  "targetType": "USER",
  "channelType": "hotel",
  "channelCode": "10190",
  "recipients": [{"userId": "2078974_hotel_10190"}],
  "title": "Front desk unavailable",
  "text": "Please check agent availability and phone registration."
}
```

The delivery stores its audience, hotel channel, title and text as an enqueue-time snapshot.
Editing a task does not change the contents of an already queued test or erase
its history. Configuration changes cancel obsolete pending automatic alerts.
Recovery cancels retries for the previous unavailability episode.

`ACCEPTED` means the MCP tool completed without a reported error; it does not mean
an employee listened to the notification. Failures have stable diagnostic codes
without credentials or raw upstream responses. Failures before dispatch and
HTTP 429 may retry with the existing bounded backoff. A lost or malformed response
after dispatch, a dispatch HTTP 5xx, or a tool error without an explicit guarantee
of no dispatch is `UNKNOWN` and is not automatically retried: `voice_notify` does
not advertise an idempotency key, so replay could notify people twice.

Migration 59 adds the channel and notification snapshots. Rolling it back removes
DSH tasks (including their history) and DSH delivery records before restoring the
old channel constraints. Tasks that still use SMS or webhook keep their other
delivery records. Migration 72 adds the call-chain task fields, channels,
call-chain delivery snapshots, and the durable deduplication index; rolling it
back removes call-chain tasks and their deliveries before restoring the
queue-task schema.
