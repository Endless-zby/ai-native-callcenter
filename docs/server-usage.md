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

## Dashboard

The scheduled-tasks page adds a **Server resource usage** section below the
call-chain monitors. It shows the latest CPU, memory and root disk usage as
cards (with load averages and byte totals), one percentage trend chart per
metric, and 1 hour, 6 hours, 24 hours and 3 day range buttons. It refreshes
every 30 seconds and shows an empty state until the first sample arrives.

## Storage

Migration `00074_server_usage_samples.sql` creates `server_usage_samples`, with
an index on `sampled_at` for the time-window query and the retention delete.
Rows are pruned by the worker, not by a database job.
