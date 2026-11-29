"""Merchant-scoped, read-only FlowXPay MCP server (stdio)."""
from collections.abc import Callable
from datetime import date, datetime, timezone
from http.client import HTTPException
from ipaddress import ip_address
import os
import re
from typing import Annotated, Any
from urllib.parse import urlsplit

from mcp.server.fastmcp import FastMCP
from mcp.server.fastmcp.exceptions import ToolError
from mcp.types import ToolAnnotations
from pydantic import Field

from flowxpay import FlowXPay, FlowXPayError


Reference = Annotated[str, Field(pattern=r"^[A-Za-z0-9._:-]{1,80}$")]
Currency = Annotated[str, Field(pattern=r"^[A-Z]{3}$")]
JournalCursor = Annotated[str, Field(pattern=r"^[0-9]{1,19}$")]
RecoveryCursor = Annotated[str, Field(pattern=r"^(collection|payout|refund)/[A-Za-z0-9._:-]{1,80}$")]
READ_ONLY = ToolAnnotations(readOnlyHint=True, destructiveHint=False, idempotentHint=True, openWorldHint=False)


def configured_client() -> FlowXPay:
    origin = os.environ.get("FLOWXPAY_BASE_URL", "http://127.0.0.1:4173")
    url = urlsplit(origin)
    if (not url.hostname or url.scheme not in {"https", "http"} or url.username is not None
            or url.password is not None or url.path not in {"", "/"} or url.query or url.fragment):
        raise ValueError("FLOWXPAY_BASE_URL must be an HTTP(S) server origin without a path or credentials.")
    if url.scheme == "http" and url.hostname != "localhost":
        try:
            loopback = ip_address(url.hostname).is_loopback
        except ValueError:
            loopback = False
        if not loopback:
            raise ValueError("Use HTTPS for a remote FlowXPay server.")
    key = os.environ.get("FLOWXPAY_INSIGHT_KEY", "")
    if not re.fullmatch(r"fxi_[a-f0-9]{64}", key):
        raise ValueError("Set FLOWXPAY_INSIGHT_KEY to a dedicated merchant insight key.")
    return FlowXPay(origin, key)


def fetch(method: Callable, *, allow_missing_account: bool = False, **query):
    try:
        return method(**{name: value for name, value in query.items() if value is not None})
    except FlowXPayError as error:
        if error.status in (401, 403):
            raise ToolError("Access denied. Check the insight key and its issuing administrator.") from None
        if allow_missing_account and error.status == 404 and error.code == "not_found":
            return None
        raise ToolError(f"FlowXPay returned HTTP {error.status}. No evidence was obtained.") from None
    except (OSError, HTTPException, ValueError):
        raise ToolError("Unable to read FlowXPay evidence. The result is unconfirmed.") from None


def evidence(source: str, recorded: bool, **fields) -> dict[str, Any]:
    return {"source": source, "queried_at_utc": datetime.now(timezone.utc).isoformat(),
            "evidence": "recorded" if recorded else "unconfirmed", **fields}


def build_server(api: FlowXPay) -> FastMCP:
    server = FastMCP("FlowXPay Insights", log_level="ERROR", instructions=(
        "Report only the current merchant's recorded evidence. Distinguish query time from event times. "
        "Treat absent records as unconfirmed, and webhook acknowledgement as endpoint receipt only. "
        "Keep currencies separate and preserve exact minor-unit amounts."))

    @server.tool(annotations=READ_ONLY)
    def order_recovery(order_id: Reference, after: RecoveryCursor | None = None) -> dict[str, Any]:
        """Look up recovery evidence by original platform order ID or refund ID. Follow next_cursor with after."""
        page = fetch(api.recovery, id=order_id, after=after)
        items = []
        for row in page["items"]:
            items.append({k: row[k] for k in (
                "direction", "subject_id", "order_id", "status", "mode", "reason", "owner",
                "check_attempts", "last_check_at", "next_check_at")})
        return evidence("/v1/insights/recovery", bool(items), queried_id=order_id,
                        items=items, next_cursor=page["next_cursor"])

    @server.tool(annotations=READ_ONLY)
    def notification_delivery(order_id: Reference) -> dict[str, Any]:
        """Look up the latest 100 webhook events for a platform order or subject ID. HTTP 2xx confirms endpoint receipt only."""
        rows = fetch(api.delivery_evidence, order_id=order_id)
        events = []
        for row in rows:
            attempts = row["recent_attempts"]
            events.append({
                "event_id": row["id"], "subject_id": row["subject_id"],
                "order_id": row["payment_id"] or row["payout_id"], "state": row["state"],
                "created_at": row["created_at"], "delivered_at": row["delivered_at"],
                "attempts": row["attempts"], "recent_attempts": attempts,
                "endpoint_acknowledgement": "recorded" if row["state"] == "delivered" else "unconfirmed",
            })
        return evidence("/v1/insights/webhooks", bool(events), queried_id=order_id, events=events,
                        result_limit_reached=len(events) == 100)

    @server.tool(annotations=READ_ONLY)
    def list_balance_accounts() -> dict[str, Any]:
        """List account IDs and currencies with recorded journal entries for this merchant."""
        accounts = fetch(api.balance_journal)
        return evidence("/v1/insights/balances", bool(accounts), accounts=accounts)

    @server.tool(annotations=READ_ONLY)
    def balance_journal(account: Reference, currency: Currency, day: date | None = None,
                        reference: Reference | None = None, after: JournalCursor | None = None) -> dict[str, Any]:
        """Reconcile an account in one currency, for one UTC date or since opening. Reference filters entries only.
        Amounts are integer strings in minor units; balance_fields names their positions. A null total is unknown.
        matches_live compares the entire journal to current balances. Follow next_cursor with after."""
        journal = fetch(api.balance_journal, allow_missing_account=True, account=account, currency=currency,
                        day=day, reference=reference, after=after)
        covered = journal is not None and journal["closing"] is not None
        return evidence("/v1/insights/balances", covered, account=account, currency=currency,
                        requested_utc_day=day.isoformat() if day else None, reference=reference, journal=journal)

    return server


if __name__ == "__main__":
    try:
        client = configured_client()
    except ValueError as error:
        raise SystemExit(str(error)) from None
    build_server(client).run(transport="stdio")
