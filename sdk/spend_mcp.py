"""External payer application tools for the FlowXPay Community sandbox (stdio)."""
from http.client import HTTPException
from ipaddress import ip_address
import base64
import hashlib
import secrets
import os
import re
from typing import Annotated, Any, Literal
from urllib.parse import urlsplit

from mcp.server.fastmcp import FastMCP
from mcp.server.fastmcp.exceptions import ToolError
from mcp.types import ToolAnnotations
from pydantic import Field

from flowxpay import FlowXPay, FlowXPayError

Ref = Annotated[str, Field(pattern=r"^[A-Za-z0-9._:-]{1,80}$")]
Read = ToolAnnotations(readOnlyHint=True, openWorldHint=False)
Write = ToolAnnotations(readOnlyHint=False, destructiveHint=False, idempotentHint=True, openWorldHint=False)


def configured_client():
    origin = os.environ.get("FLOWXPAY_BASE_URL", "http://127.0.0.1:4173")
    url = urlsplit(origin)
    if not url.hostname or url.username is not None or url.password is not None or url.path not in ("", "/") or url.query or url.fragment:
        raise ValueError("Supply only the sandbox origin.")
    try:
        local = url.hostname == "localhost" or ip_address(url.hostname).is_loopback
    except ValueError:
        local = False
    if url.scheme != "https" and not (local and url.scheme == "http"):
        raise ValueError("Use HTTPS for a remote sandbox.")
    key = os.environ.get("FLOWXPAY_SPEND_KEY", "")
    if key and not re.fullmatch(r"fxg_[0-9a-f]{64}", key):
        raise ValueError("Supply the external application's dedicated spending grant.")
    return FlowXPay(origin, key)


def build_server(client):
    server = FastMCP("FlowXPay Agent Payments", log_level="ERROR", instructions=(
        "Sandbox only. Preserve the original order reference, quote ID and idempotency key. "
        "Read the original intent after interruption. An unknown outcome retains its budget hold."))
    root = "/v1/agent-pay"

    if isinstance(client, FlowXPay) and not client.token:
        verifier = secrets.token_hex(32)
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()

        @server.tool(annotations=Read)
        def authorization_challenge() -> dict[str, str]:
            """Send this public challenge to the merchant product. Its signed-in user reviews the request there."""
            return {"code_challenge": challenge, "method": "S256"}

        @server.tool(annotations=Write)
        def connect_authorization(authorization_id: Ref) -> dict[str, str]:
            """After user approval, connect this process to the original authorization without exposing the grant."""
            exchanger = FlowXPay(client.origin.geturl(), verifier)
            try:
                grant = exchanger.request(f"{root}/authorizations/{authorization_id}/exchange",
                                          key=authorization_id, body={})
            except FlowXPayError as exc:
                raise ToolError(f"Authorization exchange: {exc.code}") from None
            client.token = grant["secret"]
            return {"grant_id": grant["grant_id"]}

    def call(path, **kwargs):
        try:
            return client.request(root + path, **kwargs)
        except FlowXPayError as exc:
            raise ToolError(f"FlowXPay HTTP {exc.status}: {exc.code}. Read the original intent before retrying.") from None
        except (OSError, HTTPException, ValueError):
            raise ToolError("Outcome unconfirmed. Preserve the original identifiers.") from None

    @server.tool(annotations=Read)
    def payment_capabilities() -> dict[str, Any]:
        """List authorized accounts, spending policy and verified sandbox offers."""
        return call("/capabilities")

    @server.tool(annotations=Write)
    def preview_payment(offer: Ref, request_key: Ref, rail: Literal["card", "stablecoin", ""] = "",
                        policy: Literal["lowest_fee", "priority"] = "lowest_fee",
                        expected_destination: str = "") -> dict[str, Any]:
        """Create a bounded quote. This step does not reserve or spend funds."""
        return call("/quotes", key=request_key, body=dict(offer=offer, rail=rail, policy=policy,
                                                         expected_destination=expected_destination))

    @server.tool(annotations=ToolAnnotations(readOnlyHint=False, destructiveHint=False, idempotentHint=True, openWorldHint=True))
    def submit_payment(quote_id: Ref, order_ref: Ref, request_key: Ref) -> dict[str, Any]:
        """Reserve sandbox funds and submit for approval or execution. Reuse all identifiers on retry."""
        return call("/intents", key=request_key, body=dict(quote_id=quote_id, order_ref=order_ref))

    @server.tool(annotations=Read)
    def payment_status(intent_id: Ref) -> dict[str, Any]:
        """Retrieve the original intent, attempts and verified receipt for this grant."""
        return call("/intents/" + intent_id)

    return server


if __name__ == "__main__":
    try:
        service = build_server(configured_client())
    except ValueError as error:
        raise SystemExit(str(error)) from None
    service.run(transport="stdio")
