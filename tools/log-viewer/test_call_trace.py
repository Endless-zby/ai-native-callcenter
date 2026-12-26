# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from call_trace import call_trace


CALL_ID = "01a2409a-a652-7853-a61c-0129b2cb73e8"
OTHER_CALL = "01a24097-93cd-7319-8fdb-844204d34bb1"
CALLER_CHANNEL = "01a2409a-a641-7ab9-a22e-7a51b4ac17de"
BOT_CHANNEL = "01a2409a-a661-7056-b443-493a91124c61"
SIP_ID = "Caller-AbC@192.168.2.218"
BOT_SIP_ID = "83e2e87e-6a70-1240-c1bd-000c292a5fb3"


class CallTraceTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.app = self.root / "app"
        self.fs = self.root / "fs"
        self.sip = self.root / "sip"
        for path in (self.app, self.fs, self.sip):
            path.mkdir()
        self.rows = [
            {"time": "2026-12-04T10:30:06.691Z", "msg": "invite accepted", "callId": CALL_ID,
             "sipCallId": BOT_SIP_ID, "headers": {"X-Aicc-Ani": "6666", "X-Aicc-Did": "1001", "X-Aicc-Channel-Id": CALLER_CHANNEL}},
            {"time": "2026-12-04T10:30:07Z", "event": "PARTY_STATE_CHANGED", "msg": "party state changed", "callId": CALL_ID, "channelId": BOT_CHANNEL, "state": "TALKING"},
            {"time": "2026-12-04T10:30:15Z", "event": "TOOL_CALL_REQUESTED", "msg": "model tool requested", "tool": "hangup", "callId": CALL_ID},
            {"time": "2026-12-04T10:30:20.124Z", "msg": "sip bye sent", "to": "10.1.91.58:5080", "callId": CALL_ID, "sipCallId": BOT_SIP_ID},
        ]
        self.write_app()
        self.switch_lines = [
            f"{CALLER_CHANNEL} 2026-12-04 10:30:06.656947 99.83% [INFO] sofia.c:10478 receiving invite from 221.13.31.75:5442 call-id: {SIP_ID}",
            f"{CALLER_CHANNEL} 2026-12-04 10:30:20.136930 99.80% [DEBUG] mod_sofia.c:541 Sending BYE to sofia/external/6666@221.13.23.161:5080",
        ]
        (self.fs / "freeswitch.log").write_text("\n".join(self.switch_lines) + "\n", encoding="utf-8")

    def write_app(self, name="aicc-20261204-081510.log"):
        (self.app / name).write_text("\n".join(json.dumps(row) for row in self.rows) + "\n", encoding="utf-8")

    def packet(self, first, source, destination, cseq, agent=None, sip_id=SIP_ID, branch="branch-a", stamp="2026-12-04T18:30:20.140+08:00"):
        headers = {"call-id": [sip_id], "cseq": [cseq], "via": ["SIP/2.0/UDP test;branch=" + branch]}
        if agent:
            headers["user-agent"] = [agent]
            headers["contact"] = ["<sip:6666@222.85.230.225:5060>"]
        return {"time": stamp, "source": source, "destination": destination, "startLine": first, "headers": headers}

    def write_packets(self, packets):
        invite = self.packet("INVITE sip:1001 SIP/2.0", "221.13.31.75:5442", "10.1.91.58:5080", "1 INVITE", "NewRockTech OM20G-4S VER.2.1.5.260", stamp="2026-12-04T18:30:06+08:00")
        (self.sip / "capture.sip.json").write_text(json.dumps([invite, *packets]), encoding="utf-8")

    def trace(self, identifier=CALL_ID):
        return call_trace(self.app, identifier, self.fs, self.sip)

    def test_keeps_existing_logs_unchanged_and_distinguishes_send_from_confirmation(self):
        original = (self.app / "aicc-20261204-081510.log").read_bytes()
        result = self.trace()
        self.assertEqual(result["callerNumber"], "6666")
        self.assertEqual(result["calleeNumber"], "1001")
        self.assertTrue(result["summary"]["appByeSent"])
        self.assertTrue(result["summary"]["switchByeRequested"])
        self.assertFalse(result["summary"]["callerByeConfirmed"])
        self.assertEqual(result["device"]["userAgent"], "")
        self.assertEqual(result["device"]["sourceAddress"], "221.13.31.75:5442")
        self.assertEqual((self.app / "aicc-20261204-081510.log").read_bytes(), original)
        self.assertTrue(any(event["line"] == 2 and event["source"] == "FreeSWITCH" for event in result["events"]))

    def test_same_caller_other_call_and_device_are_not_merged(self):
        self.rows.append({"time": "2026-12-04T10:31:00Z", "msg": "sip bye sent", "callId": OTHER_CALL, "sipCallId": "other-call"})
        self.write_app()
        self.write_packets([self.packet("INVITE sip:1001 SIP/2.0", "221.13.31.75:5442", "10.1.91.58:5080", "1 INVITE", "DifferentPhone", sip_id="other-call")])
        result = self.trace()
        self.assertIn("NewRockTech OM20G-4S", result["device"]["userAgent"])
        self.assertNotIn("DifferentPhone", json.dumps(result))
        self.assertNotIn(OTHER_CALL, json.dumps(result))

    def test_freeswitch_user_agent_is_not_used_as_caller_device(self):
        packet = self.packet("INVITE sip:6666 SIP/2.0", "10.1.91.58:5080", "221.13.31.75:5442", "2 INVITE", "FreeSWITCH")
        (self.sip / "capture.sip.json").write_text(json.dumps([packet]), encoding="utf-8")
        self.assertEqual(self.trace()["device"]["userAgent"], "")

    def test_sip_call_id_resolves_exactly_for_both_legs(self):
        self.assertEqual(self.trace(SIP_ID)["callId"], CALL_ID)
        self.assertEqual(self.trace(BOT_SIP_ID)["callId"], CALL_ID)
        with self.assertRaises(ValueError):
            self.trace(SIP_ID.lower())

    def test_reused_sip_call_id_is_rejected_instead_of_merging_calls(self):
        self.rows.append({"time": "2026-12-04T10:31:00Z", "callId": OTHER_CALL, "sipCallId": BOT_SIP_ID})
        self.write_app()
        with self.assertRaises(ValueError):
            self.trace(BOT_SIP_ID)

    def test_invite_success_and_ai_bye_success_do_not_confirm_caller_bye(self):
        self.write_packets([
            self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE"),
            self.packet("SIP/2.0 200 OK", "222.85.230.225:5060", "10.1.91.58:5080", "1 INVITE"),
            self.packet("SIP/2.0 200 OK", "10.1.91.58:5080", "10.1.91.58:6060", "3 BYE", sip_id=BOT_SIP_ID),
        ])
        self.assertFalse(self.trace()["summary"]["callerByeConfirmed"])

    def test_retransmission_and_matching_response(self):
        request = self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE")
        retry = {**request, "time": "2026-12-04T18:30:21+08:00"}
        reply = self.packet("SIP/2.0 200 OK", "222.85.230.225:5060", "10.1.91.58:5080", "3 BYE", stamp="2026-12-04T18:30:22+08:00")
        self.write_packets([reply, retry, request])
        result = self.trace()
        self.assertTrue(result["summary"]["callerByeConfirmed"])
        self.assertEqual(result["summary"]["callerByeAttempts"], 2)
        self.assertTrue(any("重传" in event["description"] for event in result["events"]))

    def test_overlapping_capture_files_do_not_double_count_attempts(self):
        request = self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE")
        self.write_packets([request])
        (self.sip / "duplicate.sip.json").write_bytes((self.sip / "capture.sip.json").read_bytes())
        self.assertEqual(self.trace()["summary"]["callerByeAttempts"], 1)

    def test_timeline_size_limit_is_visible(self):
        with patch("call_trace.MAX_TRACE_BYTES", 100):
            result = self.trace()
        self.assertTrue(result["isTruncated"])
        self.assertTrue(any("8 MiB" in warning for warning in result["warnings"]))

    def test_contact_remains_visible_when_user_agent_is_absent(self):
        packet = self.packet("INVITE sip:1001 SIP/2.0", "221.13.31.75:5442", "10.1.91.58:5080", "1 INVITE")
        packet["headers"]["contact"] = ["<sip:6666@222.85.230.225:5060>"]
        (self.sip / "capture.sip.json").write_text(json.dumps([packet]), encoding="utf-8")
        result = self.trace()
        self.assertEqual(result["device"]["userAgent"], "")
        self.assertEqual(result["device"]["contact"], "<sip:6666@222.85.230.225:5060>")

    def test_wrong_peer_or_branch_is_not_confirmation(self):
        self.write_packets([
            self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE"),
            self.packet("SIP/2.0 200 OK", "wrong-peer:5060", "10.1.91.58:5080", "3 BYE"),
            self.packet("SIP/2.0 200 OK", "222.85.230.225:5060", "10.1.91.58:5080", "3 BYE", branch="different"),
        ])
        self.assertFalse(self.trace()["summary"]["callerByeConfirmed"])

    def test_missing_via_branch_is_not_confirmation(self):
        request = self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE")
        reply = self.packet("SIP/2.0 200 OK", "222.85.230.225:5060", "10.1.91.58:5080", "3 BYE", stamp="2026-12-04T18:30:21+08:00")
        del request["headers"]["via"]
        del reply["headers"]["via"]
        self.write_packets([request, reply])
        self.assertFalse(self.trace()["summary"]["callerByeConfirmed"])

    def test_error_response_is_explicit_not_success(self):
        self.write_packets([
            self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE"),
            self.packet("SIP/2.0 481 Call Does Not Exist", "222.85.230.225:5060", "10.1.91.58:5080", "3 BYE", stamp="2026-12-04T18:30:21+08:00"),
        ])
        self.assertFalse(self.trace()["summary"]["callerByeConfirmed"])
        self.assertIn("481", self.trace()["summary"]["confirmation"])

    def test_chronology_uses_timezone_and_nanos(self):
        self.write_packets([self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE")])
        events = self.trace()["events"]
        self.assertEqual(events[0]["source"], "SIP 报文")
        self.assertEqual(events[-1]["source"], "SIP 报文")

    def test_limits_and_partial_lines_are_reported(self):
        with patch("call_trace.MAX_SCAN_BYTES", 50):
            result = self.trace()
        self.assertTrue(result["isTruncated"])
        self.assertTrue(result["warnings"])
        with (self.app / "aicc-20261204-081510.log").open("ab") as stream:
            stream.write(b'{"callId":')
        self.assertTrue(any("末行" in warning for warning in self.trace()["warnings"]))

    def test_retained_history_larger_than_scan_budget_is_searchable(self):
        padding = b'{"msg":"' + b'x' * 2000 + b'"}\n'
        app_path = self.app / "aicc-20261204-081510.log"
        app_rows = app_path.read_bytes()
        fs_path = self.fs / "freeswitch.log"
        fs_rows = fs_path.read_bytes()
        self.write_packets([])
        packets = json.loads((self.sip / "capture.sip.json").read_text())
        (self.sip / "capture.sip.json").unlink()
        for position in ("oldest", "middle", "newest"):
            with self.subTest(position=position):
                prefix = padding * 1200 if position != "oldest" else b""
                suffix = padding * 1200 if position != "newest" else b""
                app_path.write_bytes(prefix + app_rows + suffix)
                fs_path.write_bytes(prefix + fs_rows + suffix)
                (self.sip / "capture.jsonl").write_bytes(
                    prefix + json.dumps(packets[0]).encode() + b"\n" + suffix)
                with patch("call_trace.MAX_SCAN_BYTES", 1024 * 1024):
                    result = self.trace(SIP_ID)
                self.assertEqual(result["device"]["sipCallId"], SIP_ID)
                self.assertIn("NewRockTech", result["device"]["userAgent"])
                self.assertTrue(result["summary"]["appByeSent"])
                self.assertFalse(result["isTruncated"])
                self.assertEqual(result["warnings"], [])
                invite = next(event for event in result["events"]
                              if event["source"] == "FreeSWITCH" and "INVITE" in event["description"])
                self.assertEqual(invite["line"], (1201 if prefix else 1))

    def test_index_sees_appends_partial_completion_and_rotation(self):
        self.trace()
        path = self.app / "aicc-20261204-081510.log"
        row = json.dumps({"callId": CALL_ID, "msg": "tool ran", "tool": "new_tool"}).encode()
        with path.open("ab") as stream:
            stream.write(row[:-3])
        self.assertTrue(any("末行" in warning for warning in self.trace()["warnings"]))
        with path.open("ab") as stream:
            stream.write(row[-3:] + b"\n")
        result = self.trace()
        self.assertTrue(any(event["record"].get("tool") == "new_tool" for event in result["events"]))
        self.assertFalse(any("末行" in warning for warning in result["warnings"]))
        path.rename(self.app / "aicc-20261203-000000.log")
        path.write_text('{"msg":"new process"}\n')
        self.assertTrue(self.trace(SIP_ID)["summary"]["appByeSent"])
        (self.app / "aicc-20261203-000000.log").unlink()
        self.assertFalse(self.trace()["summary"]["appByeSent"])

    def test_index_rebuilds_after_truncation_and_preserves_other_call_isolation(self):
        self.trace()
        path = self.app / "aicc-20261204-081510.log"
        path.write_text(json.dumps({"callId": OTHER_CALL, "msg": "sip bye sent"}) + "\n")
        result = self.trace()
        self.assertFalse(result["summary"]["appByeSent"])
        self.assertNotIn(OTHER_CALL, json.dumps(result))

    def test_old_process_logs_are_searched_and_unknowns_remain_unknown(self):
        self.write_app("aicc-20261201-000000.log")
        (self.app / "aicc-20261204-081510.log").write_text('{"msg":"unrelated"}\n')
        result = call_trace(self.app, CALL_ID)
        self.assertTrue(result["summary"]["appByeSent"])
        self.assertFalse(result["summary"]["switchByeRequested"])
        self.assertEqual(result["device"]["userAgent"], "")

    def test_call_statistics_include_anomalies_duration_and_explicit_hangup(self):
        self.rows.extend([
            {"time": "2026-12-04T10:30:15Z", "callId": CALL_ID, "level": "WARN", "msg": "model timeout"},
            {"time": "2026-12-04T10:30:20Z", "callId": CALL_ID, "msg": "hanging up after the farewell", "reason": "CALLER_ASKED_TO_END"},
            {"time": "2026-12-04T10:30:21Z", "callId": CALL_ID, "event": "PARTY_STATE_CHANGED", "state": "RELEASED", "channelId": CALLER_CHANNEL},
        ])
        self.write_app()
        summary = self.trace()["summary"]
        self.assertAlmostEqual(summary["durationSec"], 14.343053, places=5)
        self.assertEqual(summary["terminationParty"], "机器人")
        self.assertEqual(summary["anomalyCount"], 1)
        self.assertEqual(summary["anomalies"][0]["message"], "model timeout")

    def test_live_call_does_not_claim_finished_duration_or_hangup_party(self):
        summary = self.trace()["summary"]
        self.assertIsNone(summary["durationSec"])
        self.assertEqual(summary["terminationParty"], "未确认")

    def test_capture_credentials_and_bodies_are_not_exposed(self):
        packet = self.packet("BYE sip:6666 SIP/2.0", "10.1.91.58:5080", "222.85.230.225:5060", "3 BYE")
        packet["headers"]["authorization"] = ["DO_NOT_EXPOSE"]
        packet["body"] = "DO_NOT_EXPOSE"
        self.write_packets([packet])
        self.assertNotIn("DO_NOT_EXPOSE", json.dumps(self.trace()))

    def test_fs_logs_include_media_and_sdp_lines_for_call_channels_only(self):
        other_channel = "01a2409a-a641-7ab9-a22e-7a51b4ac17df"
        self.switch_lines.extend([
            f"{CALLER_CHANNEL} 2026-12-04 10:30:06.700000 99.00% [DEBUG] switch_core_media.c:8682 "
            "AUDIO RTP [sofia/external/6666@221.13.23.161:5080] 10.1.91.58 port 20044 -> 221.13.21.114 port 10128 codec: 0 ms: 20",
            f"{CALLER_CHANNEL} c=IN IP4 221.13.21.114",
            f"{other_channel} 2026-12-04 10:30:06.700000 99.00% [DEBUG] switch_core_media.c:8682 "
            "AUDIO RTP [sofia/external/9999] 10.1.91.58 port 20000 -> 10.1.91.58 port 10000",
            f"{CALLER_CHANNEL} 2026-12-04 10:30:06.800000 99.00% [INFO] switch_rtp.c:8214 "
            "Auto Changing audio port from 192.168.2.219:10024 to 222.85.230.212:2111",
            f"{CALLER_CHANNEL} 2026-12-04 10:30:06.900000 99.00% [DEBUG] switch_rtp.c:8258 "
            "Correct audio ip/port confirmed.",
        ])
        (self.fs / "freeswitch.log").write_text("\n".join(self.switch_lines) + "\n", encoding="utf-8")
        result = self.trace()
        fs_logs = result["fsLogs"]
        messages = [entry["message"] for entry in fs_logs]
        self.assertTrue(any(
            message.endswith(
                "AUDIO RTP [sofia/external/6666@221.13.23.161:5080] 10.1.91.58 port 20044 -> 221.13.21.114 port 10128 codec: 0 ms: 20"
            )
            for message in messages
        ))
        self.assertIn("c=IN IP4 221.13.21.114", messages)
        self.assertNotIn(other_channel, json.dumps(fs_logs))
        self.assertTrue(all(entry["channelId"] in {CALLER_CHANNEL, BOT_CHANNEL} for entry in fs_logs))
        audio = next(entry for entry in fs_logs if "AUDIO RTP" in entry["message"] and "20044" in entry["message"])
        self.assertIn("本端 10.1.91.58:20044", audio["description"])
        self.assertIn("对端 221.13.21.114:10128", audio["description"])
        self.assertIn("媒体地址", next(entry for entry in fs_logs if entry["message"] == "c=IN IP4 221.13.21.114")["description"])
        self.assertIn("自动将媒体目标", next(
            entry for entry in fs_logs if "Auto Changing audio port from" in entry["message"])["description"])

    def test_fs_log_limit_is_reported(self):
        with patch("call_trace.MAX_FS_LOG_LINES", 1):
            result = self.trace()
        self.assertTrue(result["isTruncated"])
        self.assertTrue(any("FreeSWITCH 原始日志" in warning for warning in result["warnings"]))

    def test_input_cannot_select_paths(self):
        for identifier in ["", "../password", "bad\nidentifier", "x" * 257, "00000000-0000-0000-0000-000000000000"]:
            with self.subTest(identifier=identifier), self.assertRaises(ValueError):
                self.trace(identifier)

    def test_other_legs_are_discovered_and_tagged_with_leg_and_direction(self):
        agent_channel = "01a2409a-a641-7ab9-a22e-7a51b4ac17df"
        agent_sip_id = "agent-leg@10.1.91.58"
        self.rows.extend([
            {"time": "2026-12-04T10:30:06.700Z", "msg": "rtp started", "callId": CALL_ID,
             "port": 26434, "remote": "10.1.91.58:20012", "sipCallId": BOT_SIP_ID},
            {"time": "2026-12-04T10:30:07Z", "event": "PARTY_STATE_CHANGED", "callId": CALL_ID,
             "channelId": agent_channel, "state": "RINGING"},
        ])
        self.write_app()
        self.switch_lines.extend([
            f"{BOT_CHANNEL} 2026-12-04 10:30:06.700000 99.00% [DEBUG] switch_core_media.c:8682 "
            "AUDIO RTP [sofia/external/1001] 10.1.91.58 port 20012 -> 10.1.91.58 port 26434 codec: 0 ms: 20",
            f"{agent_channel} 2026-12-04 10:30:07.100000 99.00% [INFO] switch_channel.c:1143 "
            f"New Channel sofia/internal/1087@221.13.23.161:5060 [{agent_channel}]",
            f"{agent_channel} 2026-12-04 10:30:07.100000 99.00% [INFO] sofia_glue.c:1656 "
            "sofia/internal/1087@221.13.23.161:5060 sending invite call-id: (null)",
            f"{agent_channel} 2026-12-04 10:30:07.100000 99.00% [DEBUG] switch_core_media.c:8682 "
            "AUDIO RTP [sofia/internal/1087@221.13.23.161:5060] 10.1.91.58 port 20996 -> 221.13.23.161 port 10200 codec: 0 ms: 20",
        ])
        (self.fs / "freeswitch.log").write_text("\n".join(self.switch_lines) + "\n", encoding="utf-8")

        def agent_packet(first, source, destination, cseq, sip_id=agent_sip_id, frm="6666", to="1087",
                         stamp="2026-12-04T18:30:07.120+08:00"):
            headers = {"call-id": [sip_id], "cseq": [cseq], "via": ["SIP/2.0/UDP test;branch=branch-b"],
                       "from": [f'"{frm}" <sip:{frm}@221.13.23.161>;tag=a'],
                       "to": [f"<sip:{to}@221.13.23.161:5060>"]}
            return {"time": stamp, "source": source, "destination": destination, "startLine": first, "headers": headers}

        invite = agent_packet("INVITE sip:1087@221.13.23.161:5060 SIP/2.0", "10.1.91.58:5072",
                              "221.13.23.161:5060", "1 INVITE")
        trying = agent_packet("SIP/2.0 100 Trying", "221.13.23.161:5060", "10.1.91.58:5072", "1 INVITE",
                              stamp="2026-12-04T18:30:07.130+08:00")
        foreign = agent_packet("INVITE sip:1087@221.13.23.161:5060 SIP/2.0", "10.1.91.58:5072",
                               "221.13.23.161:5060", "1 INVITE", sip_id="foreign-call", frm="7777",
                               stamp="2026-12-04T18:30:07.125+08:00")
        self.write_packets([invite, trying, foreign])
        result = self.trace()
        self.assertIn(agent_sip_id, result["sipCallIds"])
        self.assertNotIn("foreign-call", result["sipCallIds"])
        self.assertEqual(result["channelLegs"][agent_channel], "OTHER")
        self.assertEqual(result["channelLegs"][BOT_CHANNEL], "AI")
        self.assertEqual(result["channelLegs"][CALLER_CHANNEL], "CALLER")
        agent_events = [event for event in result["events"]
                        if event.get("event") == "SIP_MESSAGE" and event.get("leg") == "OTHER"]
        self.assertTrue(agent_events)
        self.assertTrue(all(event["record"]["headers"]["call-id"][0] == agent_sip_id for event in agent_events))
        invite_event = next(event for event in agent_events if event["record"]["startLine"].startswith("INVITE "))
        self.assertEqual(invite_event["direction"], "OUT")
        trying_event = next(event for event in agent_events if event["record"]["startLine"].startswith("SIP/2.0 100"))
        self.assertEqual(trying_event["direction"], "IN")
        caller_invite = next(event for event in result["events"]
                             if event.get("event") == "SIP_MESSAGE" and event.get("leg") == "CALLER"
                             and event["record"]["startLine"].startswith("INVITE "))
        self.assertEqual(caller_invite["direction"], "IN")

    def test_post_call_logs_do_not_pull_in_a_later_call(self):
        self.switch_lines.append(
            f"{CALLER_CHANNEL} 2026-12-04 10:30:06.657000 99.83% [DEBUG] switch_core_media.c:8682 "
            "AUDIO RTP [sofia/external/6666@221.13.23.161:5080] 10.1.91.58 port 20076 -> 221.13.31.75 port 10074 codec: 0 ms: 20")
        (self.fs / "freeswitch.log").write_text("\n".join(self.switch_lines) + "\n", encoding="utf-8")
        self.rows.extend([
            {"time": "2026-12-04T10:30:20.300Z", "event": "PARTY_STATE_CHANGED", "msg": "party state changed",
             "callId": CALL_ID, "channelId": CALLER_CHANNEL, "state": "RELEASED"},
            {"time": "2026-12-04T10:31:00Z", "level": "WARN", "msg": "callback reconciliation failed",
             "callId": CALL_ID},
        ])
        self.write_app()

        def later(first, source, destination, cseq, sip_id, stamp):
            return {
                "time": stamp, "source": source, "destination": destination, "startLine": first,
                "headers": {
                    "call-id": [sip_id], "cseq": [cseq], "via": ["SIP/2.0/UDP test;branch=b-" + sip_id],
                    "from": ['"6666" <sip:6666@221.13.23.161>;tag=x'],
                    "to": ["<sip:1001@221.13.23.161:5060>"],
                    "user-agent": ["DifferentPhone"],
                },
            }

        near_invite = later("INVITE sip:1001@221.13.23.161:5060 SIP/2.0", "221.13.31.75:5442",
                            "10.1.91.58:5080", "1 INVITE", "near-call", "2026-12-04T10:30:22Z")
        far_invite = later("INVITE sip:1001@221.13.23.161:5060 SIP/2.0", "221.13.31.75:5442",
                           "10.1.91.58:5080", "1 INVITE", "far-call", "2026-12-04T10:30:40Z")
        far_bye = later("BYE sip:6666@221.13.31.75:5442 SIP/2.0", "10.1.91.58:5080",
                        "221.13.31.75:5442", "2 BYE", "far-call", "2026-12-04T10:30:41Z")
        (self.sip / "capture.jsonl").write_text(
            "\n".join(json.dumps(packet) for packet in (near_invite, far_invite, far_bye)) + "\n",
            encoding="utf-8")
        result = self.trace()
        self.assertNotIn("near-call", result["sipCallIds"])
        self.assertNotIn("far-call", result["sipCallIds"])
        self.assertNotIn("near-call", json.dumps(result))
        self.assertNotIn("far-call", json.dumps(result))

    def test_background_heartbeat_and_notify_are_marked_and_scoped(self):
        self.switch_lines.append(
            f"{CALLER_CHANNEL} 2026-12-04 10:30:06.657000 99.83% [DEBUG] switch_core_media.c:8682 "
            "AUDIO RTP [sofia/external/6666@221.13.23.161:5080] 10.1.91.58 port 20076 -> 221.13.31.75 port 10074 codec: 0 ms: 20")
        (self.fs / "freeswitch.log").write_text("\n".join(self.switch_lines) + "\n", encoding="utf-8")
        self.rows.extend([
            {"time": "2026-12-04T10:30:06.700Z", "msg": "rtp started", "callId": CALL_ID,
             "port": 26434, "remote": "10.1.91.58:20012", "sipCallId": BOT_SIP_ID},
            {"time": "2026-12-04T10:30:20.300Z", "event": "PARTY_STATE_CHANGED", "msg": "party state changed",
             "callId": CALL_ID, "channelId": CALLER_CHANNEL, "state": "RELEASED"},
        ])
        self.write_app()

        def sip(first, source, destination, cseq, sip_id, stamp, frm, to):
            return {
                "time": stamp, "source": source, "destination": destination, "startLine": first,
                "headers": {
                    "call-id": [sip_id], "cseq": [cseq], "via": ["SIP/2.0/UDP test;branch=b-" + sip_id],
                    "from": [frm], "to": [to],
                },
            }

        packets = [
            sip("INVITE sip:1001@10.1.91.58:6060 SIP/2.0", "10.1.91.58:5080", "10.1.91.58:6060",
                "1 INVITE", BOT_SIP_ID, "2026-12-04T10:30:06.700Z",
                "<sip:6666@221.13.23.161>", "<sip:1001@10.1.91.58:6060>"),
            sip("OPTIONS sip:10.1.91.58:6060;transport=udp SIP/2.0", "10.1.91.58:5080", "10.1.91.58:6060",
                "100 OPTIONS", "hb-1", "2026-12-04T10:30:10Z",
                "<sip:10.1.91.58:6060>", "<sip:10.1.91.58:6060>"),
            sip("SIP/2.0 200 OK", "10.1.91.58:6060", "10.1.91.58:5080",
                "100 OPTIONS", "hb-1", "2026-12-04T10:30:10.001Z",
                "<sip:10.1.91.58:6060>", "<sip:10.1.91.58:6060>"),
            sip("NOTIFY sip:1087@221.13.31.75:5442 SIP/2.0", "10.1.91.58:5072", "221.13.31.75:5442",
                "5 NOTIFY", "mwi-1", "2026-12-04T10:30:11Z",
                "<sip:1087@221.13.23.161>", "<sip:1087@221.13.23.161>"),
            sip("SIP/2.0 200 OK", "221.13.31.75:5442", "10.1.91.58:5072",
                "5 NOTIFY", "mwi-1", "2026-12-04T10:30:11.001Z",
                "<sip:1087@221.13.23.161>", "<sip:1087@221.13.23.161>"),
            sip("NOTIFY sip:1090@198.51.100.9:5060 SIP/2.0", "10.1.91.58:5072", "198.51.100.9:5060",
                "6 NOTIFY", "mwi-other", "2026-12-04T10:30:12Z",
                "<sip:1090@221.13.23.161>", "<sip:1090@221.13.23.161>"),
            sip("OPTIONS sip:10.1.91.58:6060;transport=udp SIP/2.0", "10.1.91.58:5080", "10.1.91.58:6060",
                "101 OPTIONS", "hb-after", "2026-12-04T10:30:25Z",
                "<sip:10.1.91.58:6060>", "<sip:10.1.91.58:6060>"),
        ]
        (self.sip / "capture.jsonl").write_text(
            "\n".join(json.dumps(packet) for packet in packets) + "\n", encoding="utf-8")
        result = self.trace()
        background = [event for event in result["events"] if event.get("background")]
        self.assertEqual(len(background), 4)
        self.assertTrue(all(event["leg"] == "OTHER" for event in background))
        self.assertTrue(any("全局心跳" in event["backgroundNote"] for event in background))
        self.assertTrue(any("全局通知" in event["backgroundNote"] for event in background))
        self.assertNotIn("mwi-other", json.dumps(result))
        self.assertNotIn("hb-after", json.dumps(result))


if __name__ == "__main__":
    unittest.main()
