#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Send one SMS through the provider protocol in the supplied runbook.

Only the Python standard library is used. Credentials and message text come
from the environment; neither is written to stdout, a state file, or the
journal by this program.
"""
import base64
import hashlib
import hmac
import json
import os
import secrets
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("SMS_API_BASE", "https://sms.dakabg.com").rstrip("/")
API_KEY = os.environ.get("SMS_API_KEY", "").strip()
API_SECRET = os.environ.get("SMS_API_SECRET", "").strip()
PHONE = os.environ.get("SMS_PHONE", "").strip()
CONTENT = os.environ.get("SMS_CONTENT", "").strip()
VERSION = "1.0.3"


def fail(message: str) -> None:
    print("sms: " + message, file=sys.stderr)
    raise SystemExit(1)


def post(endpoint: str, body: str) -> str:
    data = body.encode("utf-8")
    request = urllib.request.Request(
        endpoint,
        data=data,
        method="POST",
        headers={"Content-Type": "text/plain; charset=UTF-8"},
    )
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            if response.status != 200:
                fail("gateway HTTP status %d" % response.status)
            payload = response.read(1024 * 1024 + 1)
            if len(payload) > 1024 * 1024:
                fail("gateway response exceeds 1 MiB")
            return payload.decode("utf-8", "replace")
    except urllib.error.HTTPError as error:
        fail("gateway HTTP status %d" % error.code)
    except (urllib.error.URLError, TimeoutError) as error:
        fail("gateway request failed: " + type(error).__name__)
    return ""


def retcode(payload: str) -> dict:
    try:
        parsed = json.loads(payload)
    except Exception:
        fail("gateway response is not JSON")
    if not isinstance(parsed, dict):
        fail("gateway response is not a JSON object")
    code = parsed.get("retcode")
    if isinstance(code, bool) or not isinstance(code, int) or code != 0:
        fail("gateway rejected the request")
    return parsed


def main() -> None:
    if not API_KEY or not API_SECRET or not CONTENT:
        fail("SMS_API_KEY, SMS_API_SECRET and SMS_CONTENT are required")
    if not PHONE or len(PHONE) != 11 or not PHONE.isdigit() or PHONE[0] != "1":
        fail("SMS_PHONE must be one 11-digit mainland mobile number")

    nonce = "".join(secrets.choice("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") for _ in range(10))
    stamp = str(int(time.time() * 1000))
    signing = "apikey=%s&path=/api/token&random_str=%s&time=%s" % (API_KEY, nonce, stamp)
    signature = base64.b64encode(hmac.new(API_SECRET.encode(), signing.encode(), hashlib.sha256).digest()).decode()
    token_body = json.dumps(
        {"apikey": API_KEY, "random_str": nonce, "time": int(stamp), "signature": signature},
        ensure_ascii=False,
    )
    token_response = retcode(post(BASE + "/api/token?version=" + VERSION, token_body))
    token = token_response.get("token")
    if not isinstance(token, str) or not token.strip():
        fail("token response has no usable token")

    endpoint = BASE + "/api/sms/send?token=" + urllib.parse.quote(token, safe="") + "&version=" + VERSION
    sms_body = json.dumps({"content": CONTENT, "recipients": [PHONE]}, ensure_ascii=False)
    retcode(post(endpoint, sms_body))
    print("sms: accepted; handset delivery is not verified")


if __name__ == "__main__":
    main()
