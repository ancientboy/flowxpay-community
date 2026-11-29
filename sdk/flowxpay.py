"""FlowXPay Community server SDK. Optional Ed25519 signer takes bytes and returns signature bytes."""
import base64
import hashlib
import http.client
import json
import secrets
import time
from urllib.parse import quote, urlencode, urlsplit


class FlowXPayError(Exception):
    def __init__(self, status, detail):
        super().__init__(detail.get("message", "Request failed"))
        self.status = status
        self.code = detail.get("code")


class FlowXPay:
    def __init__(self, origin, token, signing=None):
        self.origin = urlsplit(origin)
        if self.origin.scheme not in ("http", "https") or not self.origin.hostname:
            raise ValueError("Expected an HTTP(S) server origin")
        self.token = token
        self.signing = signing  # (merchant ID, key ID, private_key.sign)

    def request(self, path, *, query=None, body=None, key=None):
        if not path.startswith("/v1/") or ".." in path:
            raise ValueError("Expected a merchant API path")
        target = path + ("?" + urlencode(query) if query else "")
        headers = {"Authorization": "Bearer " + self.token}
        method, raw = "GET", None
        if body is not None:
            if not key:
                raise ValueError("Pass the original idempotency key")
            method = "POST"
            raw = json.dumps(body, separators=(",", ":"), ensure_ascii=False).encode()
            headers.update({"Content-Type": "application/json", "Idempotency-Key": key})
            if self.signing:
                merchant, key_id, sign = self.signing
                stamp, nonce = str(int(time.time())), secrets.token_urlsafe(24)
                message = "\n".join(("flowxpay-request-v1", "sandbox", merchant, key_id, method,
                                     target, "application/json", hashlib.sha256(raw).hexdigest(), key, stamp, nonce))
                signature = base64.urlsafe_b64encode(sign(message.encode())).rstrip(b"=").decode()
                headers.update({"FlowXPay-Key-ID": key_id, "FlowXPay-Request-Timestamp": stamp,
                                "FlowXPay-Request-Nonce": nonce, "FlowXPay-Request-Signature": signature})
        transport = http.client.HTTPSConnection if self.origin.scheme == "https" else http.client.HTTPConnection
        connection = transport(self.origin.hostname, self.origin.port, timeout=15)
        try:
            connection.request(method, target, body=raw, headers=headers)
            response = connection.getresponse()
            result = json.loads(response.read())
            if not 200 <= response.status < 300:
                raise FlowXPayError(response.status, result.get("error", {}))
            return result
        finally:
            connection.close()

    def balance_journal(self, **query):
        return self.request("/v1/insights/balances", query=query)

    def recovery(self, **query):
        return self.request("/v1/insights/recovery", query=query)

    def delivery_evidence(self, **query):
        return self.request("/v1/insights/webhooks", query=query)

    def capabilities(self):
        return self.request("/v1/capabilities")

    def payment(self, order_id):
        return self.request("/v1/payments/" + quote(order_id, safe=""))

    def create_payment(self, body, key):
        return self.request("/v1/payments", body=body, key=key)

    def refund(self, order_id, body, key):
        return self.request("/v1/payments/" + quote(order_id, safe="") + "/refunds", body=body, key=key)

    def create_payout(self, body, key):
        return self.request("/v1/service/payouts", body=body, key=key)

    def payout(self, order_id):
        return self.request("/v1/service/payouts/" + quote(order_id, safe=""))

    def submit_settlement(self, body):
        return self.request("/v1/service/settlements", body={**body, "action": "submit"}, key=body["request_id"])

    def settlements(self, **query):
        return self.request("/v1/service/settlements", query=query)

    def webhooks(self, **query):
        return self.request("/v1/service/webhooks", query=query)

    def replay_webhook(self, event_id, key):
        return self.request("/v1/service/webhooks/" + quote(event_id, safe="") + "/replay", body={}, key=key)
