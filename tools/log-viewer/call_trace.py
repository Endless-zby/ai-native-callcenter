# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import re
import uuid
from datetime import datetime, timedelta, timezone
from zoneinfo import ZoneInfo
from log_blocks import LogBlockIndex


MAX_SCAN_BYTES = 64 * 1024 * 1024
MAX_LINE_BYTES = 256 * 1024
MAX_EVENTS = 10000
MAX_TRACE_BYTES = 8 * 1024 * 1024
MAX_FS_LOG_LINES = 3000
MAX_FS_LOG_BYTES = 2 * 1024 * 1024
SWITCH_LINE = re.compile(r"^(?P<channel>[0-9a-fA-F-]{36})\s+(?P<time>\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+)\s+.*?\[(?P<level>DEBUG|INFO|NOTICE|WARNING|ERR|CRIT)\]\s+(?P<message>.*)$")
CHANNEL_PREFIX = re.compile(r"^([0-9a-fA-F-]{36})\s")
SIP_URI_USER = re.compile(r"sips?:([^@;>\s]+)", re.IGNORECASE)
SIP_URI_HOST = re.compile(r"sips?:(?:[^@;>\s]+@)?([^;>\s]+)", re.IGNORECASE)
SOFIA_DIAL_USER = re.compile(r"sofia/(?:internal|external|gateway/[^/\s]+)/([A-Za-z0-9_.+-]+)")
AUDIO_RTP_PORTS = re.compile(r"AUDIO RTP \[[^\]]+\] (\S+) port (\d+) -> (\S+) port (\d+)")
DIAL_NUMBER = re.compile(r"^\+?\d{2,20}$")
LEG_CALLER = "CALLER"
LEG_AI = "AI"
LEG_OTHER = "OTHER"
LOG_INDEX = LogBlockIndex(MAX_LINE_BYTES)


def _uri_user(value):
    match = SIP_URI_USER.search(str(value or ""))
    return match[1].lower() if match else ""


def _uri_users(value):
    return {user.lower() for user in SIP_URI_USER.findall(str(value or ""))}


def _uri_hosts(value):
    return {host.lower() for host in SIP_URI_HOST.findall(str(value or "")) if host}


def _dial_users(message):
    return {user.lower() for user in SOFIA_DIAL_USER.findall(message) if DIAL_NUMBER.match(user)}


def _endpoint_ip(value):
    endpoint = str(value or "")
    if endpoint.startswith("["):
        return endpoint[1:].split("]", 1)[0]
    return endpoint.rsplit(":", 1)[0] if ":" in endpoint else endpoint


def _keys(line, source):
    keys = set()
    if source == "switch":
        text = line.decode("utf-8", errors="replace")
        match = SWITCH_LINE.match(text)
        if match:
            keys.add("channel:" + match["channel"].lower())
            if "receiving invite from " in match["message"]:
                sip_id = re.search(r"call-id: (\S+)", match["message"])
                if sip_id:
                    keys.add("sip:" + sip_id[1])
            if "sofia/" in match["message"]:
                for user in _dial_users(match["message"]):
                    keys.add("number:" + user)
        else:
            prefix = CHANNEL_PREFIX.match(text)
            if prefix:
                keys.add("channel:" + prefix[1].lower())
        return keys
    record = _json(line)
    for field, prefix in (("callId", "call:"), ("channelId", "channel:"), ("sipCallId", "sip:")):
        value = record.get(field)
        if isinstance(value, str) and value:
            keys.add(prefix + (value if prefix == "sip:" else value.lower()))
    headers = record.get("headers", {})
    if isinstance(headers, dict):
        for name, value in headers.items():
            if not isinstance(name, str):
                continue
            prefix = {"x-aicc-channel-id": "channel:", "call-id": "sip:", "i": "sip:"}.get(name.lower())
            if isinstance(value, list):
                value = value[0] if value else ""
            if prefix and isinstance(value, str) and value:
                keys.add(prefix + (value if prefix == "sip:" else value.lower()))
        if source == "sip":
            for text in (record.get("startLine", ""), _header(headers, "from"), _header(headers, "to")):
                for user in _uri_users(text):
                    keys.add("number:" + user)
                for host in _uri_hosts(text):
                    keys.add("number:" + host)
            cseq = _header(headers, "cseq").split()
            if cseq:
                keys.add("method:" + cseq[-1].upper())
            minute = _minute_key(record.get("time"))
            if minute:
                keys.add(minute)
    return keys


def _matching_lines(paths, warnings, source, keys):
    return LOG_INDEX.lines(source, paths, lambda line: _keys(line, source), keys, warnings,
                           max_scan_bytes=MAX_SCAN_BYTES)


def _files(directory, pattern, warnings):
    if directory is None:
        return []
    directory = Path(directory)
    if not directory.is_dir():
        warnings.add("日志目录不存在或不可读，链路可能不完整。")
        return []
    return sorted((path for path in directory.glob(pattern)
                   if path.is_file() and not path.is_symlink()
                   and path.resolve().parent == directory.resolve()), reverse=True)


def _json(line):
    try:
        value = json.loads(line)
        return value if isinstance(value, dict) else {}
    except (ValueError, RecursionError, UnicodeError):
        return {}


def _time_key(value):
    try:
        stamp = datetime.fromisoformat(value.replace("Z", "+00:00"))
        if stamp.tzinfo is None:
            raise ValueError("missing timezone")
        fraction = re.search(r"\.(\d+)", value)
        nanos = int(fraction[1][:9].ljust(9, "0")) if fraction else 0
        return stamp.astimezone(timezone.utc), nanos
    except (ValueError, TypeError, AttributeError, OverflowError):
        return datetime.max.replace(tzinfo=timezone.utc), 0


def _minute_key(value):
    text = str(value or "")
    if len(text) >= 16 and (text.endswith("Z") or text.endswith("+00:00") or text.endswith("-00:00") or text.endswith("+0000")):
        return "minute:" + text[:16]
    stamp = _time_key(text)
    if stamp[0] == datetime.max.replace(tzinfo=timezone.utc):
        return ""
    return "minute:" + stamp[0].strftime("%Y-%m-%dT%H:%M")


def _minute_keys(start, end):
    keys = set()
    cursor = start.replace(second=0, microsecond=0)
    last = end.replace(second=0, microsecond=0)
    while cursor <= last:
        keys.add("minute:" + cursor.strftime("%Y-%m-%dT%H:%M"))
        cursor += timedelta(minutes=1)
    return keys


def _event(record, filename, number, source="AICC"):
    return {"time": str(record.get("time", "")), "source": source,
            "event": str(record.get("event") or record.get("msg", "")),
            "description": str(record.get("msg", "")),
            "level": str(record.get("level", "INFO")),
            "logFile": filename, "line": number, "record": record}


def _application_event(record, filename, number):
    event = record.get("event", "")
    message = record.get("msg", "")
    descriptions = {
        "invite accepted": "AI 接收到 FreeSWITCH 的 INVITE",
        "ai conversation started": "模型会话已启动",
        "provider connection upgraded": "模型 WebSocket 连接已建立",
        "hanging up after the farewell": "告别音播放完成，开始执行挂断",
        "sip bye sent": "AI → FreeSWITCH：已发送 BYE（本地 UDP 写入成功，尚不能证明对端收到）",
        "caller leg ended, closing the model session": "AI 支路结束，关闭模型会话",
        "transferring the caller to the fallback queue": "AI 服务故障，转入人工兜底队列；来电侧继续保持通话",
    }
    keep = (event.startswith(("CALL_", "SWITCH_", "PARTY_", "TOOL_"))
            or event in {"MODEL_PLAYBACK_DRAINED", "MODEL_CALLER_TRANSCRIPT", "MODEL_BOT_TRANSCRIPT"}
            or message in descriptions or record.get("level") in {"ERROR", "WARN"}
            or message in {"flow entered phase", "tool ran", "ai call could not run", "media went dead"}
            or message.startswith("flow reached a terminal phase"))
    if not keep:
        return None
    result = _event(record, filename, number)
    if message in descriptions:
        result["description"] = descriptions[message]
        if message == "sip bye sent" and record.get("to"):
            result["description"] += "；实际发送目标：" + str(record["to"])
        if message == "hanging up after the farewell" and record.get("reason"):
            result["description"] += "；原因：" + str(record["reason"])
    elif event == "MODEL_PLAYBACK_DRAINED":
        result["description"] = "模型第 " + str(record.get("turn", "?")) + " 轮音频在应用播放队列中播放完成"
    elif event in {"MODEL_CALLER_TRANSCRIPT", "MODEL_BOT_TRANSCRIPT"}:
        result["description"] = ("用户转写：" if event == "MODEL_CALLER_TRANSCRIPT" else "模型生成文本（不代表已完整播放）：") + str(record.get("content", ""))
    elif event.startswith("TOOL_") or message == "tool ran":
        result["description"] = ("工具请求：" if event == "TOOL_CALL_REQUESTED" else "工具处理：") + str(record.get("tool", ""))
        if "isOk" in record:
            result["description"] += "；成功" if record["isOk"] else "；失败或被拒绝"
    elif event == "PARTY_STATE_CHANGED":
        result["description"] = "通道状态：" + str(record.get("fromState", "")) + " → " + str(record.get("state", "")) + "；" + str(record.get("cause", ""))
    elif event == "CALL_COMMAND_REQUESTED":
        result["description"] = "已请求交换机操作：" + str(record.get("operation", ""))
    elif event == "SWITCH_COMMAND_RESULT":
        result["description"] = "交换机命令返回：" + str(record.get("command", "")) + "；" + str(record.get("outcome", ""))
    return result


def _header(headers, name):
    for key, value in headers.items():
        if isinstance(key, str) and key.lower() == name:
            return str(value[0]) if isinstance(value, list) and value else str(value or "")
    return ""


def _fs_log_description(message):
    """Turn one FreeSWITCH log message into a short explanation for operators."""
    if "receiving invite from " in message:
        match = re.search(r"receiving invite from (\S+)", message)
        return "收到 SIP 来电 INVITE；实际信令来源：" + (match[1] if match else "未记录") + "。"
    if "New Channel" in message:
        return "新建一路通话通道。"
    if "Setting NAT mode based on via port" in message:
        return "根据 Via 端口判断对端经过 NAT。"
    if "Remote SDP:" in message:
        return "对端发来的 SDP 媒体参数。"
    if "Local SDP" in message:
        return "本端发给对端的 SDP 媒体参数。"
    if message.startswith("v="):
        return "SDP 版本行（固定为 0）。"
    if message.startswith("o="):
        return "SDP 发起者信息；这里的地址不是实际媒体目标。"
    if message.startswith("s="):
        return "SDP 会话名称。"
    if message.startswith("c=IN IP4"):
        return "SDP 媒体地址：" + message.split()[-1] + "。"
    if message.startswith("m=audio"):
        return "SDP 音频媒体端口和编码列表。"
    if message.startswith("a=rtpmap"):
        return "SDP 音频编码映射。"
    if message.startswith("a=fmtp"):
        return "SDP 编码附加参数（这里是 DTMF 范围）。"
    if message.startswith("a=ptime"):
        return "SDP：每个 RTP 包的时长。"
    if message.startswith("a=sendrecv"):
        return "SDP：媒体方向为双方收发。"
    if "Processing " in message and " in context " in message:
        return "路由处理：按被叫号码进入对应拨号上下文。"
    if "Dialplan:" in message:
        if "Regex (PASS)" in message:
            return "拨号计划规则匹配成功。"
        if "Regex (FAIL)" in message:
            return "拨号计划规则不匹配。"
        if "Action " in message:
            return "执行拨号计划动作。"
        return "检查/解析拨号计划规则。"
    if "bridge(" in message:
        return "执行 bridge，开始桥接两路通话。"
    if "sched_transfer" in message:
        match = re.search(r"\+(\d+)", message)
        return ("安排 " + match[1] + " 秒后的定时任务（最大通话时长保护，不是立即挂断）。"
                if match else "安排定时任务。")
    if "record_session" in message:
        return "开始录音。"
    if "Set Codec" in message:
        return "选定音频编码。"
    if "Audio Codec Compare" in message:
        if "saved as a match" in message:
            return "保存匹配到的音频编码。"
        return "比较双方支持的音频编码。"
    if ("Set telephone-event" in message or "Set 2833" in message
            or "Set rtp dtmf delay" in message):
        return "配置 DTMF 按键事件。"
    if "AUDIO RTP [" in message:
        match = re.search(
            r"AUDIO RTP \[[^\]]+\] (\S+) port (\d+) -> (\S+) port (\d+)", message)
        if match:
            return ("建立 RTP 端点：本端 " + match[1] + ":" + match[2]
                    + " → 对端 " + match[3] + ":" + match[4]
                    + "（只是发送目标，不代表对方已收到）。")
        return "建立 RTP 媒体端点。"
    if "Starting timer [soft]" in message:
        return "启动 RTP 定时器，按 20ms 发包。"
    if "Pre-Answer" in message:
        return "提前应答/早期媒体。"
    if "Audio params are unchanged" in message:
        return "媒体参数没有变化。"
    if "Callstate Change" in message:
        return "通话状态变化。"
    if "has been answered" in message:
        return "该通道已应答。"
    if "Auto Changing audio port from " in message:
        match = re.search(r"from (\S+) to (\S+)", message)
        if match:
            return ("实际 RTP 源与 SDP 不一致，自动将媒体目标从 "
                    + match[1] + " 改为 " + match[2] + "。")
        return "实际 RTP 源与 SDP 不一致，自动修正媒体目标。"
    if "Correct audio ip/port confirmed" in message:
        return "确认收到该通道的 RTP，媒体地址/端口已采用实际来源。"
    if "No silence detection configured" in message:
        return "未配置静音检测，按语音开始处理（正常）。"
    if "Originate Resulted in Success" in message:
        return "发起新通话腿成功。"
    if "Originate Resulted in Error" in message or "Cannot create outgoing channel" in message:
        return "发起新通话腿失败；请看后面的原因。"
    if "Parsing global variables" in message:
        return "读取全局变量，准备发起/桥接。"
    if "Play Ringback Tone" in message:
        return "播放回铃音。"
    if "Raw Codec Activation Success" in message:
        return "启用音频编解码。"
    if "sending invite call-id" in message:
        return "向新通话腿发送 INVITE。"
    if "sending invite version" in message:
        return "记录发送 INVITE 的版本信息。"
    if "entering state [" in message:
        return "SIP 呼叫状态变化。"
    if "BRIDGE THREAD DONE" in message:
        return "桥接线程结束。"
    if "ending bridge by request from write function" in message:
        return "写线程请求结束桥接。"
    if "Hangup " in message or "hanging up, cause:" in message:
        match = (re.search(r"cause: ([A-Z_]+)", message)
                 or re.search(r"\[([A-Z_]+)\]$", message))
        cause = match[1] if match else ""
        names = {"NORMAL_CLEARING": "正常结束", "NO_USER_RESPONSE": "对端无应答",
                 "NO_ANSWER": "无人接听", "CALL_REJECTED": "被拒绝"}
        if cause:
            return "通道挂断；原因：" + cause + ("（" + names[cause] + "）" if cause in names else "") + "。"
        return "通道挂断。"
    if "Sending BYE to" in message:
        return "向对端发送 BYE 结束 SIP 对话（发送动作，不保证对方收到）。"
    if "Overriding SIP cause" in message:
        return "桥接两端挂断原因不同，采用另一端的结束原因（正常收尾）。"
    if "skip receive message" in message:
        return "通道已挂断，忽略后续消息（正常清理）。"
    if "Channel is hung up" in message:
        return "通道已经挂断。"
    if "Session " in message and "Locked, Waiting" in message:
        return "会话清理时等待其他引用释放。"
    if "Session " in message and "Ended" in message:
        return "会话结束。"
    if "Close Channel" in message:
        return "关闭通道。"
    if "Record session sample rate" in message:
        return "设置录音采样率。"
    if "Attaching BUG" in message:
        return "挂载录音/媒体处理模块。"
    if "Removing BUG" in message:
        return "移除录音/媒体处理模块。"
    if "Stop recording" in message:
        return "停止录音。"
    if "destroy/unlink session from object" in message:
        return "清理时解绑应用对象。"
    if "setVariable" in message:
        return "应用给本次通话设置变量。"
    if "EXECUTE [depth=" in message:
        return "执行拨号计划动作。"
    if "mod_dptools.c:1671 SET" in message:
        return "设置通话变量。"
    if "EXPORTING[" in message or "EXPORT (export_vars)" in message:
        return "导出通话变量到事件。"
    if "State Change" in message or "Running State Change" in message or "Standard " in message:
        return "FreeSWITCH 状态机流转（正常调试信息）。"
    if "State " in message or "going to sleep" in message:
        return "FreeSWITCH 状态机流转（正常调试信息）。"
    if "SOFIA " in message or "sofia.c:" in message:
        return "Sofia SIP 模块状态变化。"
    return "FreeSWITCH 内部调试信息。"


def resolve_call_id(log_dir, identifier, fs_log_dir, warnings):
    if not isinstance(identifier, str) or not identifier or len(identifier) > 256 or any(ord(char) < 32 for char in identifier):
        raise ValueError("invalid call identifier")
    fallback = ""
    try:
        value = uuid.UUID(identifier)
    except ValueError:
        pass
    else:
        if not value.int:
            raise ValueError("nil call ID")
        fallback = str(value)
    channels = set()
    for _, _, line in _matching_lines(_files(fs_log_dir, "freeswitch.log*", warnings), warnings,
                                       "switch", {"sip:" + identifier}):
        text = line.decode("utf-8", errors="replace")
        match = SWITCH_LINE.match(text)
        if match and "receiving invite from " in match["message"]:
            sip_id = re.search(r"call-id: (\S+)", match["message"])
            if sip_id and sip_id[1] == identifier:
                channels.add(match["channel"])
    found = set()
    keys = {"sip:" + identifier} | {"channel:" + channel.lower() for channel in channels}
    if fallback:
        keys.add("call:" + fallback)
    for _, _, line in _matching_lines(_files(log_dir, "aicc-*.log", warnings), warnings, "app", keys):
        record = _json(line)
        headers = record.get("headers", {})
        caller_channel = next((value for key, value in headers.items() if key.lower() == "x-aicc-channel-id"), None) if isinstance(headers, dict) else None
        if (str(record.get("callId", "")).lower() == fallback and fallback
                or record.get("sipCallId") == identifier
                or (isinstance(record.get("channelId"), str) and record["channelId"] in channels)
                or (isinstance(caller_channel, str) and caller_channel in channels)):
            try:
                value = uuid.UUID(str(record.get("callId", "")))
                if value.int:
                    found.add(str(value))
            except ValueError:
                pass
    if not found and fallback:
        return fallback
    if len(found) != 1:
        raise ValueError("Call-ID 未匹配到唯一通话，请核对 ID 或使用 AICC 通话 ID。")
    return found.pop()


def _packets(directory, warnings, keys):
    for filename, number, line in _matching_lines(_files(directory, "*.jsonl", warnings), warnings,
                                                "sip", keys):
        yield filename, number, _json(line)
    remaining = MAX_SCAN_BYTES
    for path in _files(directory, "*.sip.json", warnings):
        try:
            size = path.stat().st_size
            if size > min(remaining, 16 * 1024 * 1024):
                warnings.add("SIP 报文文件过大，未全部读取；信令链路可能不完整。")
                continue
            remaining -= size
            with path.open("rb") as stream:
                value = json.loads(stream.read(size + 1))
            if isinstance(value, list):
                for index, packet in enumerate(value, 1):
                    if isinstance(packet, dict):
                        yield path.name, index, packet
        except (OSError, ValueError, RecursionError):
            warnings.add("部分 SIP 报文文件无法解析，信令链路可能不完整。")


def _trace_window(events, fs_logs, started_at, ended_at):
    invalid = datetime.max.replace(tzinfo=timezone.utc)
    end_stamp = _time_key(str(ended_at))[0] if ended_at else invalid
    stamps = []
    for value in (started_at, ended_at):
        if value:
            key = _time_key(str(value))
            if key[0] != invalid:
                stamps.append(key[0])
    for event in events:
        key = _time_key(str(event.get("time", "")))
        if key[0] != invalid and (end_stamp == invalid or key[0] <= end_stamp):
            stamps.append(key[0])
    for entry in fs_logs:
        key = _time_key(str(entry.get("time", "")))
        if key[0] != invalid and (end_stamp == invalid or key[0] <= end_stamp):
            stamps.append(key[0])
    if not stamps:
        return None
    return min(stamps) - timedelta(seconds=2), max(stamps) + timedelta(seconds=5)


def _packet_belongs_to_call(packet, headers, call_numbers, switch_ips, window):
    """Say whether an unlinked capture packet is another leg of this call.

    The switch log writes "(null)" instead of the Call-ID of an INVITE it
    sends itself, so an agent, queue or outbound leg can only be tied to the
    call by its numbers and the switch address inside the call's time window.
    """
    if not call_numbers or not switch_ips or window is None:
        return False
    stamp = _time_key(str(packet.get("time", "")))
    if stamp[0] == datetime.max.replace(tzinfo=timezone.utc):
        return False
    if not (window[0] <= stamp[0] <= window[1]):
        return False
    source_ip = _endpoint_ip(packet.get("source", ""))
    destination_ip = _endpoint_ip(packet.get("destination", ""))
    if source_ip not in switch_ips and destination_ip not in switch_ips:
        return False
    cseq = _header(headers, "cseq").split()
    method = cseq[-1].upper() if cseq else ""
    if method not in {"INVITE", "ACK", "BYE", "CANCEL"}:
        return False
    if method == "INVITE" and source_ip not in switch_ips:
        # The switch originates every non-caller leg (agent, queue, outbound).
        # A new inbound INVITE from the caller side is a separate call.
        return False
    from_user = _uri_user(_header(headers, "from"))
    to_user = _uri_user(_header(headers, "to"))
    request_user = _uri_user(packet.get("startLine", ""))
    return from_user in call_numbers and (to_user in call_numbers or request_user in call_numbers)


def _dial_leg(start_line, headers, caller_channel, ai_channel, channel_dial):
    for user in (_uri_user(start_line), _uri_user(_header(headers, "to")), _uri_user(_header(headers, "from"))):
        if not user:
            continue
        channels = [channel for channel, users in channel_dial.items() if user in users]
        if not channels:
            continue
        if caller_channel and caller_channel.lower() in channels:
            return LEG_CALLER
        if ai_channel and ai_channel in channels:
            return LEG_AI
        return LEG_OTHER
    return LEG_OTHER


def call_trace(log_dir, call_id, fs_log_dir=None, sip_log_dir=None, fs_timezone="UTC"):
    warnings = set()
    call_id = resolve_call_id(log_dir, call_id, fs_log_dir, warnings)
    zone = ZoneInfo(fs_timezone)
    events = []
    channels = set()
    sip_ids = set()
    caller_sip_ids = set()
    caller_channel = ""
    caller = ""
    callee = ""
    has_start = False
    app_bye = False
    switch_bye = False
    started_at = None
    ended_at = None
    anomalies = []
    termination = "未确认"
    termination_evidence = ""
    agent_hangup = False
    bot_hangup_at = None
    caller_hangup_at = None
    released_channels = {}
    device = {"userAgent": "", "sourceAddress": "", "contact": "", "sipCallId": "", "evidence": None}
    retained_bytes = 0
    fs_logs = []
    fs_log_bytes = 0
    fs_log_truncated = False
    fs_context = {}
    ai_sip_ids = set()
    app_rtp_port = 0
    channel_dial = {}
    channel_rtp = {}
    switch_ips = set()

    def append(event):
        nonlocal retained_bytes
        size = len(json.dumps(event, ensure_ascii=False).encode())
        if len(events) >= MAX_EVENTS:
            warnings.add("事件达到 10000 条上限，链路不完整。")
            return
        if retained_bytes + size > MAX_TRACE_BYTES:
            warnings.add("链路内容达到 8 MiB 上限，链路不完整。")
            return
        retained_bytes += size
        events.append(event)

    paths = _files(log_dir, "aicc-*.log", warnings)
    for filename, number, line in _matching_lines(paths, warnings, "app", {"call:" + call_id}):
        if call_id.encode() not in line.lower():
            continue
        record = _json(line)
        if str(record.get("callId", "")).lower() != call_id:
            continue
        if record.get("msg") == "invite accepted":
            started_at = record.get("time")
        if record.get("event") == "PARTY_STATE_CHANGED" and record.get("state") == "RELEASED":
            stamp = record.get("time")
            if stamp and isinstance(record.get("channelId"), str):
                released_channels[record["channelId"]] = stamp
        if record.get("msg") == "hanging up after the farewell":
            termination = "机器人"
            bot_hangup_at = record.get("time")
            termination_evidence = str(record.get("reason") or "告别播放完成后挂断")
        if record.get("event") == "CALL_COMMAND_REQUESTED" and record.get("operation") == "HANGUP":
            agent_hangup = True
        if (record.get("level") in {"WARN", "ERROR", "CRITICAL"}
                or record.get("msg") == "the provider never answered the caller's turn; asking for it"):
            anomalies.append({"time": record.get("time", ""), "message": str(record.get("msg", "")),
                              "error": str(record.get("error", ""))})
        if isinstance(record.get("channelId"), str) and record["channelId"]:
            channels.add(record["channelId"])
        if isinstance(record.get("sipCallId"), str) and record["sipCallId"]:
            sip_ids.add(record["sipCallId"])
            ai_sip_ids.add(record["sipCallId"])
        if record.get("msg") == "rtp started" and isinstance(record.get("port"), int):
            app_rtp_port = record["port"]
        if record.get("msg") == "invite accepted":
            raw_headers = record.get("headers", {})
            headers = {key.lower(): value for key, value in raw_headers.items()} if isinstance(raw_headers, dict) else {}
            caller = str(headers.get("x-aicc-ani", ""))
            callee = str(headers.get("x-aicc-did", ""))
            caller_channel = str(headers.get("x-aicc-channel-id", ""))
            if caller_channel:
                channels.add(caller_channel)
            if not app_rtp_port and isinstance(record.get("rtpPort"), int):
                app_rtp_port = record["rtpPort"]
            has_start = True
        if record.get("msg") == "sip bye sent":
            app_bye = True
        event = _application_event(record, filename, number)
        if event:
            append(event)

    keys = {"sip:" + value for value in sip_ids} | {"channel:" + value.lower() for value in channels}
    for filename, number, line in _matching_lines(paths, warnings, "app", keys):
        record = _json(line)
        if record.get("callId"):
            continue
        if not ((isinstance(record.get("sipCallId"), str) and record["sipCallId"] in sip_ids)
                or (isinstance(record.get("channelId"), str) and record["channelId"] in channels)):
            continue
        if isinstance(record.get("sipCallId"), str) and record["sipCallId"]:
            ai_sip_ids.add(record["sipCallId"])
        event = _application_event(record, filename, number)
        if event:
            append(event)

    if fs_log_dir is None:
        warnings.add("未配置 FreeSWITCH 日志目录，当前只展示应用中已记录的链路。")
    if sip_log_dir is None:
        warnings.add("未配置 SIP 信令采集，普通交换机日志无法提供实际 BYE 目的 IP、设备标识和回包；启用采集后只对新通话生效。")
    for filename, number, line in _matching_lines(_files(fs_log_dir, "freeswitch.log*", warnings), warnings,
                                                "switch", {"channel:" + value.lower() for value in channels}):
        text = line.decode("utf-8", errors="replace").rstrip()
        if text[:36] not in channels:
            continue
        match = SWITCH_LINE.match(text)
        if match:
            message = match["message"]
            stamp = datetime.fromisoformat(match["time"]).replace(tzinfo=zone).astimezone(timezone.utc).isoformat()
            level = match["level"]
            channel_id = match["channel"]
            fs_context[(filename, channel_id.lower())] = (stamp, level)
        else:
            if len(text) <= 37 or text[36] != " ":
                continue
            message = text[37:]
            channel_id = text[:36]
            stamp, level = fs_context.get((filename, channel_id.lower()), ("", "DEBUG"))
        channel_key = channel_id.lower()
        if "New Channel " in message:
            dial_users = _dial_users(message)
            if dial_users:
                channel_dial.setdefault(channel_key, set()).update(dial_users)
        if "AUDIO RTP [" in message:
            rtp_ports = AUDIO_RTP_PORTS.search(message)
            if rtp_ports:
                switch_ips.add(rtp_ports[1])
                channel_rtp.setdefault(channel_key, set()).add((rtp_ports[2], rtp_ports[4]))
        line_bytes = len(text.encode("utf-8"))
        if len(fs_logs) < MAX_FS_LOG_LINES and fs_log_bytes + line_bytes <= MAX_FS_LOG_BYTES:
            fs_logs.append({"time": stamp, "level": level, "channelId": channel_id,
                            "logFile": filename, "line": number, "message": message,
                            "description": _fs_log_description(message)})
            fs_log_bytes += line_bytes
        elif not fs_log_truncated:
            warnings.add("FreeSWITCH 原始日志达到展示上限，已截断；完整内容请直接查看 freeswitch.log。")
            fs_log_truncated = True
        if not match:
            continue
        record = {"time": stamp, "msg": message, "channelId": channel_id, "level": level}
        event = _event(record, filename, number, "FreeSWITCH")
        if "receiving invite from " in message:
            if match["channel"] == caller_channel and (started_at is None or _time_key(stamp) < _time_key(started_at)):
                started_at = stamp
            address = re.search(r"receiving invite from (\S+)", message)
            sip_id = re.search(r"call-id: (\S+)", message)
            if sip_id:
                sip_ids.add(sip_id[1])
                if match["channel"] == caller_channel:
                    caller_sip_ids.add(sip_id[1])
                    device["sipCallId"] = sip_id[1]
            if match["channel"] == caller_channel and address:
                device["sourceAddress"] = address[1]
                event["description"] = "FreeSWITCH 收到来电 INVITE；实际来源：" + address[1]
        elif "Sending BYE to " in message:
            is_caller = match["channel"] == caller_channel
            switch_bye = switch_bye or is_caller
            event["description"] = "FreeSWITCH → " + ("来电侧" if is_caller else "对端支路") + "：记录了 BYE 发送动作；通道名称不是实际发包地址，对端确认尚未知"
        elif "Hangup " in message:
            event["description"] = "FreeSWITCH 结束通道：" + message
        elif not any(key in message for key in ("Sending CANCEL", "bot finished", "bot leg vanished", "bot leg failed", "joining queue", "exit queue", "Sending ACK", "entering state [terminated]")):
            continue
        append(event)

    call_numbers = set()
    if caller:
        call_numbers.add(caller.lower())
    if callee:
        call_numbers.add(callee.lower())
    for users in channel_dial.values():
        call_numbers.update(users)
    ai_channel = ""
    if app_rtp_port:
        for channel, pairs in channel_rtp.items():
            if any(remote_port == str(app_rtp_port) for _, remote_port in pairs):
                ai_channel = channel
                break
    if not ai_channel and callee:
        matches = [channel for channel, users in channel_dial.items()
                   if callee.lower() in users and channel != caller_channel.lower()]
        if len(matches) == 1:
            ai_channel = matches[0]
    channel_legs = {}
    for channel in channels:
        if channel == caller_channel:
            channel_legs[channel] = LEG_CALLER
        elif channel.lower() == ai_channel:
            channel_legs[channel] = LEG_AI
        else:
            channel_legs[channel] = LEG_OTHER
    sip_legs = {}
    for value in caller_sip_ids:
        sip_legs[value] = LEG_CALLER
    for value in ai_sip_ids:
        sip_legs.setdefault(value, LEG_AI)
    call_ended_at = released_channels.get(caller_channel)
    call_window = _trace_window(events, fs_logs, started_at, call_ended_at)
    sip_keys = {"sip:" + value for value in sip_ids} | {"number:" + value for value in call_numbers}

    request_keys = {}
    packet_rows = []
    packet_keys = set()
    for filename, number, packet in _packets(sip_log_dir, warnings, sip_keys):
        headers = packet.get("headers", {})
        if not isinstance(headers, dict):
            continue
        sip_id = _header(headers, "call-id") or _header(headers, "i")
        if not sip_id:
            continue
        if sip_id not in sip_ids:
            if not _packet_belongs_to_call(packet, headers, call_numbers, switch_ips, call_window):
                continue
            sip_ids.add(sip_id)
            sip_legs[sip_id] = _dial_leg(packet.get("startLine", ""), headers,
                                         caller_channel, ai_channel, channel_dial)
        first = str(packet.get("startLine", ""))
        if not first.startswith(("INVITE ", "ACK ", "BYE ", "CANCEL ", "SIP/2.0 ")):
            continue
        packet_key = json.dumps([packet.get("time"), packet.get("source"), packet.get("destination"), first, headers], sort_keys=True)
        if packet_key in packet_keys:
            continue
        if len(packet_rows) >= MAX_EVENTS:
            warnings.add("SIP 报文达到 10000 条上限，链路不完整。")
            break
        packet_keys.add(packet_key)
        event = {"time": str(packet.get("time", "")), "source": "SIP 报文", "event": "SIP_MESSAGE",
                 "description": str(packet.get("source", "")) + " → " + str(packet.get("destination", "")) + "：" + first,
                 "level": "INFO", "logFile": filename, "line": number,
                 "record": {key: packet[key] for key in ("time", "source", "destination", "startLine") if key in packet}}
        event["record"]["headers"] = {key: value for key, value in headers.items()
                                        if isinstance(key, str) and key.lower() in {"call-id", "cseq", "user-agent", "server", "contact", "via", "route", "record-route", "from", "to", "reason"}}
        cseq = _header(headers, "cseq")
        via = _header(headers, "via")
        branch = re.search(r"branch=([^;\s]+)", via)
        transaction = (sip_id, cseq, branch[1] if branch else "")
        if (sip_id in caller_sip_ids and first.startswith("INVITE ")
                and packet.get("source") == device["sourceAddress"]):
            agent = _header(headers, "user-agent")
            if not device["evidence"] or (agent and not device["userAgent"]):
                device.update(userAgent=agent, sourceAddress=str(packet.get("source", "")),
                              contact=_header(headers, "contact"), sipCallId=sip_id,
                              evidence={"logFile": filename, "line": number})
            request_keys.setdefault("callerEndpoint", packet.get("source"))
            request_keys.setdefault("switchEndpoint", packet.get("destination"))
        packet_rows.append((event, packet, sip_id, transaction))

    packet_rows.sort(key=lambda item: _time_key(item[0]["time"]))
    fs_endpoints = {}
    for event, packet, sip_id, transaction in packet_rows:
        first = str(packet.get("startLine", ""))
        if sip_id not in fs_endpoints and first.startswith("INVITE "):
            if sip_id in caller_sip_ids:
                fs_endpoints[sip_id] = str(packet.get("destination", ""))
            else:
                fs_endpoints[sip_id] = str(packet.get("source", ""))
    outgoing = {}
    replies = {}
    for event, packet, sip_id, transaction in packet_rows:
        first = str(packet.get("startLine", ""))
        leg = sip_legs.get(sip_id, LEG_OTHER)
        leg_label = {LEG_CALLER: "来电侧", LEG_AI: "AI 机器人", LEG_OTHER: "其他支路"}.get(leg, "其他支路")
        source = str(packet.get("source", ""))
        destination = str(packet.get("destination", ""))
        fs_endpoint = fs_endpoints.get(sip_id, "")
        if fs_endpoint:
            direction = "OUT" if source == fs_endpoint else "IN"
        else:
            direction = "OUT" if _endpoint_ip(source) in switch_ips else "IN"
        event["leg"] = leg
        event["direction"] = direction
        event["description"] = leg_label + " SIP：" + source + " → " + destination + "；" + first
        event["sourceAddress"] = source
        event["destinationAddress"] = destination
        if (sip_id in caller_sip_ids and first.startswith(("BYE ", "CANCEL "))
                and packet.get("source") == request_keys.get("callerEndpoint")):
            stamp = str(packet.get("time", ""))
            if caller_hangup_at is None or _time_key(stamp) < _time_key(caller_hangup_at):
                caller_hangup_at = stamp
            if bot_hangup_at is None or _time_key(caller_hangup_at) < _time_key(bot_hangup_at):
                termination = "来电方"
                termination_evidence = "捕获来电方发出的 " + first.split(" ", 1)[0]
        if sip_id in caller_sip_ids and first.startswith("BYE ") and packet.get("source") == request_keys.get("switchEndpoint"):
            previous = outgoing.get(transaction, {"count": 0})
            outgoing[transaction] = {"count": previous["count"] + 1,
                                     "source": packet.get("source"), "destination": packet.get("destination")}
            if outgoing[transaction]["count"] > 1:
                event["description"] += "；同一 BYE 第 " + str(outgoing[transaction]["count"]) + " 次发送（重传）"
        elif first.startswith("SIP/2.0 ") and transaction in outgoing:
            status = first.split(" ", 2)[1]
            request = outgoing[transaction]
            if (transaction[2] and status.isdigit() and int(status) >= 200 and packet.get("source") == request["destination"]
                    and packet.get("destination") == request["source"]):
                replies[transaction] = status
        append(event)

    ai_uas_endpoints = set()
    for _, packet, sip_id, _ in packet_rows:
        if sip_id in ai_sip_ids and str(packet.get("startLine", "")).startswith("INVITE "):
            destination = str(packet.get("destination", ""))
            if destination:
                ai_uas_endpoints.add(destination)
    caller_endpoint = str(device.get("sourceAddress", ""))
    background_start = _time_key(str(started_at))[0] if started_at else (call_window[0] if call_window else None)
    background_end = _time_key(str(call_ended_at))[0] if call_ended_at else (call_window[1] if call_window else None)
    if (sip_log_dir is not None and background_start and background_end
            and background_end >= background_start):
        background_keys = _minute_keys(background_start, background_end)
        if background_keys:
            for filename, number, packet in _packets(sip_log_dir, warnings, background_keys):
                headers = packet.get("headers", {})
                if not isinstance(headers, dict):
                    continue
                cseq = _header(headers, "cseq").split()
                method = cseq[-1].upper() if cseq else ""
                if method not in {"OPTIONS", "NOTIFY"}:
                    continue
                sip_id = _header(headers, "call-id") or _header(headers, "i")
                if not sip_id:
                    continue
                stamp = _time_key(str(packet.get("time", "")))
                if stamp[0] == datetime.max.replace(tzinfo=timezone.utc):
                    continue
                if not (background_start <= stamp[0] <= background_end):
                    continue
                source = str(packet.get("source", ""))
                destination = str(packet.get("destination", ""))
                first = str(packet.get("startLine", ""))
                is_request = not first.startswith("SIP/2.0 ")
                if method == "OPTIONS":
                    if source not in ai_uas_endpoints and destination not in ai_uas_endpoints:
                        continue
                    kind = "heartbeat"
                    note = ("【全局心跳】FreeSWITCH 每 30 秒探测 AI UAS 的 SIP OPTIONS（非本通话信令）"
                            if is_request else
                            "【全局心跳】AI UAS 对网关心跳的 SIP 200 OK 响应（非本通话信令）")
                else:
                    if not caller_endpoint or caller_endpoint not in (source, destination):
                        continue
                    kind = "notify"
                    note = ("【全局通知】FreeSWITCH 每 60 秒发送的 MWI NOTIFY（非本通话信令）"
                            if is_request else
                            "【全局通知】MWI NOTIFY 的 SIP 200 OK 响应（非本通话信令）")
                packet_key = json.dumps([packet.get("time"), source, destination, first, headers], sort_keys=True)
                if packet_key in packet_keys:
                    continue
                if len(events) >= MAX_EVENTS:
                    warnings.add("事件达到 10000 条上限，链路不完整。")
                    break
                packet_keys.add(packet_key)
                record = {key: packet[key] for key in ("time", "source", "destination", "startLine") if key in packet}
                record["headers"] = {key: value for key, value in headers.items()
                                     if isinstance(key, str) and key.lower() in {"call-id", "cseq", "user-agent", "server", "contact", "via", "route", "record-route", "from", "to", "reason"}}
                kind_label = "全局心跳" if kind == "heartbeat" else "全局通知"
                background_event = {
                    "time": str(packet.get("time", "")), "source": "SIP 报文", "event": "SIP_MESSAGE",
                    "description": "其他支路 SIP（" + kind_label + "）：" + source + " → " + destination + "；" + first,
                    "level": "INFO", "logFile": filename, "line": number, "record": record,
                    "leg": LEG_OTHER, "direction": "OUT" if is_request else "IN",
                    "sourceAddress": source, "destinationAddress": destination,
                    "background": True, "backgroundKind": kind, "backgroundNote": note,
                }
                append(background_event)

    if not has_start:
        warnings.add("未找到本通电话的起始 INVITE，主被叫或支路关联可能缺失。")
    if not caller_sip_ids:
        warnings.add("尚未关联到来电侧 SIP Call-ID，不能把其他通话的设备或回包归入本通电话。")
    if not device["userAgent"]:
        warnings.add("原日志未记录来电设备 User-Agent，设备标识显示为未记录，不推测设备型号。")
    if sip_log_dir is not None and not packet_rows:
        warnings.add("这通电话没有可关联的 SIP 报文，可能发生于采集开启前、已超出保留范围，或使用了尚未采集的 TCP／加密信令；历史发包地址无法补推。")
    confirmed = bool(outgoing) and all(replies.get(key) == "200" for key in outgoing)
    if not outgoing:
        confirmation = "未记录来电侧 BYE 报文及回包，送达情况未确认"
    elif confirmed:
        confirmation = "已捕获来电侧 BYE 对应的 200 OK；话机实际状态仍需设备侧核对"
    elif any(key in replies for key in outgoing):
        confirmation = "已记录部分 BYE 响应（" + ", ".join(sorted(set(replies.values()))) + "），未全部确认成功"
    else:
        confirmation = "抓包范围内未发现来电侧 BYE 对应响应，不等于已证明对端未收到"
    events.sort(key=lambda event: (_time_key(event["time"]), event["logFile"], event["line"]))
    fs_logs.sort(key=lambda entry: (_time_key(entry["time"]), entry["logFile"], entry["line"]))
    duration_sec = None
    ended_at = released_channels.get(caller_channel)
    if started_at and ended_at:
        duration_sec = max(0, (_time_key(ended_at)[0] - _time_key(started_at)[0]).total_seconds())
    if termination == "未确认" and agent_hangup:
        termination_evidence = "记录了坐席挂断请求；最终结束方未确认"
    return {"callId": call_id, "callerNumber": caller, "calleeNumber": callee,
            "device": device, "channelIds": sorted(channels), "sipCallIds": sorted(sip_ids),
            "channelLegs": channel_legs,
            "summary": {"appByeSent": app_bye, "switchByeRequested": switch_bye,
                        "startedAt": started_at, "endedAt": ended_at, "durationSec": duration_sec,
                        "durationBasis": "来电接入至来电通道释放日志",
                        "terminationParty": termination, "terminationEvidence": termination_evidence,
                        "anomalies": anomalies[:100], "anomalyCount": len(anomalies),
                        "callerByeCaptured": bool(outgoing), "callerByeConfirmed": confirmed,
                        "callerByeAttempts": sum(item["count"] for item in outgoing.values()),
                        "callerByeDestinations": sorted({item["destination"] for item in outgoing.values()}),
                        "confirmation": confirmation},
            "warnings": sorted(warnings), "events": events,
            "fsLogs": fs_logs,
            "isTruncated": any("上限" in warning or "超长" in warning for warning in warnings)}
