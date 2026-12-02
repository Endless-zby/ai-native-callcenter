# AICC log viewer

An independent static page with a read-only Python 3.10+ companion. No build,
pip dependencies, application routes or container restarts are required.
Operational instructions: [Reading logs](../../docs/logging.md#browser-viewer).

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
Both `server.py` and `index.html` must be in the same directory. To copy this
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
```

The browser check uses the existing `web/node_modules/playwright` development
dependency and Chromium. Set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to an installed
Chrome/Edge executable if the Playwright browser is not installed.

The small history is for investigation, not retention. Reconnects resume from
the viewer's own SSE cursor while it remains cached. An expired cursor or
reader/client overflow is reported as a gap. Browser pause continues receiving
into the bounded buffer; it does not pause application logging. Import and
filters are local to the browser, and log text is rendered as text.

For model conversations, enter a call ID and choose **模型对话**. Click a
record to see **完整内容**, with multiline JSON string values made readable.
Long messages are merged by `contentId` and numeric `contentPart` order using
all cached records. Missing parts are explicitly reported; use the original
log files for full history. Prompts, customer words, answers and tool bodies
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
