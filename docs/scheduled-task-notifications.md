# Scheduled task notifications

Queue availability tasks use a durable delivery queue. Each task selects one
channel: `SMS`, `WEBHOOK`, or `DSH_WORKBENCH`. Existing SMS tasks keep their
configuration and history when the application migrates the database.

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
Choose an audience:

| Audience | Recipients | Delivery behavior |
| --- | --- | --- |
| `USER` | Workbench user IDs, up to 10 | One delivery per user; may include the sender |
| `DEPARTMENT` | Exact department names, up to 10 | Includes descendants, excludes the sender; one delivery per department |
| `ALL` | The UI fills `ALL` automatically | One delivery to everyone in the current channel except the sender |

Avoid overlapping departments, as the tool is invoked separately for each
department. IDs belong to DSH, not the call center. Obtain IDs and exact department
names from the workbench administrator. Organization lookup is not required; some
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
  "recipients": ["workbench-user-id"],
  "dshNotification": {
    "targetType": "USER",
    "title": "Front desk unavailable",
    "text": "Please check agent availability and phone registration."
  }
}
```

Omitting `dshNotification` defaults to `USER` and the default message. For `ALL`,
send `"recipients": ["ALL"]` and `"targetType": "ALL"`. The MCP URL and token are
never accepted from browser requests or returned by the task API.

## Delivery and failure handling

The backend initializes an MCP session, sends `notifications/initialized`, then
calls `tools/call` with `name=voice_notify`. It accepts JSON and SSE responses,
uses the negotiated protocol and session headers, and closes stateful sessions.
It uses `senderType=HUMAN` with the credential's current user and default channel;
it does not impersonate a separate system user or override channel routing.

The delivery stores its audience, title and text as an enqueue-time snapshot.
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
delivery records.
