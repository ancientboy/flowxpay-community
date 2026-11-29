// Node.js 20+; server-side only. Pass an Ed25519 private KeyObject for signed writes.
import { createHash, randomBytes, sign } from "node:crypto";

export class FlowXPay {
  constructor(origin, token, signing) {
    this.origin = new URL(origin).origin;
    this.token = token;
    this.signing = signing;
  }

  async request(path, { query, body, key } = {}) {
    if (!path.startsWith("/v1/") || path.includes("..")) throw new Error("Expected a merchant API path");
    const url = new URL(path, this.origin);
    url.search = new URLSearchParams(query);
    const headers = { Authorization: "Bearer " + this.token };
    const method = body === undefined ? "GET" : "POST";
    const raw = JSON.stringify(body);
    if (method === "POST") {
      if (!key) throw new Error("Pass the original idempotency key");
      headers["Content-Type"] = "application/json";
      headers["Idempotency-Key"] = key;
      if (this.signing) {
        const { merchant, keyId, privateKey } = this.signing;
        const stamp = String(Math.floor(Date.now() / 1000));
        const nonce = randomBytes(24).toString("base64url");
        const digest = createHash("sha256").update(raw).digest("hex");
        const message = ["flowxpay-request-v1", "sandbox", merchant, keyId, method,
          url.pathname + url.search, "application/json", digest, key, stamp, nonce].join("\n");
        headers["FlowXPay-Key-ID"] = keyId;
        headers["FlowXPay-Request-Timestamp"] = stamp;
        headers["FlowXPay-Request-Nonce"] = nonce;
        headers["FlowXPay-Request-Signature"] = sign(null, Buffer.from(message), privateKey).toString("base64url");
      }
    }
    const response = await fetch(url, { headers, method, body: raw, redirect: "error", signal: AbortSignal.timeout(15000) });
    const result = await response.json();
    if (!response.ok) {
      const error = new Error(result.error?.message ?? "Request failed");
      error.status = response.status;
      error.code = result.error?.code;
      throw error;
    }
    return result;
  }

  balanceJournal(query = {}) { return this.request("/v1/insights/balances", { query }); }
  recovery(query = {}) { return this.request("/v1/insights/recovery", { query }); }
  deliveryEvidence(query = {}) { return this.request("/v1/insights/webhooks", { query }); }
  capabilities() { return this.request("/v1/capabilities"); }
  payment(id) { return this.request("/v1/payments/" + encodeURIComponent(id)); }
  createPayment(body, key) { return this.request("/v1/payments", { body, key }); }
  refund(id, body, key) { return this.request("/v1/payments/" + encodeURIComponent(id) + "/refunds", { body, key }); }
  createPayout(body, key) { return this.request("/v1/service/payouts", { body, key }); }
  payout(id) { return this.request("/v1/service/payouts/" + encodeURIComponent(id)); }
  submitSettlement(body) { return this.request("/v1/service/settlements", { body: { ...body, action: "submit" }, key: body.request_id }); }
  settlements(query) { return this.request("/v1/service/settlements", { query }); }
  webhooks(query) { return this.request("/v1/service/webhooks", { query }); }
  replayWebhook(id, key) { return this.request("/v1/service/webhooks/" + encodeURIComponent(id) + "/replay", { body: {}, key }); }
}
