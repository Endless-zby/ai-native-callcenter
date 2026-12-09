# SPDX-License-Identifier: Apache-2.0

import io
import ipaddress
import json
from pathlib import Path
import struct
import tempfile
import unittest
from unittest.mock import patch

from sip_observer import EvidenceWriter, decode_packet, observations, sip_headers


def message(method="BYE", headers="", body=""):
    return (f"{method} sip:6666@example SIP/2.0\r\nCall-ID: actual-call@example\r\n"
            f"CSeq: 2 {method}\r\nVia: SIP/2.0/UDP example;branch=branch-a\r\n"
            f"{headers}\r\n{body}").encode()


def packet(payload, linktype=276, ipv6=False):
    transport = struct.pack("!HHHH", 5080, 5060, len(payload) + 8, 0) + payload
    if ipv6:
        header = struct.pack("!IHBB", 6 << 28, len(transport), 17, 64)
        header += ipaddress.ip_address("2001:db8::1").packed + ipaddress.ip_address("2001:db8::2").packed
    else:
        header = struct.pack("!BBHHHBBH4s4s", 0x45, 0, len(transport) + 20, 0, 0, 64, 17, 0,
                             ipaddress.ip_address("10.1.91.58").packed, ipaddress.ip_address("222.85.230.225").packed)
    return bytes({1: 14, 113: 16, 276: 20, 101: 0}[linktype]) + header + transport


def capture(packets, endian="<", nanos=False, linktype=276):
    magic = 0xA1B23C4D if nanos else 0xA1B2C3D4
    header = struct.pack(endian + "IHHIIII", magic, 2, 4, 0, 0, 262144, linktype)
    return header + b"".join(struct.pack(endian + "IIII", 1796381524, 123456, len(payload), len(payload)) + payload for payload in packets)


class SIPObserverTest(unittest.TestCase):
    def test_actual_network_endpoints_and_sip_headers(self):
        rows = list(observations(io.BytesIO(capture([packet(message(headers="User-Agent: NewRockTech OM20G-4S\r\n"))]))))
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0]["source"], "10.1.91.58:5080")
        self.assertEqual(rows[0]["destination"], "222.85.230.225:5060")
        self.assertEqual(rows[0]["headers"]["user-agent"], ["NewRockTech OM20G-4S"])
        self.assertEqual(rows[0]["transport"], "UDP")

    def test_authentication_audio_and_sdp_are_not_retained(self):
        payload = message(headers="Authorization: SECRET\r\nProxy-Authorization: SECRET\r\nContent-Length: 12\r\n", body="SDP_AUDIO_SECRET")
        rows = list(observations(io.BytesIO(capture([packet(payload)]))))
        self.assertEqual(len(rows), 1)
        self.assertNotIn("SECRET", json.dumps(rows))
        self.assertNotIn("content-length", rows[0]["headers"])

    def test_compact_headers_and_folding(self):
        payload = ("INVITE sip:1001@example SIP/2.0\r\ni: actual-call@example\r\nCSeq: 1 INVITE\r\n"
                   "v: SIP/2.0/UDP example;branch=branch-a\r\nm: <sip:6666@example>\r\nUser-Agent: NewRockTech\r\n OM20G-4S\r\n\r\n").encode()
        first, headers = sip_headers(payload)
        self.assertTrue(first.startswith("INVITE "))
        self.assertEqual(headers["call-id"], ["actual-call@example"])
        self.assertEqual(headers["user-agent"], ["NewRockTech OM20G-4S"])
        self.assertEqual(headers["contact"], ["<sip:6666@example>"])

    def test_register_credentials_and_non_sip_are_ignored(self):
        self.assertIsNone(sip_headers(message("REGISTER", "Authorization: SECRET\r\n")))
        self.assertIsNone(sip_headers(b"not sip\r\n\r\n"))
        self.assertIsNone(sip_headers(b"BYE sip:a SIP/2.0\r\n\r\n"))

    def test_response_is_retained_with_matching_cseq(self):
        response = message().replace(b"BYE sip:6666@example SIP/2.0", b"SIP/2.0 200 OK")
        first, headers = sip_headers(response)
        self.assertEqual(first, "SIP/2.0 200 OK")
        self.assertEqual(headers["cseq"], ["2 BYE"])

    def test_retains_retransmissions_as_distinct_observations(self):
        payload = packet(message())
        rows = list(observations(io.BytesIO(capture([payload, payload]))))
        self.assertEqual(len(rows), 2)

    def test_capture_endianness_precision_and_link_types(self):
        for endian in ("<", ">"):
            for nanos in (True, False):
                for linktype in (1, 101, 113, 276):
                    with self.subTest(endian=endian, nanos=nanos, linktype=linktype):
                        rows = list(observations(io.BytesIO(capture([packet(message(), linktype)], endian, nanos, linktype))))
                        self.assertEqual(len(rows), 1)

    def test_ipv6_udp_endpoints(self):
        row = list(observations(io.BytesIO(capture([packet(message(), ipv6=True)]))))[0]
        self.assertEqual(row["source"], "[2001:db8::1]:5080")
        self.assertEqual(row["destination"], "[2001:db8::2]:5060")

    def test_truncated_or_oversized_capture_fails_explicitly(self):
        for content in [b"", b"x" * 24, capture([packet(message())])[:-2],
                        capture([]) + struct.pack("<IIII", 1, 0, 999999999, 999999999)]:
            with self.subTest(length=len(content)), self.assertRaises(ValueError):
                list(observations(io.BytesIO(content)))

    def test_fragments_and_non_udp_are_not_misparsed(self):
        fragmented = bytearray(packet(message()))
        fragmented[26:28] = b"\x20\x00"
        self.assertIsNone(decode_packet(fragmented, 276))
        tcp = bytearray(packet(message()))
        tcp[29] = 6
        self.assertIsNone(decode_packet(tcp, 276))

    def test_retention_is_bounded_and_existing_unrelated_files_survive(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            unrelated = root / "other-evidence.jsonl"
            unrelated.write_text("preserve")
            writer = EvidenceWriter(root)
            with patch("sip_observer.FILE_BYTES", 60), patch("sip_observer.FILE_COUNT", 3):
                for index in range(10):
                    writer.write({"startLine": "BYE sip:6666 SIP/2.0", "sequence": index})
            writer.close()
            paths = list(root.glob("sip-observed-*.jsonl"))
            self.assertEqual(len(paths), 3)
            self.assertEqual(unrelated.read_text(), "preserve")
            values = sorted(json.loads(path.read_text())["sequence"] for path in paths)
            self.assertEqual(values, [7, 8, 9])

    def test_rotation_survives_repeated_clock_timestamps(self):
        with tempfile.TemporaryDirectory() as directory:
            writer = EvidenceWriter(directory)
            with patch("sip_observer.FILE_BYTES", 1), patch("sip_observer.time.time_ns", return_value=1234):
                for index in range(3):
                    writer.write({"sequence": index})
            writer.close()
            self.assertEqual(len(list(Path(directory).glob('sip-observed-*.jsonl'))), 3)


if __name__ == "__main__":
    unittest.main()
