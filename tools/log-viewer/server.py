# SPDX-License-Identifier: Apache-2.0
"""Standalone, read-only companion for the static log viewer. Python 3.10+."""

from __future__ import annotations

import argparse
import base64
import binascii
from collections import deque
import hashlib
import hmac
import ipaddress
import json
import os
from pathlib import Path
import queue
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit
import uuid


MAX_LINE_BYTES = 256 * 1024
MAX_READ_BYTES = 512 * 1024
HISTORY_SIZE = 1000
CLIENT_QUEUE_SIZE = 1000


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
                                  "msg": "正在读取日志文件；初始历史最多 512 KiB / 1000 条。"})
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


def handler_for(hub: LogHub, credentials: dict | None = None):
    page = Path(__file__).with_name("index.html").read_bytes()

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
            if parsed.path == "/":
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Length", str(len(page)))
                self.send_header("Cache-Control", "no-store")
                self.send_header("X-Content-Type-Options", "nosniff")
                self.end_headers()
                self.wfile.write(page)
            elif parsed.path == "/events":
                self.events(parse_qs(parsed.query))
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
    parser.add_argument("--password-file", type=Path, help="JSON with username and SHA-256 passwordHash for browser login")
    args = parser.parse_args()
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
    with ThreadingHTTPServer((args.host, args.port), handler_for(hub, credentials)) as server:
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
