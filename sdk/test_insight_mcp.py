"""Error-handling regression tests. Run with python -m unittest discover -s sdk."""
import unittest
from unittest.mock import Mock

from flowxpay import FlowXPayError
from insight_mcp import ToolError, fetch


class InsightErrors(unittest.TestCase):
    def test_missing_account(self):
        api = Mock(side_effect=FlowXPayError(404, {"code": "not_found"}))
        self.assertIsNone(fetch(api, allow_missing_account=True))
        with self.assertRaisesRegex(ToolError, "HTTP 404"):
            fetch(api)

    def test_incorrect_service_endpoint(self):
        api = Mock(side_effect=FlowXPayError(404, {"code": "unknown_route"}))
        with self.assertRaisesRegex(ToolError, "HTTP 404"):
            fetch(api, allow_missing_account=True)

    def test_failed_upstream_is_not_an_empty_result(self):
        api = Mock(side_effect=FlowXPayError(503, {}))
        with self.assertRaisesRegex(ToolError, "HTTP 503"):
            fetch(api)
