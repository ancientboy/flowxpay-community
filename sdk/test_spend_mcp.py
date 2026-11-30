"""Contract regressions for external payer tools."""
import unittest
from unittest.mock import Mock

from spend_mcp import build_server


class SpendTools(unittest.IsolatedAsyncioTestCase):
    async def test_external_clients_receive_structured_output(self):
        client = Mock()
        client.request.return_value = {"environment": "sandbox", "accounts": []}
        server = build_server(client)
        tools = {tool.name: tool for tool in await server.list_tools()}
        self.assertEqual(set(tools), {"payment_capabilities", "preview_payment",
                                     "submit_payment", "payment_status"})
        for tool in tools.values():
            self.assertEqual(tool.outputSchema["type"], "object")
        _, result = await server.call_tool("payment_capabilities", {})
        self.assertEqual(result, client.request.return_value)
        client.request.assert_called_once_with("/v1/agent-pay/capabilities")

    async def test_submit_passes_original_identifiers(self):
        client = Mock()
        client.request.return_value = {"id": "first", "state": "unknown"}
        server = build_server(client)
        _, result = await server.call_tool("submit_payment", {
            "quote_id": "q1", "order_ref": "purchase1", "request_key": "k1"})
        self.assertEqual(result["state"], "unknown")
        client.request.assert_called_once_with("/v1/agent-pay/intents", key="k1",
                                              body={"quote_id": "q1", "order_ref": "purchase1"})
