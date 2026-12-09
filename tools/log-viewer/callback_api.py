# SPDX-License-Identifier: Apache-2.0
"""Read callback tasks through the application's existing scoped REST API."""

import json
import os
from pathlib import Path
import uuid
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class CallbackUnavailable(Exception):
    pass


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def callback_tasks(call_id: str) -> dict:
    call_id = str(uuid.UUID(call_id))
    base = os.environ.get("LOG_VIEWER_CALLBACK_API_BASE", "").rstrip("/")
    key_file = os.environ.get("LOG_VIEWER_CALLBACK_API_KEY_FILE", "")
    address = urlsplit(base)
    if address.scheme not in ("http", "https") or not address.netloc or address.username or address.query or address.fragment or not key_file:
        raise CallbackUnavailable("回访查询尚未配置，请配置日志服务的业务 API 地址和只读 API 密钥。")
    try:
        secret = Path(key_file).read_text(encoding="utf-8").strip()
        if not secret or "\n" in secret or "\r" in secret:
            raise ValueError("invalid key file")
        query = urlencode({"callId": call_id, "limit": 100, "offset": 0})
        request = Request(base + "/callbacks?" + query, headers={"Authorization": "Bearer " + secret, "Accept": "application/json"})
        with build_opener(NoRedirect()).open(request, timeout=10) as response:
            payload = response.read(4 * 1024 * 1024 + 1)
        if len(payload) > 4 * 1024 * 1024:
            raise ValueError("response too large")
        result = json.loads(payload)
        if not isinstance(result, dict) or not isinstance(result.get("items"), list):
            raise ValueError("invalid callback response")
        if any(not isinstance(task, dict) or task.get("callId") != call_id for task in result["items"]):
            raise ValueError("unexpected callback identity")
        return {"items": result["items"], "hasMore": result.get("total", len(result["items"])) > len(result["items"])}
    except HTTPError as error:
        if error.code in (401, 403):
            raise CallbackUnavailable("回访查询凭证无效或权限不足，请检查日志服务的只读 API 密钥。") from None
        raise CallbackUnavailable("业务服务暂时无法查询回访任务，请稍后重试。") from None
    except (OSError, URLError, ValueError, TypeError):
        raise CallbackUnavailable("无法读取回访任务，请检查业务服务连接和只读 API 密钥配置。") from None
