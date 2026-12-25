# Server resource usage

The application samples the current server's resource usage in the background
and shows a dashboard in the **Manage / Scheduled tasks** page. Collection is
built in: there is no task to create or enable.

## Metrics and collection

Each sample contains:

- CPU usage percentage across all cores, computed from the delta between two
  `/proc/stat` reads.
- 1, 5 and 15 minute load averages from `/proc/loadavg`.
- Used and total physical memory from `/proc/meminfo`, using `MemAvailable` when
  the kernel provides it and `MemFree + Buffers + Cached` otherwise.
- Used and total bytes of the root filesystem from `statfs("/")`.

The worker samples immediately at startup and then every 30 seconds. After
each insert it deletes samples older than 3 days, so the table holds at most
72 hours of history. The root filesystem is the one visible to the application
process; in a container that is the container's root mount.

Collection reads Linux procfs and is unavailable on other operating systems.
On those platforms the worker logs that collection is unavailable once and
exits; the API still answers with whatever history exists.

## API

`GET /server-usage` uses the existing `scheduledtasks:read` scope.

| Query | Meaning |
| --- | --- |
| `windowSec` | Lookback window in seconds, 60 to 259200 (3 days). Defaults to 3600. |

The response is a `ServerUsageSnapshot` with the requested `windowSec`,
`sampleIntervalSec` (30), `retentionSec` (259200), the latest sample when one
exists, and `samples` ordered oldest first. A window longer than 360 samples is
averaged into at most 360 buckets so the dashboard stays lightweight.

## Threshold alerts

The same dashboard configures per-metric alerts. CPU, memory and disk each have
a threshold percentage from 0 to 100; 0 disables that metric. Alerts are off
until enabled, and enabling requires at least one threshold above 0, at least
one notification channel and its recipients. Saving a configuration resets the
breached state and cancels pending non-test deliveries.

After every stored sample the worker compares the sample with the enabled
thresholds. A metric alerts when its usage reaches its threshold and was not
already breached; it alerts once per crossing and alerts again only after a
sample below its threshold clears the breached state. Each breach enqueues one
delivery per selected channel and recipient through the same SMS and DSH
workbench senders as the other scheduled tasks; the title and body are
generated from the metric, current value, threshold and sample time. Delivery
status, attempts and retries match the call-chain monitor queue
(`PENDING`, `SENDING`, `ACCEPTED`, `FAILED`, `UNKNOWN`, `CANCELLED`).

## API

`GET /server-usage` uses the existing `scheduledtasks:read` scope.

| Query | Meaning |
| --- | --- |
| `windowSec` | Lookback window in seconds, 60 to 259200 (3 days). Defaults to 3600. |

The response is a `ServerUsageSnapshot` with the requested `windowSec`,
`sampleIntervalSec` (30), `retentionSec` (259200), the latest sample when one
exists, and `samples` ordered oldest first. A window longer than 360 samples is
averaged into at most 360 buckets so the dashboard stays lightweight.

Alerts use the same scopes as the other scheduled tasks:

| Operation | Meaning |
| --- | --- |
| `GET /server-usage/alert-config` | Read thresholds, channels, recipients, breached metrics and the channels this deployment can send with (`scheduledtasks:read`). |
| `PUT /server-usage/alert-config` | Save thresholds and destinations; a stale `revision` is `409 CONFLICT` (`scheduledtasks:write`). |
| `POST /server-usage/alert-config/test-notification` | Enqueue one test notification per configured channel and recipient, at most once per minute (`scheduledtasks:write`). |
| `GET /server-usage/alert-config/deliveries` | List the 30 most recent deliveries, newest first (`scheduledtasks:read`). |

## Dashboard

The scheduled-tasks page adds a **Server resource usage** section below the
call-chain monitors. It shows the latest CPU, memory and root disk usage as
cards (with load averages and byte totals), three percentage trend charts side
by side (CPU, memory, root disk) and 1 hour, 6 hours, 24 hours and 3 day range
buttons. It refreshes every 30 seconds and shows an empty state until the first
sample arrives. Below the charts, the threshold alert settings carry the three
thresholds, SMS and DSH destinations, an enable switch, a save button, a test
notification button and the recent delivery history.

## Storage

Migration `00074_server_usage_samples.sql` creates `server_usage_samples`, with
an index on `sampled_at` for the time-window query and the retention delete.
Rows are pruned by the worker, not by a database job.

Migration `00075_server_usage_alerts.sql` creates the single-row
`server_usage_alert_config` table (revision, enable switch, thresholds,
channels, recipients, DSH destination, breached metrics and last test time) and
`server_usage_alert_deliveries` with a due-delivery index for the claim query.
Notification content is derived in memory and only the rendered text/options
are stored on each delivery.
