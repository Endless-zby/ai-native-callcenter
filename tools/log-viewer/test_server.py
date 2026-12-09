# SPDX-License-Identifier: Apache-2.0

import http.client
import base64
import hashlib
import json
from pathlib import Path
import queue
import tempfile
import threading
import unittest
from http.server import ThreadingHTTPServer
from unittest.mock import patch

from server import CLIENT_QUEUE_SIZE, HISTORY_PAGE_SIZE, HISTORY_SCAN_BYTES, HISTORY_SIZE, MAX_LINE_BYTES, MAX_READ_BYTES, LogHub, handler_for, history_page, parse_line


class LogViewerTest(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.path = self.root / "aicc-20261201-120000.log"
        self.hub = LogHub(self.root)

    def write(self, records, path=None) -> None:
        with (path or self.path).open("ab") as stream:
            for record in records:
                stream.write(json.dumps(record, ensure_ascii=False).encode() + b"\n")

    def events(self) -> list[dict]:
        return [record for _, record in self.hub.history if not record.get("event", "").startswith("VIEWER_")]

    def query(self, **params) -> dict:
        return history_page(self.root, {key: [str(value)] for key, value in params.items()})

    def test_history_finds_old_call_outside_live_cache_and_previous_process(self) -> None:
        self.write([{"event": "MODEL_BOT_TRANSCRIPT", "callId": "old-call", "content": "完整历史"}])
        self.write([{"event": "FILLER", "msg": "x" * 1000}] * 4000)
        newer = self.root / "aicc-20261202-120000.log"
        self.write([{"event": "CURRENT"}], newer)
        self.hub.poll()
        self.assertEqual([record["event"] for record in self.events()], ["CURRENT"])
        cursor = ""
        found = []
        while True:
            page = self.query(callId="OLD-CALL", group="model", cursor=cursor)
            self.assertLessEqual(page["scannedBytes"], HISTORY_SCAN_BYTES)
            found.extend(page["records"])
            cursor = page["nextCursor"]
            if not cursor:
                break
        self.assertEqual([record["content"] for record in found], ["完整历史"])
        self.assertEqual(found[0]["logFile"], self.path.name)

    def test_history_pages_every_record_once_across_files(self) -> None:
        expected = list(range(HISTORY_PAGE_SIZE * 2 + 13))
        self.write([{"index": index} for index in expected[:513]])
        self.write([{"index": index} for index in expected[513:]], self.root / "aicc-20261202-120000.log")
        cursor = ""
        found = []
        while True:
            page = self.query(cursor=cursor)
            self.assertLessEqual(len(page["records"]), HISTORY_PAGE_SIZE)
            found.extend(record["index"] for record in page["records"])
            cursor = page["nextCursor"]
            if not cursor:
                break
        self.assertEqual(found, list(reversed(expected)))

    def test_history_scan_boundary_preserves_utf8_and_full_lines(self) -> None:
        expected = list(range(80))
        self.write([{"index": index, "msg": "中文" * 15000} for index in expected])
        cursor = ""
        found = []
        while True:
            page = self.query(cursor=cursor)
            found.extend(record["index"] for record in page["records"])
            self.assertLessEqual(page["scannedBytes"], HISTORY_SCAN_BYTES)
            cursor = page["nextCursor"]
            if not cursor:
                break
        self.assertEqual(found, list(reversed(expected)))

    def test_history_small_remaining_scan_budget_keeps_last_line_of_older_file(self) -> None:
        self.write([{"event": "TARGET", "msg": "中文"}])
        newer = self.root / "aicc-20261202-120000.log"
        newer.write_bytes(b"x" * 126 + b"\n")
        with patch("server.HISTORY_SCAN_BYTES", 128):
            page = self.query(event="TARGET")
            self.assertEqual(page["records"], [])
            page = self.query(event="TARGET", cursor=page["nextCursor"])
        self.assertEqual([record["event"] for record in page["records"]], ["TARGET"])

    def test_history_filters_use_record_times_with_offsets(self) -> None:
        record = {"time": "2026-12-01T12:00:00+08:00", "event": "MODEL_BOT_TRANSCRIPT", "level": "ERROR",
                  "callId": "call-a", "requestId": "request-a", "channelId": "channel-a", "content": "中文"}
        self.write([record, {**record, "time": "2026-12-02T12:00:00+08:00"}])
        params = {"from": "2026-12-01T04:00:00Z", "to": "2026-12-01T04:00:00Z", "text": "中文",
                  "group": "model", "event": "transcript", "level": "error", "callId": "CALL-A",
                  "requestId": "request-a", "channelId": "channel-a"}
        self.assertEqual(len(self.query(**params)["records"]), 1)
        for key, wrong in [("text", "absent"), ("level", "INFO"), ("callId", "different"), ("group", "http")]:
            self.assertEqual(self.query(**{**params, key: wrong})["records"], [])
        with self.assertRaises(ValueError):
            self.query(**{"from": "2026-12-01T04:00:00"})
        with self.assertRaises(ValueError):
            self.query(**{"from": "2026-12-02T04:00:00Z", "to": "2026-12-01T04:00:00Z"})

    def test_history_selected_events_match_any_exact_event_and_preserve_other_filters(self) -> None:
        self.write([
            {"event": "MODEL_CALLER_TRANSCRIPT", "callId": "call-a", "content": "客户"},
            {"event": "MODEL_BOT_TRANSCRIPT", "callId": "call-a", "content": "回答"},
            {"event": "MODEL_BOT_TRANSCRIPT_EXTRA", "callId": "call-a"},
            {"event": "TOOL_CALL_HANDLED", "callId": "call-a"},
            {"event": "MODEL_BOT_TRANSCRIPT", "callId": "call-b"},
        ])
        params = {"events": [" model_caller_transcript ", "MODEL_BOT_TRANSCRIPT", ""], "callId": ["call-a"]}
        page = history_page(self.root, params)
        self.assertEqual([record["content"] for record in page["records"]], ["回答", "客户"])
        page = history_page(self.root, {**params, "event": ["caller"]})
        self.assertEqual([record["content"] for record in page["records"]], ["客户"])
        self.assertEqual(len(history_page(self.root, {"events": [""]})["records"]), 5)

    def test_history_filters_use_displayed_event_with_message_fallback(self) -> None:
        self.write([
            {"msg": "rtp started", "callId": "call-a"},
            {"msg": "rtp started later", "callId": "call-a"},
            {"msg": "invite accepted", "callId": "call-a"},
            {"msg": "flow entered phase", "callId": "call-a"},
            {"event": "AUDIO_SUMMARY", "msg": "rtp started", "callId": "call-a"},
            {"msg": "rtp started", "callId": "call-b"},
        ])
        page = history_page(self.root, {"events": ["rtp started", "invite accepted", "flow entered phase"],
                                        "callId": ["call-a"]})
        self.assertEqual([row["msg"] for row in page["records"]],
                         ["flow entered phase", "invite accepted", "rtp started"])
        self.assertTrue(all("event" not in row for row in page["records"]))
        self.assertEqual(len(self.query(event="started", callId="call-a")["records"]), 2)
        self.assertEqual(len(self.query(events="AUDIO_SUMMARY")["records"]), 1)

    def test_history_category_filters_include_message_only_events(self) -> None:
        records = [
            {"event": "HTTP_REQUEST_COMPLETED"}, {"event": "CALL_OPERATION_RESULT"},
            {"event": "MODEL_CALLER_TRANSCRIPT"}, {"event": "TOOL_CALL_HANDLED"},
            {"event": "SSE_OPENED"}, {"event": "VIEWER_FILE"}, {"msg": "unknown diagnostic"},
            {"msg": "rtp started"}, {"msg": "invite accepted"}, {"msg": "flow entered phase"},
        ]
        self.write(records)
        for group, indices in {"http": [0], "call": [1, 8], "model": [2], "ai": [2, 3, 7, 9],
                               "sse": [4], "viewer": [5], "other": [6]}.items():
            with self.subTest(group=group):
                result = self.query(group=group)["records"]
                self.assertEqual([{key: value for key, value in row.items() if key != "logFile"} for row in result],
                                 [records[index] for index in reversed(indices)])
        self.assertEqual(len(self.query(group="ai", events="rtp started")["records"]), 1)

    def test_history_selected_events_survive_pagination(self) -> None:
        self.write([{"event": "MODEL_CALLER_TRANSCRIPT" if index % 2 else "TOOL_CALL_HANDLED", "index": index}
                    for index in range(HISTORY_PAGE_SIZE + 3)])
        self.write([{"event": "UNSELECTED"}])
        params = {"events": ["MODEL_CALLER_TRANSCRIPT", "TOOL_CALL_HANDLED"]}
        first = history_page(self.root, params)
        second = history_page(self.root, {**params, "cursor": [first["nextCursor"]]})
        self.assertEqual([record["index"] for record in first["records"] + second["records"]],
                         list(reversed(range(HISTORY_PAGE_SIZE + 3))))
        self.assertIsNone(second["nextCursor"])

    def test_history_cursor_rejects_other_files_and_truncation(self) -> None:
        self.write([{"index": index} for index in range(3)])
        cursor = self.query(limit=1)["nextCursor"]
        for invalid in ["invalid!", base64.urlsafe_b64encode(json.dumps(["../secret", 0, [0, 0]]).encode()).decode()]:
            with self.assertRaises(ValueError):
                self.query(cursor=invalid)
        self.path.write_bytes(b"")
        with self.assertRaises(ValueError):
            self.query(cursor=cursor)

    def test_history_skips_oversized_and_partial_lines(self) -> None:
        self.path.write_bytes(b'{"event":"FIRST"}\n' + b"x" * (MAX_LINE_BYTES + 1) + b'\n{"event":"LAST"}\n{"partial":')
        page = self.query()
        self.assertEqual([record["event"] for record in page["records"]], ["LAST", "FIRST"])
        self.assertEqual(page["skippedLines"], 1)
        self.assertIsNone(page["nextCursor"])

    def test_history_does_not_follow_symlinks(self) -> None:
        self.write([{"event": "VISIBLE"}])
        link = self.root / "aicc-99999999-000000.log"
        try:
            link.symlink_to(self.path)
        except OSError:
            self.skipTest("symlink creation is unavailable")
        self.assertEqual([record["event"] for record in self.query()["records"]], ["VISIBLE"])

    def test_json_text_and_non_object_lines(self) -> None:
        self.assertEqual(parse_line(b'{"status":401}', self.path), {"status": 401})
        for line in [b"not json", b"[]", b"null", b"1"]:
            self.assertEqual(parse_line(line, self.path)["msg"], line.decode())

    def test_empty_directory_then_first_file(self) -> None:
        self.hub.poll()
        self.hub.poll()
        self.assertEqual(len(self.hub.history), 1)
        self.write([{"event": "FIRST"}])
        self.hub.poll()
        self.assertEqual(self.events(), [{"event": "FIRST"}])

    def test_append_and_partial_utf8_line_once(self) -> None:
        encoded = json.dumps({"msg": "中文"}, ensure_ascii=False).encode()
        self.path.write_bytes(encoded[:-3])
        self.hub.poll()
        self.assertEqual(self.events(), [])
        with self.path.open("ab") as stream:
            stream.write(encoded[-3:] + b"\n")
        self.hub.poll()
        self.hub.poll()
        self.assertEqual(self.events(), [{"msg": "中文"}])

    def test_new_process_file_and_old_file_final_write(self) -> None:
        self.write([{"event": "OLD"}])
        self.hub.poll()
        newer = self.root / "aicc-20261201-130000.log"
        self.write([{"event": "NEW"}], newer)
        self.hub.poll()
        self.write([{"event": "LATE_OLD"}])
        self.write([{"event": "NEW_APPEND"}], newer)
        self.hub.poll()
        self.assertEqual([item["event"] for item in self.events()], ["OLD", "NEW", "NEW_APPEND"])

    def test_truncation_discards_old_partial_line(self) -> None:
        self.path.write_bytes(b'{"event":"OLD"}\n{"long":')
        self.hub.poll()
        self.path.write_bytes(b'{"event":"X"}\n')
        self.hub.poll()
        self.assertEqual([item["event"] for item in self.events()], ["OLD", "X"])

    def test_large_initial_file_reads_recent_window(self) -> None:
        self.path.write_bytes(b"prefix\n" * (MAX_READ_BYTES // 7 + 10) + b'{"event":"RECENT"}\n')
        self.hub.poll()
        self.assertEqual(self.events()[-1], {"event": "RECENT"})
        self.assertLessEqual(len(self.hub.history), HISTORY_SIZE)

    def test_oversized_partial_line_recovers_at_next_newline(self) -> None:
        self.path.write_bytes(b"x" * (MAX_LINE_BYTES + 1))
        self.hub.poll()
        self.assertLessEqual(len(self.hub.partial), MAX_LINE_BYTES)
        with self.path.open("ab") as stream:
            stream.write(b"extra\n" + b'{"event":"RECOVERED"}\n')
        self.hub.poll()
        self.assertEqual(self.events(), [{"event": "RECOVERED"}])
        self.assertIn("VIEWER_LINE_SKIPPED", [record["event"] for _, record in self.hub.history])

    def test_snapshot_live_and_resume_do_not_duplicate(self) -> None:
        self.write([{"event": "FIRST"}, {"event": "SECOND"}])
        self.hub.poll()
        client, replay, gap = self.hub.subscribe(1)
        self.assertFalse(gap)
        self.assertEqual(replay[0][1]["event"], "SECOND")
        self.assertTrue(client.empty())
        self.write([{"event": "THIRD"}])
        self.hub.poll()
        live = client.get_nowait()
        self.assertEqual(live[1]["event"], "THIRD")
        self.hub.unsubscribe(client)
        client, replay, gap = self.hub.subscribe(300, replay[0][0])
        self.assertEqual(replay, [live])
        self.assertFalse(gap)
        self.hub.unsubscribe(client)

    def test_expired_resume_and_zero_initial_tail(self) -> None:
        for index in range(HISTORY_SIZE + 1):
            self.hub.publish({"index": index})
        client, replay, gap = self.hub.subscribe(0)
        self.assertFalse(gap)
        self.assertEqual(replay, [])
        self.hub.unsubscribe(client)
        client, replay, gap = self.hub.subscribe(2, "previous-process:1")
        self.assertTrue(gap)
        self.assertEqual([item[1]["index"] for item in replay], [HISTORY_SIZE - 1, HISTORY_SIZE])
        self.hub.unsubscribe(client)

    def test_slow_subscriber_is_bounded_and_not_silent(self) -> None:
        client, _, _ = self.hub.subscribe(0)
        for index in range(CLIENT_QUEUE_SIZE + 1):
            self.hub.publish({"index": index})
        remaining = []
        while True:
            try:
                remaining.append(client.get_nowait())
            except queue.Empty:
                break
        self.assertEqual(remaining[0][1]["event"], "VIEWER_GAP")
        self.assertEqual(remaining[-1][1]["index"], CLIENT_QUEUE_SIZE)
        self.assertLessEqual(len(remaining), CLIENT_QUEUE_SIZE)
        self.hub.unsubscribe(client)

    def test_http_page_stream_resume_and_no_file_endpoint(self) -> None:
        self.write([{"event": "FIRST"}])
        self.hub.poll()
        server = ThreadingHTTPServer(("127.0.0.1", 0), handler_for(self.hub))
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            connection = http.client.HTTPConnection(*server.server_address, timeout=3)
            connection.request("GET", "/")
            response = connection.getresponse()
            self.assertEqual(response.status, 200)
            self.assertIn(b"EventSource", response.read())
            connection.close()
            connection = http.client.HTTPConnection(*server.server_address, timeout=3)
            connection.request("GET", "/history?event=FIRST")
            response = connection.getresponse()
            self.assertEqual(response.status, 200)
            self.assertEqual(json.loads(response.read())["records"][0]["event"], "FIRST")
            connection.close()
            connection = http.client.HTTPConnection(*server.server_address, timeout=3)
            connection.request("GET", "/server.py")
            response = connection.getresponse()
            self.assertEqual(response.status, 404)
            response.read()
            connection.close()
            cursor = self.hub.history[-1][0]
            connection = http.client.HTTPConnection(*server.server_address, timeout=3)
            connection.request("GET", "/events?tail=300", headers={"Last-Event-ID": cursor})
            response = connection.getresponse()
            self.assertEqual(response.status, 200)
            self.assertEqual(response.getheader("Content-Type"), "text/event-stream; charset=utf-8")
            self.assertEqual(response.fp.readline().strip(), b"retry: 2000")
            self.assertEqual(response.fp.readline(), b"\n")
            self.assertEqual(response.fp.readline().strip(), b"event: log-source")
            metadata = json.loads(response.fp.readline().decode()[6:])
            self.assertEqual(metadata["logPath"], str(self.path.resolve()))
            self.assertEqual(response.fp.readline(), b"\n")
            self.write([{"event": "LIVE"}])
            self.hub.poll()
            self.assertTrue(response.fp.readline().startswith(b"id: "))
            self.assertEqual(json.loads(response.fp.readline().decode()[6:])["event"], "LIVE")
            connection.close()
        finally:
            self.hub.stop_event.set()
            self.hub.publish({"event": "STOP"})
            server.shutdown()
            worker.join(timeout=3)
            server.server_close()

    def test_browser_login_protects_page_and_stream(self) -> None:
        credentials = {"username": "logs", "passwordHash": hashlib.sha256(b"fixture-password").hexdigest()}
        server = ThreadingHTTPServer(("127.0.0.1", 0), handler_for(self.hub, credentials))
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            for path in ["/", "/events", "/history", "/callbacks.js", "/callback-tasks?callId=invalid",
                         "/call-trace.js", "/call-trace?callId=invalid"]:
                for authorization in ["", "Basic invalid!", "Bearer fixture-password",
                                      "Basic " + base64.b64encode(b"logs:wrong-password").decode(),
                                      "Basic " + base64.b64encode(b"someone:fixture-password").decode()]:
                    connection = http.client.HTTPConnection(*server.server_address, timeout=3)
                    connection.request("GET", path, headers={"Authorization": authorization})
                    response = connection.getresponse()
                    self.assertEqual(response.status, 401)
                    self.assertIn("Basic", response.getheader("WWW-Authenticate"))
                    response.read()
                    connection.close()
            connection = http.client.HTTPConnection(*server.server_address, timeout=3)
            token = base64.b64encode(b"logs:fixture-password").decode()
            connection.request("GET", "/", headers={"Authorization": "Basic " + token})
            response = connection.getresponse()
            self.assertEqual(response.status, 200)
            self.assertIn(b"EventSource", response.read())
            connection.close()
            for path, expected in [("/call-trace?callId=invalid", 400),
                                   ("/call-trace?callId=01a2409a-a652-7853-a61c-0129b2cb73e8", 200),
                                   ("/call-trace.js", 200)]:
                connection = http.client.HTTPConnection(*server.server_address, timeout=3)
                connection.request("GET", path, headers={"Authorization": "Basic " + token})
                response = connection.getresponse()
                self.assertEqual(response.status, expected)
                response.read()
                connection.close()
        finally:
            self.hub.stop_event.set()
            server.shutdown()
            worker.join(timeout=3)
            server.server_close()

    def test_history_sip_call_id_is_case_sensitive_and_exact(self) -> None:
        self.write([{"callId": "call-a", "sipCallId": "AbC@example"},
                    {"callId": "call-b", "sipCallId": "abc@example"},
                    {"callId": "call-c", "sipCallId": "AbC@example.extra"}])
        result = self.query(sipCallId="AbC@example")
        self.assertEqual([record["callId"] for record in result["records"]], ["call-a"])


if __name__ == "__main__":
    unittest.main()
