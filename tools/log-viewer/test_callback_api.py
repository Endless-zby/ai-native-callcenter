# SPDX-License-Identifier: Apache-2.0
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

from callback_api import CallbackUnavailable, NoRedirect, callback_tasks


class CallbackAPITest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        key_file = Path(directory.name) / "key"
        key_file.write_text("test-secret", encoding="utf-8")
        self.call_id = "3def1cfe-52a7-4051-83a3-b7b372eed6e0"
        self.env = patch.dict(os.environ, {"LOG_VIEWER_CALLBACK_API_BASE": "http://127.0.0.1:8080/api/v1", "LOG_VIEWER_CALLBACK_API_KEY_FILE": str(key_file)})
        self.env.start()
        self.addCleanup(self.env.stop)

    def test_reads_current_tasks_via_scoped_api(self):
        task = {"id": "task-id", "callId": self.call_id, "status": "CLAIMED", "message": "请回电", "handledByName": "Agent"}
        with patch("callback_api.build_opener") as opener:
            opener.return_value.open.return_value.__enter__.return_value = io.BytesIO(json.dumps({"items": [task], "total": 3}).encode())
            result = callback_tasks(self.call_id)
            request = opener.return_value.open.call_args.args[0]
            self.assertEqual(request.get_method(), "GET")
            self.assertIn("callId=" + self.call_id, request.full_url)
            self.assertEqual(request.get_header("Authorization"), "Bearer test-secret")
        self.assertEqual(result, {"items": [task], "hasMore": True})

    def test_invalid_identity_cannot_make_api_request(self):
        with patch("callback_api.build_opener") as opener:
            with self.assertRaises(ValueError):
                callback_tasks("../other")
            opener.assert_not_called()

    def test_rejects_tasks_from_another_call(self):
        with patch("callback_api.build_opener") as opener:
            opener.return_value.open.return_value.__enter__.return_value = io.BytesIO(json.dumps({"items": [{"callId": "other"}]}).encode())
            with self.assertRaises(CallbackUnavailable):
                callback_tasks(self.call_id)

    def test_api_errors_do_not_expose_credentials_or_response(self):
        with patch("callback_api.build_opener") as opener:
            opener.return_value.open.side_effect = HTTPError("http://example", 403, "test-secret", {}, None)
            with self.assertRaises(CallbackUnavailable) as error:
                callback_tasks(self.call_id)
            self.assertNotIn("test-secret", str(error.exception))

    def test_no_configuration_and_redirects(self):
        with patch.dict(os.environ, {"LOG_VIEWER_CALLBACK_API_BASE": ""}):
            with self.assertRaises(CallbackUnavailable):
                callback_tasks(self.call_id)
        self.assertIsNone(NoRedirect().redirect_request(None, None, 302, "", {}, "http://other"))


if __name__ == "__main__":
    unittest.main()
