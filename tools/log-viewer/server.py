# SPDX-License-Identifier: Apache-2.0
"""Standalone, read-only companion for the static log viewer. Python 3.10+."""

from __future__ import annotations

import argparse
import base64
import binascii
from collections import deque
from contextlib import ExitStack
from datetime import datetime, timezone
import hashlib
import hmac
import ipaddress
import json
import os
from pathlib import Path
import queue
import re
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit
import uuid
from callback_api import CallbackUnavailable, callback_tasks
from call_trace import call_trace, resolve_call_id


MAX_LINE_BYTES = 256 * 1024
MAX_READ_BYTES = 512 * 1024
HISTORY_SIZE = 1000
CLIENT_QUEUE_SIZE = 1000
HISTORY_SCAN_BYTES = 4 * 1024 * 1024
HISTORY_PAGE_SIZE = 500


def event_category(record: dict) -> str:
    event = str(record.get("event") or record.get("msg") or "RAW_LOG")
    for category, pattern in (
        ("http", r"^HTTP_"), ("call", r"^(CALL_|SWITCH_|PARTY_)"),
        ("model", r"^MODEL_"), ("sse", r"^SSE_"), ("viewer", r"^(VIEWER_|RAW_LOG$)"),
        ("ai", r"^(TOOL_|AUDIO_|ai |rtp |flow |tool |first (media|bot audio)|turn latency|transferring the caller|hanging up after the farewell)"),
        ("call", r"^(sip |invite |no ack for accepted invite|media never started|media went dead)"),
    ):
        if re.search(pattern, event):
            return category
    return "other"


def history_page(log_dir: Path, params: dict, resolved_call_id=None) -> dict:
    def value(key: str) -> str:
        return params.get(key, [""])[0]

    limit = min(max(int(value("limit") or HISTORY_PAGE_SIZE), 1), HISTORY_PAGE_SIZE)
    filters = {key: value(key).strip().lower() for key in
               ("text", "event", "callId", "sipCallId", "requestId", "channelId", "level", "group")}
    filters["sipCallId"] = value("sipCallId").strip()
    selected_events = {event.strip().lower() for event in params.get("events", []) if event.strip()}
    bounds = {}
    for key in ("from", "to"):
        if value(key):
            bound = datetime.fromisoformat(value(key).replace("Z", "+00:00"))
            if bound.tzinfo is None:
                raise ValueError("history time bounds require a timezone")
            bounds[key] = bound.timestamp()
    if bounds.get("from", float("-inf")) > bounds.get("to", float("inf")):
        raise ValueError("start time must not be after end time")

    def matches(record: dict) -> bool:
        event = str(record.get("event") or record.get("msg") or "RAW_LOG")
        if selected_events and event.lower() not in selected_events:
            return False
        group = filters["group"]
        category = event_category(record)
        if group in {"http", "call", "ai", "model", "sse", "viewer", "other"}:
            if category != group and not (group == "ai" and category == "model"):
                return False
        if filters["event"] and filters["event"] not in event.lower():
            return False
        if any(filters[key] and filters[key] not in str(record.get(key, "")).lower()
               for key in ("callId", "requestId", "channelId")):
            return False
        if (filters["sipCallId"] and str(record.get("sipCallId", "")) != filters["sipCallId"]
                and not (resolved_call_id and str(record.get("callId", "")).lower() == resolved_call_id)):
            return False
        if filters["level"] and str(record.get("level", "INFO")).lower() != filters["level"]:
            return False
        if filters["text"] and filters["text"] not in json.dumps(record, ensure_ascii=False, separators=(",", ":")).lower():
            return False
        if bounds:
            try:
                stamp = datetime.fromisoformat(record["time"].replace("Z", "+00:00"))
                if stamp.tzinfo is None:
                    stamp = stamp.replace(tzinfo=timezone.utc)
                timestamp = stamp.timestamp()
            except (KeyError, TypeError, AttributeError, ValueError, OverflowError):
                return False
            if timestamp < bounds.get("from", float("-inf")) or timestamp > bounds.get("to", float("inf")):
                return False
        return True

    paths = sorted((path for path in log_dir.glob("aicc-*.log")
                    if path.is_file() and not path.is_symlink() and path.resolve().parent == log_dir.resolve()), reverse=True)
    position = None
    identity = None
    if value("cursor"):
        try:
            cursor = json.loads(base64.b64decode(value("cursor"), altchars=b"-_", validate=True))
            filename, position, identity = cursor
            if not isinstance(filename, str) or type(position) is not int or position < 0:
                raise ValueError()
            paths = paths[next(index for index, path in enumerate(paths) if path.name == filename):]
        except (ValueError, TypeError, StopIteration, binascii.Error):
            raise ValueError("history cursor is invalid or its file is no longer available") from None
    records = []
    scanned_bytes = 0
    skipped_lines = 0
    next_cursor = None
    for path in paths:
        with path.open("rb") as stream:
            stat = os.fstat(stream.fileno())
            current_identity = [stat.st_dev, stat.st_ino]
            if position is not None and (identity != current_identity or position > stat.st_size):
                raise ValueError("history file changed; run the query again")
            end = stat.st_size if position is None else position
            start = max(0, end - (HISTORY_SCAN_BYTES - scanned_bytes))
            stream.seek(start)
            content = stream.read(end - start)
        scanned_bytes += len(content)
        boundary = start
        if start:
            newline = content.find(b"\n")
            if newline < 0:
                content = b""
                skipped_lines += 1
            else:
                boundary += newline + 1
                content = content[newline + 1:]
                if boundary == end:
                    boundary = end if end - start < HISTORY_SCAN_BYTES else start
        lines = content.split(b"\n")
        offset = end - len(lines.pop())
        for line in reversed(lines):
            offset -= len(line) + 1
            if len(line) > MAX_LINE_BYTES:
                skipped_lines += 1
                continue
            if line:
                record = parse_line(line, path)
                record.setdefault("logFile", path.name)
                if matches(record):
                    records.append(record)
                    if len(records) == limit:
                        boundary = offset
                        break
        if boundary > 0:
            next_cursor = base64.urlsafe_b64encode(json.dumps([path.name, boundary, current_identity]).encode()).decode()
            break
        position, identity = None, None
        if len(records) == limit or scanned_bytes >= HISTORY_SCAN_BYTES:
            remaining = paths[paths.index(path) + 1:]
            if remaining:
                next_path = remaining[0]
                stat = next_path.stat()
                next_cursor = base64.urlsafe_b64encode(json.dumps(
                    [next_path.name, stat.st_size, [stat.st_dev, stat.st_ino]]).encode()).decode()
            break
    return {"records": records, "nextCursor": next_cursor, "scannedBytes": scanned_bytes, "skippedLines": skipped_lines}


def parse_line(line: bytes, path: Path) -> dict:
    text = line.decode("utf-8", errors="replace").rstrip("\r")
    try:
        record = json.loads(text)
        if isinstance(record, dict):
            return record
    except (ValueError, RecursionError):
        pass
    return {"level": "INFO", "event": "RAW_LOG", "msg": text, "logFile": path.name}


def latest_log(log_dir: Path) -> Path | None:
    # Filenames contain start timestamps. An old process writing its final
    # line must not switch the viewer away from the newer process's file.
    return max((path for path in log_dir.glob("aicc-*.log") if path.is_file()), default=None)


class LogHub:
    def __init__(self, log_dir: Path) -> None:
        self.log_dir = log_dir
        self.history: deque[tuple[str, dict]] = deque(maxlen=HISTORY_SIZE)
        self.clients: set[queue.Queue] = set()
        self.lock = threading.Lock()
        self.stop_event = threading.Event()
        self.sequence = 0
        self.prefix = uuid.uuid4().hex
        self.path: Path | None = None
        self.identity: tuple[int, int] | None = None
        self.offset = 0
        self.partial = b""
        self.skipping = False
        self.error: str | None = None

    def publish(self, record: dict) -> None:
        with self.lock:
            self.sequence += 1
            entry = (f"{self.prefix}:{self.sequence}", record)
            self.history.append(entry)
            for client in self.clients:
                try:
                    client.put_nowait(entry)
                except queue.Full:
                    # An observer must never hold the reader. Signal a gap
                    # rather than silently claiming complete delivery.
                    while True:
                        try:
                            client.get_nowait()
                        except queue.Empty:
                            break
                    client.put_nowait(("", {"level": "WARN", "event": "VIEWER_GAP",
                                             "msg": "客户端处理过慢，部分日志已跳过，请查询原始文件。"}))
                    client.put_nowait(entry)

    def subscribe(self, limit: int, after: str = "") -> tuple[queue.Queue, list, bool]:
        client: queue.Queue = queue.Queue(maxsize=CLIENT_QUEUE_SIZE)
        with self.lock:
            history = list(self.history)
            ids = [entry[0] for entry in history]
            gap = bool(after and after not in ids)
            if after in ids:
                replay = history[ids.index(after) + 1:]
            else:
                replay = history[-limit:] if limit else []
            self.clients.add(client)
        return client, replay, gap

    def unsubscribe(self, client: queue.Queue) -> None:
        with self.lock:
            self.clients.discard(client)

    def poll(self) -> None:
        try:
            path = latest_log(self.log_dir)
            if path is None:
                if self.error != "missing":
                    self.publish({"level": "INFO", "event": "VIEWER_WAITING", "msg": "等待 aicc-*.log 文件。"})
                self.error = "missing"
                return
            with path.open("rb") as stream:
                stat = os.fstat(stream.fileno())
                identity = (stat.st_dev, stat.st_ino)
                changed = self.path != path or self.identity != identity
                if changed or stat.st_size < self.offset:
                    self.path, self.identity = path, identity
                    self.offset, self.partial, self.skipping = 0, b"", False
                    if stat.st_size > MAX_READ_BYTES:
                        # Start within a bounded recent window, at a line boundary.
                        stream.seek(stat.st_size - MAX_READ_BYTES)
                        stream.readline(MAX_LINE_BYTES)
                        self.offset = stream.tell()
                        stream.seek(self.offset - 1)
                        self.skipping = stream.read(1) != b"\n"
                    self.publish({"level": "INFO", "event": "VIEWER_FILE", "logFile": path.name,
                                  "logPath": str(path.resolve()),
                                  "msg": "正在读取日志文件；初始实时缓存最多 512 KiB / 1000 条，较早日志请使用查询历史。"})
                stream.seek(self.offset)
                data = stream.read(MAX_READ_BYTES)
                self.offset = stream.tell()
            self.error = None
            lines = (self.partial + data).split(b"\n")
            self.partial = lines.pop()
            for line in lines:
                if self.skipping:
                    self.skipping = False
                elif len(line) > MAX_LINE_BYTES:
                    self._oversized()
                elif line:
                    self.publish(parse_line(line, path))
            if len(self.partial) > MAX_LINE_BYTES:
                self.partial = b""
                if not self.skipping:
                    self._oversized()
                self.skipping = True
        except OSError as error:
            error_name = type(error).__name__
            if self.error != error_name:
                self.publish({"level": "WARN", "event": "VIEWER_READ_ERROR", "errorType": error_name,
                              "msg": "无法读取日志目录或文件，请检查路径与读取权限。"})
            self.error = error_name

    def _oversized(self) -> None:
        self.publish({"level": "WARN", "event": "VIEWER_LINE_SKIPPED",
                      "msg": "单条日志超过 256 KiB，已跳过；请查询原始文件。"})

    def watch(self) -> None:
        while not self.stop_event.wait(0.5):
            self.poll()


def handler_for(hub: LogHub, credentials: dict | None = None, fs_log_dir=None, sip_log_dir=None, fs_timezone="UTC", scan_slots=None):
    page = Path(__file__).with_name("index.html").read_bytes()
    callbacks_script = Path(__file__).with_name("callbacks.js").read_bytes()
    export_script = Path(__file__).with_name("conversation-export.js").read_bytes()
    trace_script = Path(__file__).with_name("call-trace.js").read_bytes()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, format, *args) -> None:
            pass

        def do_GET(self) -> None:
            if credentials and not self.is_authorized():
                self.send_response(401)
                self.send_header("WWW-Authenticate", 'Basic realm="AICC logs", charset="UTF-8"')
                self.send_header("Content-Length", "0")
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
                return
            parsed = urlsplit(self.path)
            if scan_slots is not None and parsed.path in ("/history", "/call-trace", "/callback-tasks"):
                if not scan_slots.acquire(blocking=False):
                    self.send_error(429, "Log viewer is busy; retry shortly")
                    return
                try:
                    self.serve_path(parsed)
                finally:
                    scan_slots.release()
                return
            self.serve_path(parsed)

        def serve_path(self, parsed) -> None:
            if parsed.path in ("/", "/callbacks.js", "/conversation-export.js", "/call-trace.js"):
                content = {"/": page, "/callbacks.js": callbacks_script, "/conversation-export.js": export_script,
                           "/call-trace.js": trace_script}[parsed.path]
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8" if parsed.path == "/" else "text/javascript; charset=utf-8")
                self.send_header("Content-Length", str(len(content)))
                self.send_header("Cache-Control", "no-store")
                self.send_header("X-Content-Type-Options", "nosniff")
                self.end_headers()
                self.wfile.write(content)
            elif parsed.path == "/call-trace":
                try:
                    payload = call_trace(hub.log_dir, parse_qs(parsed.query).get("callId", [""])[0],
                                         fs_log_dir, sip_log_dir, fs_timezone)
                    status = 200
                except (ValueError, TypeError, KeyError):
                    status, payload = 400, {"error": "请提供有效的通话 ID，或能唯一关联通话的 SIP Call-ID。"}
                except OSError:
                    status, payload = 503, {"error": "无法读取链路日志，请检查日志目录和读取权限。"}
                content = json.dumps(payload, ensure_ascii=False).encode()
                self.send_response(status)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(content)))
                self.send_header("Cache-Control", "no-store")
                self.send_header("X-Content-Type-Options", "nosniff")
                self.end_headers()
                self.wfile.write(content)
            elif parsed.path == "/callback-tasks":
                try:
                    payload = callback_tasks(parse_qs(parsed.query).get("callId", [""])[0])
                    status = 200
                except ValueError:
                    status, payload = 400, {"error": "请提供有效的通话 ID。"}
                except CallbackUnavailable as error:
                    status, payload = 503, {"error": str(error)}
                content = json.dumps(payload, ensure_ascii=False).encode()
                self.send_response(status)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(content)))
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
                self.wfile.write(content)
            elif parsed.path == "/events":
                self.events(parse_qs(parsed.query))
            elif parsed.path == "/history":
                try:
                    params = parse_qs(parsed.query)
                    identifier = params.get("sipCallId", [""])[0].strip()
                    resolved_call_id = None
                    resolution_warnings = set()
                    if identifier:
                        try:
                            resolved_call_id = resolve_call_id(hub.log_dir, identifier, fs_log_dir, resolution_warnings)
                        except ValueError:
                            resolution_warnings.add("SIP Call-ID 未能唯一关联通话；当前只匹配原日志中完全相同的 sipCallId 字段。")
                    result = history_page(hub.log_dir, params, resolved_call_id)
                    result["resolvedCallId"] = resolved_call_id
                    result["warnings"] = sorted(resolution_warnings)
                except (ValueError, TypeError, RecursionError):
                    self.send_error(400, "Invalid history query or expired cursor; run the query again")
                    return
                except OSError:
                    self.send_error(503, "Cannot read history files; check the log directory and permissions")
                    return
                payload = json.dumps(result, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(payload)))
                self.send_header("Cache-Control", "no-store")
                self.send_header("X-Content-Type-Options", "nosniff")
                self.end_headers()
                self.wfile.write(payload)
            else:
                self.send_error(404)

        def is_authorized(self) -> bool:
            header = self.headers.get("Authorization", "")
            if len(header) > 4096:
                return False
            scheme, _, token = header.partition(" ")
            if scheme.lower() != "basic":
                return False
            try:
                user, separator, password = base64.b64decode(token, validate=True).decode("utf-8").partition(":")
            except (ValueError, UnicodeError, binascii.Error):
                return False
            return bool(separator) and hmac.compare_digest(user.encode(), credentials["username"].encode()) and hmac.compare_digest(
                hashlib.sha256(password.encode()).hexdigest(), credentials["passwordHash"])

        def events(self, params: dict) -> None:
            try:
                limit = min(max(int(params.get("tail", ["300"])[0]), 0), HISTORY_SIZE)
            except ValueError:
                limit = 300
            client, replay, gap = hub.subscribe(limit, self.headers.get("Last-Event-ID", ""))
            self.connection.settimeout(10)
            try:
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                self.send_header("Cache-Control", "no-store")
                self.send_header("X-Accel-Buffering", "no")
                self.end_headers()
                self.wfile.write(b"retry: 2000\n\n")
                current = latest_log(hub.log_dir)
                metadata = {"logPath": str(current.resolve()) if current else "",
                            "logDirectory": str(hub.log_dir.resolve())}
                self.wfile.write(("event: log-source\ndata: " + json.dumps(metadata, ensure_ascii=False)
                                  + "\n\n").encode("utf-8"))
                if gap:
                    self.send_event("", {"level": "WARN", "event": "VIEWER_GAP",
                                         "msg": "断线超出缓存或查看服务已重启，已加载近期日志；请查询原始文件补全。"})
                for entry in replay:
                    self.send_event(*entry)
                self.wfile.flush()
                while not hub.stop_event.is_set():
                    try:
                        self.send_event(*client.get(timeout=10))
                    except queue.Empty:
                        self.wfile.write(b": keep-alive\n\n")
                        self.wfile.flush()
            except OSError:
                pass
            finally:
                hub.unsubscribe(client)

        def send_event(self, entry_id: str, record: dict) -> None:
            payload = json.dumps(record, ensure_ascii=False, separators=(",", ":"))
            self.wfile.write(f"id: {entry_id}\n".encode())
            self.wfile.write(f"data: {payload}\n\n".encode("utf-8"))
            self.wfile.flush()

    return Handler


def main() -> None:
    parser = argparse.ArgumentParser(description="Standalone read-only log viewer (Python 3.10+)")
    parser.add_argument("--log-dir", type=Path, required=True)
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=9080)
    parser.add_argument("--proxy-port", type=int, metavar="PORT",
                        help="Optional loopback listener for the authenticated Go proxy")
    parser.add_argument("--password-file", type=Path, help="JSON with username and SHA-256 passwordHash for browser login")
    parser.add_argument("--fs-log-dir", type=Path, default=os.environ.get("LOG_VIEWER_FS_LOG_DIR") or None, help="Optional read-only FreeSWITCH log directory")
    parser.add_argument("--sip-log-dir", type=Path, default=os.environ.get("LOG_VIEWER_SIP_LOG_DIR") or None, help="Optional sanitized SIP JSON evidence directory")
    parser.add_argument("--fs-timezone", default=os.environ.get("LOG_VIEWER_FS_TIMEZONE", "UTC"), help="Timezone used by FreeSWITCH file timestamps")
    args = parser.parse_args()
    if args.proxy_port is not None and not 1 <= args.proxy_port <= 65535:
        parser.error("--proxy-port must be between 1 and 65535")
    if not args.log_dir.is_dir():
        parser.error(f"log directory does not exist: {args.log_dir}")
    credentials = None
    if args.password_file:
        try:
            credentials = json.loads(args.password_file.read_text(encoding="utf-8"))
            if not isinstance(credentials.get("username"), str) or not credentials["username"]:
                raise ValueError("username is required")
            digest = credentials.get("passwordHash", "")
            if not isinstance(digest, str) or len(digest) != 64 or any(character not in "0123456789abcdef" for character in digest):
                raise ValueError("passwordHash must be a SHA-256 hex digest")
        except (OSError, ValueError, AttributeError) as error:
            parser.error(f"invalid password file: {type(error).__name__}")
    try:
        is_loopback = ipaddress.ip_address(args.host).is_loopback
    except ValueError:
        is_loopback = args.host == "localhost"
    if not is_loopback and not credentials:
        parser.error("--password-file is required when listening outside loopback")
    hub = LogHub(args.log_dir)
    with ExitStack() as stack:
        server = stack.enter_context(ThreadingHTTPServer(
            (args.host, args.port), handler_for(hub, credentials, args.fs_log_dir, args.sip_log_dir, args.fs_timezone)))
        if args.proxy_port:
            proxy = stack.enter_context(ThreadingHTTPServer(
                ("127.0.0.1", args.proxy_port), handler_for(hub, None, args.fs_log_dir, args.sip_log_dir,
                                                         args.fs_timezone, threading.BoundedSemaphore(2))))
            threading.Thread(target=proxy.serve_forever, name="log-viewer-proxy", daemon=True).start()
            stack.callback(proxy.shutdown)
        hub.poll()
        worker = threading.Thread(target=hub.watch, name="log-viewer-tail", daemon=True)
        worker.start()
        print(f"Log viewer: http://{args.host}:{server.server_address[1]}/ (Ctrl+C to stop)", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
        finally:
            hub.stop_event.set()
            worker.join(timeout=2)


if __name__ == "__main__":
    main()
