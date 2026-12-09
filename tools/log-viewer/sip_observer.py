# SPDX-License-Identifier: Apache-2.0

import argparse
from datetime import datetime, timezone
import ipaddress
import json
import os
from pathlib import Path
import re
import signal
import struct
import subprocess
import time


HEADERS = {"call-id", "cseq", "user-agent", "server", "contact", "via", "route",
           "record-route", "from", "to", "reason"}
ALIASES = {"i": "call-id", "v": "via", "f": "from", "t": "to", "m": "contact"}
MAX_PACKET = 262144
MAX_HEADER = 32768
FILE_BYTES = 4 * 1024 * 1024
FILE_COUNT = 12


def decode_packet(packet, linktype):
    offsets = {1: 14, 113: 16, 276: 20, 101: 0}
    offset = offsets.get(linktype)
    if offset is None or len(packet) <= offset:
        return None
    if linktype == 1:
        protocol = struct.unpack_from("!H", packet, 12)[0]
        while protocol in (0x8100, 0x88A8):
            if len(packet) < offset + 4:
                return None
            protocol = struct.unpack_from("!H", packet, offset + 2)[0]
            offset += 4
    packet = packet[offset:]
    version = packet[0] >> 4
    if version == 4:
        if len(packet) < 20:
            return None
        header = (packet[0] & 15) * 4
        length = struct.unpack_from("!H", packet, 2)[0]
        fragment = struct.unpack_from("!H", packet, 6)[0]
        if header < 20 or length < header + 8 or len(packet) < length or fragment & 0x3FFF or packet[9] != 17:
            return None
        source = str(ipaddress.ip_address(packet[12:16]))
        destination = str(ipaddress.ip_address(packet[16:20]))
        transport = packet[header:length]
    elif version == 6:
        if len(packet) < 48 or packet[6] != 17:
            return None
        length = struct.unpack_from("!H", packet, 4)[0]
        if length < 8 or len(packet) < 40 + length:
            return None
        source = "[" + str(ipaddress.ip_address(packet[8:24])) + "]"
        destination = "[" + str(ipaddress.ip_address(packet[24:40])) + "]"
        transport = packet[40:40 + length]
    else:
        return None
    if len(transport) < 8:
        return None
    source_port, destination_port, length = struct.unpack_from("!HHH", transport)
    if length < 8 or length > len(transport):
        return None
    return f"{source}:{source_port}", f"{destination}:{destination_port}", transport[8:length]


def sip_headers(payload):
    boundary = payload.find(b"\r\n\r\n", 0, MAX_HEADER + 4)
    if boundary < 0:
        return None
    lines = payload[:boundary].decode("utf-8", errors="replace").split("\r\n")
    first = lines[0]
    if not re.fullmatch(r"(?:[A-Z]+ [^\s]+ SIP/2\.0|SIP/2\.0 [1-6]\d\d(?: .*)?)", first):
        return None
    headers = {}
    previous = None
    for line in lines[1:]:
        if line.startswith((" ", "\t")):
            if previous:
                headers[previous][-1] += " " + line.strip()
            continue
        name, separator, value = line.partition(":")
        name = ALIASES.get(name.lower(), name.lower())
        previous = name if separator and name in HEADERS else None
        if previous:
            headers.setdefault(name, []).append(value.strip())
    call_id = headers.get("call-id", [""])[0]
    cseq = headers.get("cseq", [""])[0]
    if not call_id or len(call_id) > 256 or not re.fullmatch(r"\d+ (?:INVITE|ACK|BYE|CANCEL|OPTIONS|INFO|UPDATE|REFER|NOTIFY|PRACK)", cseq):
        return None
    return first, headers


def _read(stream, length):
    content = bytearray()
    while len(content) < length:
        part = stream.read(length - len(content))
        if not part:
            if not content:
                return None
            raise ValueError("truncated pcap stream")
        content.extend(part)
    return bytes(content)


def observations(stream):
    header = _read(stream, 24)
    if header is None:
        raise ValueError("missing pcap header")
    formats = {b"\xd4\xc3\xb2\xa1": ("<", 1000000), b"\xa1\xb2\xc3\xd4": (">", 1000000),
               b"\x4d\x3c\xb2\xa1": ("<", 1000000000), b"\xa1\xb2\x3c\x4d": (">", 1000000000)}
    if header[:4] not in formats:
        raise ValueError("unsupported pcap header")
    endian, precision = formats[header[:4]]
    linktype = struct.unpack_from(endian + "I", header, 20)[0]
    if linktype not in (1, 101, 113, 276):
        raise ValueError("unsupported capture link type")
    while True:
        record = _read(stream, 16)
        if record is None:
            return
        seconds, fraction, length, original_length = struct.unpack(endian + "IIII", record)
        if length > MAX_PACKET or fraction >= precision:
            raise ValueError("invalid capture record")
        packet = _read(stream, length)
        if packet is None:
            raise ValueError("missing capture packet")
        decoded = decode_packet(packet, linktype)
        if decoded is None:
            continue
        source, destination, payload = decoded
        sip = sip_headers(payload)
        if sip is None:
            continue
        first, headers = sip
        try:
            stamp = datetime.fromtimestamp(seconds + fraction / precision, timezone.utc).isoformat(timespec="microseconds")
        except (ValueError, OverflowError, OSError):
            continue
        yield {"time": stamp, "source": source, "destination": destination,
               "transport": "UDP", "startLine": first, "headers": headers}


class EvidenceWriter:
    def __init__(self, directory):
        self.directory = Path(directory)
        self.directory.mkdir(mode=0o750, parents=True, exist_ok=True)
        self.stream = None
        self.size = 0
        self.path = None
        self.last_stamp = 0

    def write(self, record):
        line = (json.dumps(record, ensure_ascii=False, separators=(",", ":")) + "\n").encode()
        if self.stream is None or self.size + len(line) > FILE_BYTES:
            self.close()
            while True:
                self.last_stamp = max(time.time_ns(), self.last_stamp + 1)
                self.path = self.directory / ("sip-observed-" + str(self.last_stamp) + ".jsonl")
                try:
                    self.stream = os.fdopen(os.open(self.path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "wb")
                    break
                except FileExistsError:
                    continue
            self.size = 0
            paths = sorted(self.directory.glob("sip-observed-*.jsonl"), reverse=True)
            for old in paths[FILE_COUNT:]:
                if old.is_file() and not old.is_symlink():
                    old.unlink()
        self.stream.write(line)
        self.stream.flush()
        self.size += len(line)

    def close(self):
        if self.stream:
            self.stream.close()
        self.stream = None


def main():
    parser = argparse.ArgumentParser(description="Passive UDP SIP header observer; never stores audio or raw captures")
    parser.add_argument("--directory", type=Path, required=True)
    parser.add_argument("--ports", default="5080,6060")
    parser.add_argument("--interface", default="any")
    args = parser.parse_args()
    ports = args.ports.split(",")
    if not ports or len(ports) > 16 or any(not port.isdecimal() or not 1 <= int(port) <= 65535 for port in ports):
        parser.error("ports must be a comma-separated list of 1-16 UDP port numbers")
    capture_filter = "udp and (" + " or ".join("port " + str(int(port)) for port in ports) + ")"
    writer = EvidenceWriter(args.directory)
    process = subprocess.Popen(["tcpdump", "-i", args.interface, "-nn", "-s", "0", "-U", "-w", "-", capture_filter], stdout=subprocess.PIPE)
    stopped = False

    def stop(signum, frame):
        nonlocal stopped
        stopped = True
        if process.poll() is None:
            process.terminate()

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    print("SIP observer started: " + capture_filter + "; UDP headers only; retained evidence capped at 48 MiB", flush=True)
    try:
        for record in observations(process.stdout):
            writer.write(record)
        if not stopped:
            raise RuntimeError("tcpdump exited unexpectedly")
    finally:
        writer.close()
        if process.poll() is None:
            process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)
        process.stdout.close()


if __name__ == "__main__":
    main()
