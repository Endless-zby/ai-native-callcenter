# AICC log viewer

An independent static page with a read-only Python 3.10+ companion. No build,
pip dependencies, application routes or container restarts are required.
Operational instructions: [Reading logs](../../docs/logging.md#browser-viewer).

## Call chains

The **链路** entry beside a call ID opens a separate **通话链路** dialog.
The existing log list, JSON records and file formats are unchanged. The dialog
reads all retained application process files, correlates the call's channel
IDs with FreeSWITCH logs, and shows caller/callee, SIP Call-IDs, call control,
model/tool milestones and BYE observations in chronological order. Each entry
links the observation to its source filename and line or capture entry.
Refresh reads the files again; **导出链路 JSON** downloads the displayed chain.
No application call-control request, packet capture or log rewrite is performed.
The dialog also renders a **FreeSWITCH 原始日志** section for the same call. It
queries the retained `freeswitch.log*` files by the call's channel IDs and
shows the matching lines with file, line, level, timestamp and a plain-language
explanation, including media lines such as `AUDIO RTP`. Its level checkboxes
filter the displayed lines; `DEBUG` is off by default and the other levels are
on. This section is separate from the selected call-chain events and has its own
line and byte limit; an explicit warning says when it was truncated.

Use the existing **通话 ID** filter for an AICC domain ID. The additional
**SIP Call-ID** filter matches the full application-log field exactly and
case-sensitively in the live view. **查询历史** also resolves the exact SIP ID
to its AICC call ID and returns that call's original records across both SIP
legs, including a caller-side SIP ID found only in FreeSWITCH logs. The same
lookup powers **查看通话链路**. The companion joins the exact FreeSWITCH SIP ID
to its channel and then to the AICC call ID. Matching phone numbers never join
separate calls. An unresolved history query falls back to exact application
field matching with a warning; an unresolved or ambiguous chain lookup fails
explicitly.

The installer discovers `aicc_fs-log` and supplies `LOG_VIEWER_FS_LOG_DIR`.
For a manual launch, use `--fs-log-dir /path/to/freeswitch/log`.
`LOG_VIEWER_FS_TIMEZONE` / `--fs-timezone` defaults to `UTC`; set the actual
FreeSWITCH log timezone when it differs. Configure paths on the same host as
the log files; the viewer does not SSH to another deployment.

Historical ordinary logs do not necessarily contain a phone's User-Agent,
Contact, actual BYE destination, retries or SIP replies. Those fields remain
**未记录** / **未确认**; a FreeSWITCH channel name is never treated as the
packet destination, a released channel is never treated as a received BYE,
and an INVITE's 200 OK never confirms a BYE. An AI-leg BYE during transfer
does not mean the caller's whole call ended.

Optional `LOG_VIEWER_SIP_LOG_DIR` / `--sip-log-dir` reads existing, sanitized
SIP observations: newline-delimited `*.jsonl` objects, or a `*.sip.json` array.
Each object contains `time` (ISO time with timezone), `source`, `destination`,
`startLine` and `headers` (SIP header names with string or string-list values).
These are already-decoded observations, not raw PCAP files. The tool does not
start a capture or turn on FreeSWITCH SIP tracing. Inbound caller INVITEs with
an exactly correlated SIP Call-ID supply the actual device User-Agent (for
example NewRockTech OM20G-4S), source and Contact. The switch's own User-Agent
and another call's device are never substituted. BYE confirmation requires a
matching Call-ID, CSeq, Via branch and reverse endpoint pair. Repeated copies
of the same capture observation are deduplicated; real later retries remain.
Each captured packet carries the call leg it belongs to (`CALLER`, `AI` or
`OTHER`) and its direction relative to the switch. Other legs of the same call
(agent, queue, outbound) are discovered by matching the call's numbers and the
switch address inside the call's time window, because the switch log writes
`(null)` for the Call-ID of an INVITE it sends itself; `channelLegs` maps each
switch channel to its leg for the link-port table.
Only selected SIP headers are returned; authorization headers and bodies are
excluded. Keep capture data in a directory reserved for diagnostic evidence.

The viewer incrementally indexes retained application, FreeSWITCH and SIP
JSONL files in bounded blocks. The first lookup builds an in-memory index;
later lookups index newly appended complete lines and read blocks matching the
exact call, channel or SIP identifier. Old calls remain searchable even when
the retained files exceed 64 MiB. File replacement, truncation and rotation
refresh the index, and evidence retains its original filename and line number.
Restarting the viewer rebuilds the index on the next lookup.

Reads of matching blocks are bounded to 64 MiB per source lookup, 10,000 events
and 8 MiB of retained timeline content. Skipped oversized lines, unreadable files, compressed logs,
truncation, missing starts and missing sources produce visible warnings rather
than a claim of completeness. Compressed history must be decompressed into
a separate diagnostic directory before reading it. The endpoints inherit the
viewer's browser login and never accept a caller-supplied filesystem path.

Copy `call_trace.py`, `log_blocks.py` and `call-trace.js` along with the existing viewer files
when updating an installation. Update only the independent viewer service;
business containers do not need restarting. Standalone viewer routes do not
add an endpoint to the product REST API.

Validation commands:

```sh
python3 -m unittest discover -s tools/log-viewer -p 'test_*.py' -v
node tools/log-viewer/call-trace-browser-test.mjs
```

The call-chain browser check uses a delayed response and a 1024px viewport,
and covers SIP lookup, device provenance, BYE evidence, JSON export, empty and
error states and literal rendering of untrusted strings.

## Observing actual SIP addresses

Ordinary FreeSWITCH `Sending BYE to sofia/...` lines identify a channel,
not the network destination. To populate the actual source/destination IP,
Contact, device User-Agent, BYE retransmissions and SIP responses for future
calls, install the separate passive observer on the switch host:

```sh
bash tools/log-viewer/install-sip-observer.sh 5080,6060
```

The viewer must already be installed, and the host must have `tcpdump`.
This enables `aicc-sip-observer.service` and supplies the viewer's existing
`LOG_VIEWER_SIP_LOG_DIR` through a systemd drop-in. It restarts only the
observer and independent viewer, never the application or FreeSWITCH.
The observer captures the configured UDP signaling ports on the host with
actual packet addresses, decodes headers in memory, and writes sanitized
`sip-observed-*.jsonl` under `/var/lib/aicc-sip-observer`. No PCAP, SIP body,
SDP, authentication header or RTP audio is stored. Files use mode 0600 and
are rotated at 4 MiB with at most 12 files (48 MiB). Both services start on
boot; check `systemctl status aicc-sip-observer` and its journal if evidence
stops arriving. Disable it with `systemctl disable --now aicc-sip-observer`.

The collector supports UDP IPv4/IPv6 SIP with Ethernet, raw IP and Linux
cooked capture headers. IP-fragmented packets, IPv6 extension headers and
TCP/TLS/WSS reassembly/decryption are not supported and are not fabricated
as observations. SIP carried on other ports also requires an explicitly
configured port list. There is no historical backfill: calls made before
the collector starts still show unknown addresses/replies where the original
logs did not record them. Captured SIP messages are additional timeline rows
with actual IP/port endpoints; they do not rewrite old FreeSWITCH records.

The current production viewer is installed at `http://10.1.91.56:9080/`.
Open it in a browser and use its configured independent log-viewer account. It is a separate
systemd service, starts at boot, and does not restart the business containers.
The password was delivered separately and is never committed.

To install this mode on the existing host, copy this directory outside
`/opt/aicc`, then run as root:

```sh
bash tools/log-viewer/install-service.sh 10.1.91.56 9080
```

The installer places `server.py` and `index.html` in `/opt/aicc-log-viewer`,
creates `/etc/aicc-log-viewer.json` with a generated password hash (0600),
prints the initial login once, and enables `aicc-log-viewer.service`. Later
installs retain the login. It only reads the `aicc_app-logs` Docker volume.
Use this HTTP endpoint on the internal network; external access requires TLS
termination. For a temporary loopback-only instance, the commands below also
remain available.

From the repository root:

```sh
python3 tools/log-viewer/server.py --log-dir ./logs
```

Open `http://127.0.0.1:9080/`. Use an SSH tunnel to read a production volume.

For the **System Logs** page in the application, run the installer with a
third argument, for example `bash tools/log-viewer/install-service.sh <lan-ip> 9080 9081`.
Set `AICC_SYSTEM_LOGS_PORT=9081` in the application's environment (in
`deploy/.env` for Compose) and redeploy the application. This requires
the Go process and the viewer to share the host's loopback network. The
loopback listener is for the Go proxy only. Leave it private and route
browser requests through the existing HTTPS application origin. The LAN
listener still requires its existing Basic login.

The application checks `logs:read` on each request. Administrator sessions
receive this scope, and integrations can use a key with that explicit grant.
Keep proxy buffering disabled for `/api/v1/system-logs/events` and let the
proxy pass `Last-Event-ID` through on reconnect. The application renews
log streams once a minute so it can recheck permissions. Two concurrent
history, trace or callback queries and eight simultaneous live streams can
use the application integration.
Keep `server.py`, `index.html`, `callback_api.py`, `callbacks.js` and `conversation-export.js` in the same
directory. To copy this
unpublished tool without changing the production build checkout:

```sh
scp -r tools/log-viewer home@10.1.91.56:/tmp/aicc-log-viewer
ssh home@10.1.91.56
sudo -i
LOG_DIR=$(docker volume inspect --format '{{.Mountpoint}}' aicc_app-logs)
python3 /tmp/aicc-log-viewer/server.py --log-dir "$LOG_DIR"
```

Run tests from the repository root:

```sh
python3 -m unittest discover -s tools/log-viewer -p test_server.py -v
node tools/log-viewer/browser-test.mjs
node --test tools/log-viewer/conversation-export.test.mjs
python3 -m unittest discover -s tools/log-viewer -p test_callback_api.py -v
node tools/log-viewer/callbacks-browser-test.mjs
```

The browser check uses the existing `web/node_modules/playwright` development
dependency and Chromium. Set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to an installed
Chrome/Edge executable if the Playwright browser is not installed.

The **回访任务** column after **原始消息 / 内容** offers **查看回访任务** on
`take_message` records with a domain call ID. It reads the current tasks for
that call from the existing application `GET /api/v1/callbacks?callId=...`
API, including message, telephone number, status, creation time and handler.
It lists all tasks filed by that call; a tool request alone is not proof of a
saved task. Refresh in the dialog reads the current state again. Empty and
failed lookups are shown explicitly. Offline imports need the server viewer
to look up current tasks.

Keep `callbacks.js`, `conversation-export.js` and `callback_api.py` beside `server.py` and `index.html`.
Configure the companion process using `LOG_VIEWER_CALLBACK_API_BASE` (for
example `http://127.0.0.1:8080/api/v1`) and
`LOG_VIEWER_CALLBACK_API_KEY_FILE` (a root-readable file containing a dedicated
API key issued through the application's API with only `calls:read:own`).
The system key reads the pool without acting as an agent; the companion
exposes only a GET lookup by validated call ID. The key remains server-side.
The installer reads optional `/etc/aicc-log-viewer.env`; an existing service
can also use a systemd environment drop-in. The viewer login protects the new
lookup and script. No application restart or database write is needed to
view a task.

Callback validation (2026-12-03): the 25-test Python suite passed 20 runs
(one Windows symlink-permission skip per run). The callback browser check
passed three runs with a 50 ms response delay, covering the column placement,
tool detection, current state refresh, empty/error results and safe multiline
message rendering at 1024px. A production call's saved task was compared with
the existing callback API in Chromium; its message, number and state matched.
The installed viewer's existing history and Chinese analysis were preserved.

Open **选择事件** to select multiple event checkboxes without modifier keys.
Options show the original event name and a Chinese explanation. Common SIP,
RTP, flow, model, call-control and viewer events are available before records
arrive; additional names observed in live, historical or imported records are
retained for the page session, with an explicit fallback for unknown meanings.
Both live and historical event filters use `event`, falling back to `msg` when
no event is present, just like the event column. This includes `rtp started`,
`invite accepted` and `flow entered phase` without rewriting source records.
Each row also shows its derived category: HTTP requests, calls and switch,
model conversations, AI and audio, event streams, viewer diagnostics, or other.
The same classification drives live and historical presets; the broader AI
and audio preset includes model conversations. SIP lifecycle messages belong
to calls and switch, while RTP and flow messages belong to AI and audio.
Selected event names match exactly, with OR between selections. The optional
**事件关键词** input keeps substring matching; it and the other filters still
apply together with the selections. **清空选择** removes the event selections;
**重置筛选** clears all filters. Common dialogue/tool events are always offered,
and observed names remain available when a history query changes the rows.
The selections apply to live filtering, paginated history queries and export.

Click **导出对话 TXT** to download plain UTF-8 text grouped by call ID, with
each call's user speech, model replies, tool arguments and results ordered by
time. Current filters (including event and time) select the calls; the export
then searches all available history for those calls, including dialogue
outside the selection's time range. It follows every history page instead of
exporting only the 500 visible rows. Prompts, synthetic user cues and repeated
wire echoes are omitted. Muted replies, unfinished text, missing tool results
and incomplete fragments are labelled. Generated text does not prove playback
and a tool request does not prove successful execution. Rows without a call
ID cannot select a conversation. Offline imports cannot use this server-only
export. Click again to cancel; changing filters cancels an in-progress export.
At most 1000 calls and 50 MiB of retained dialogue data are accepted; exceeding
either limit fails explicitly rather than silently truncating the download.
Deleted logs cannot be recovered; oversized skipped lines are reported in the
text. Copy the new script along with `server.py` and `index.html` when updating
an installed viewer. Updating source files does not deploy the viewer.

Click **查询历史** to search all server-side `aicc-*.log` files using the
current filters, including previous process files and records beyond the live
cache. Results contain up to 500 matches; **更早记录** loads the next page.
Filters are applied on the server before pagination. Disk reads are bounded
at 4 MiB per request; the browser keeps scanning until the page is full or all
files have been searched. **实时连接** cancels the search and returns to live
logs. History reads do not change the live stream's cursor or log files.

On an existing installation, rerun `install-service.sh` from the updated
directory to install both `server.py` and `index.html`, then refresh the page.
The installer retains the login and restarts only the viewer. Updating the
application checkout or its containers does not update the independent copy
in `/opt/aicc-log-viewer`; updating only the HTML cannot enable history reads.

The small live cache is for investigation, not retention. Reconnects resume from
the viewer's own SSE cursor while it remains cached. An expired cursor or
reader/client overflow is reported as a gap. Browser pause continues receiving
into the bounded buffer; it does not pause application logging. Import and
live filters are local to the browser, and log text is rendered as text.

For model conversations, enter a call ID and choose **模型对话**. Click a
record to see **完整内容**, with multiline JSON string values made readable.
Long messages are merged by `contentId` and numeric `contentPart` order using
all records in the live cache or current history page. Missing parts are
explicitly reported; narrow the query to bring a call's parts onto the same
page or use the original log files. Prompts, customer words, answers and tool bodies
are sensitive diagnostic data. See [Model conversation logs](../../docs/logging.md#read-a-model-conversation)
for event names, timing definitions and the limits of provider visibility.

Validation (2026-12-01): all 12 Python tests passed, including browser-login
protection of both endpoints, partial UTF-8
writes, process-file changes, truncation, bounded reads, slow-client gaps and
HTTP/SSE resume. The Chrome browser check passed live append, all filters,
JSON detail, pause/resume, reconnect deduplication, file changes, clearing,
offline import, literal rendering of HTML-like log text, and 1024px layout.
The production LAN browser check also passed: anonymous requests to the page
and stream returned 401, login worked, and a new application access record
arrived live and matched its request-ID filter. Existing application,
FreeSWITCH and PostgreSQL container IDs remained unchanged; app health
returned 200.

History validation (2026-12-02): the 20-test Python suite completed 20 times
with 19 passes and one Windows symlink-permission skip per run. Chrome checks
passed three consecutive runs with an injected 50 ms delay before history
requests. Coverage includes an old call before 4500 filler records in an
earlier process file, bounded multi-request scanning, page boundaries,
timezone-aware filters, cursor validation, authenticated history access,
returning to live logs and the 1024px layout. No Go packages changed; the
Go-specific `make test-stress` target does not run these standalone tests.
