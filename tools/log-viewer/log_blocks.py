# SPDX-License-Identifier: Apache-2.0

from dataclasses import dataclass, field
import hashlib
import os
import threading


BLOCK_BYTES = 256 * 1024


def _fingerprint(key):
    digest = hashlib.blake2b(key.encode("utf-8"), digest_size=6).digest()
    fingerprint = 0
    for index in (0, 2, 4):
        fingerprint |= 1 << int.from_bytes(digest[index:index + 2], "little")
    return fingerprint


@dataclass
class Block:
    start: int
    end: int
    line: int
    fingerprint: int


@dataclass
class FileIndex:
    identity: tuple
    size: int = 0
    modified: int = 0
    offset: int = 0
    line: int = 0
    anchor: bytes = b""
    blocks: list = field(default_factory=list)
    warnings: set = field(default_factory=set)


class LogBlockIndex:
    def __init__(self, max_line_bytes=256 * 1024):
        self.max_line_bytes = max_line_bytes
        self.files = {}
        self.lock = threading.RLock()

    def _update(self, path, source, extract_keys):
        with path.open("rb") as stream:
            stat = os.fstat(stream.fileno())
            identity = (stat.st_dev, stat.st_ino)
            key = (source, str(path))
            cached = self.files.get(key)
            if cached and cached.offset:
                stream.seek(max(0, cached.offset - len(cached.anchor)))
                anchor = stream.read(len(cached.anchor))
            else:
                anchor = b""
            if (cached is None or cached.identity != identity or stat.st_size < cached.size
                    or anchor != cached.anchor
                    or (stat.st_size == cached.size and stat.st_mtime_ns != cached.modified)):
                cached = FileIndex(identity)
                self.files[key] = cached
            if stat.st_size == cached.size and stat.st_mtime_ns == cached.modified:
                return cached
            cached.warnings.discard("日志末行尚未写完，链路可能不完整，请稍后刷新。")
            if cached.blocks and cached.blocks[-1].end - cached.blocks[-1].start < BLOCK_BYTES:
                last = cached.blocks.pop()
                cached.offset, cached.line = last.start, last.line
            stream.seek(cached.offset)
            block_start = cached.offset
            block_line = cached.line
            fingerprint = 0
            while stream.tell() < stat.st_size:
                start = stream.tell()
                line = stream.readline(min(self.max_line_bytes + 1, stat.st_size - start))
                oversized = len(line) > self.max_line_bytes
                if oversized:
                    cached.warnings.add("跳过超长日志行，链路可能不完整。")
                    while not line.endswith(b"\n") and stream.tell() < stat.st_size:
                        line = stream.readline(min(self.max_line_bytes + 1, stat.st_size - stream.tell()))
                if not line.endswith(b"\n"):
                    cached.warnings.add("日志末行尚未写完，链路可能不完整，请稍后刷新。")
                    break
                if not oversized:
                    for value in extract_keys(line):
                        fingerprint |= _fingerprint(value)
                cached.offset = stream.tell()
                cached.line += 1
                if cached.offset - block_start >= BLOCK_BYTES:
                    cached.blocks.append(Block(block_start, cached.offset, block_line, fingerprint))
                    block_start, block_line, fingerprint = cached.offset, cached.line, 0
            if cached.offset > block_start:
                cached.blocks.append(Block(block_start, cached.offset, block_line, fingerprint))
            cached.size, cached.modified = stat.st_size, stat.st_mtime_ns
            stream.seek(max(0, cached.offset - 64))
            cached.anchor = stream.read(min(64, cached.offset))
            return cached

    def lines(self, source, paths, extract_keys, keys, warnings, *, max_scan_bytes):
        if not keys:
            return
        fingerprints = [_fingerprint(value) for value in keys]
        with self.lock:
            active = {str(path) for path in paths}
            for cache_key in list(self.files):
                if cache_key[0] == source and cache_key[1] not in active:
                    del self.files[cache_key]
            remaining = max_scan_bytes
            for path in paths:
                if path.suffix == ".gz":
                    warnings.add("压缩的历史日志未读取，链路可能不完整；请先在独立目录解压后查询。")
                    continue
                try:
                    cached = self._update(path, source, extract_keys)
                    warnings.update(cached.warnings)
                    with path.open("rb") as stream:
                        initial = os.fstat(stream.fileno())
                        if (initial.st_dev, initial.st_ino) != cached.identity or initial.st_size < cached.offset:
                            warnings.add("扫描时日志文件发生替换或截断，链路可能不完整，请刷新重试。")
                            continue
                        for block in cached.blocks:
                            if not any(block.fingerprint & mask == mask for mask in fingerprints):
                                continue
                            if block.end - block.start > remaining:
                                warnings.add("相关日志读取达到 64 MiB 上限，链路不完整；请核对原始文件。")
                                return
                            remaining -= block.end - block.start
                            stream.seek(block.start)
                            number = block.line
                            skipping = False
                            while stream.tell() < block.end:
                                line = stream.readline(min(self.max_line_bytes + 1, block.end - stream.tell()))
                                if not line:
                                    warnings.add("扫描时日志文件发生截断，链路可能不完整，请刷新重试。")
                                    break
                                oversized = skipping or len(line) > self.max_line_bytes
                                skipping = not line.endswith(b"\n")
                                if not skipping:
                                    number += 1
                                if not oversized and not skipping and keys.intersection(extract_keys(line)):
                                    yield path.name, number, line
                        current = path.stat()
                        if (current.st_dev, current.st_ino) != cached.identity or current.st_size < cached.offset:
                            warnings.add("扫描时日志文件发生替换或截断，链路可能不完整，请刷新重试。")
                except OSError:
                    warnings.add("部分日志文件无法读取，链路可能不完整。")
