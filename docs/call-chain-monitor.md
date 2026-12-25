# Call-chain monitoring tasks

Call-chain monitors are independent of the bot and queue availability tasks.
They live on the same **Manage / Scheduled tasks** page as a separate section,
but have their own tables, API, worker and form: a monitor has no bot, flow,
queue, fallback-queue threshold or daily check window.

## Configuration

A monitor has a name, an incremental scan interval, one or both notification
channels, channel-specific recipients and an enabled flag.

- `scanIntervalSec` is 60 to 86400 seconds, default 300. The background worker
  checks due monitors once a minute.
- `channels` is a non-empty selection from `SMS` and `DSH_WORKBENCH`; both may
  be selected together.
- `smsRecipients` is required when SMS is selected: mainland China mobile
  numbers, at most 10.
- `dshRecipients` is required when DSH workbench is selected: raw numeric
  employee UIDs (`USER`), exact department names (`DEPARTMENT`), or exactly
  `[ALL]` (`ALL`). `dshNotification.channelCode` names the hotel channel and
  `dshNotification.targetType` names the audience.
- `isEnabled` starts a monitor. A disabled monitor can still send a test
  notification.

The notification title and body are generated from the anomaly. SMS is
trimmed to fit the configured signature. For DSH, configuration carries only
the audience and hotel channel; title and body are generated too.

## Incremental scan

The importer materialises each call's summary and anomalies. A monitor reads
the summaries whose `updated_at` advanced since its previous cursor and only
those findings with severity `WARN`, `ERROR`, or `CRITICAL`.

The cursor keeps one minute of overlap for a summary transaction that commits
while a scan runs. The delivery history is also the deduplication record: one
finding (`taskId`, `callId`, `anomalyCode`, `anomalyOccurredAt`) produces at
most one delivery for a selected channel and recipient, even when a later
call-chain rebuild recreates the anomaly row. Enabling a disabled monitor
starts a new window; it does not replay the history from before it was
enabled.

The alert contains the caller, callee, call ID, severity, issue type, code and
reason. Each delivery stores that snapshot, the channel, recipient, generated
content, status, attempts, provider message ID and last error. The task
history shows the most recent 30 deliveries.

## API

The independent endpoints use the existing `scheduledtasks:read` and
`scheduledtasks:write` scopes:

| Method | Path |
| --- | --- |
| `GET` | `/call-chain-monitor-tasks` |
| `POST` | `/call-chain-monitor-tasks` |
| `PUT` | `/call-chain-monitor-tasks/{taskId}` |
| `DELETE` | `/call-chain-monitor-tasks/{taskId}` |
| `GET` | `/call-chain-monitor-tasks/{taskId}/deliveries` |
| `POST` | `/call-chain-monitor-tasks/{taskId}/test-notification` |

Example body:

```json
{
  "name": "通话链路监听任务",
  "scanIntervalSec": 300,
  "isEnabled": true,
  "channels": ["SMS", "DSH_WORKBENCH"],
  "smsRecipients": ["13800138000"],
  "dshRecipients": ["2078974"],
  "dshNotification": { "targetType": "USER", "channelCode": "10190" }
}
```

The test endpoint sends one synthetic warning per selected channel and
recipient. It is limited to one request per task per minute. A delivery whose
gateway result may have been accepted is `UNKNOWN` and is not retried
automatically; failures before dispatch and explicit retryable failures use
the bounded retry schedule.

Migration 73 creates the independent tables, moves interim call-chain task
rows and their deliveries into them, and restores the original queue-task
schema. Rolling that migration back moves the rows back before restoring the
interim schema.
