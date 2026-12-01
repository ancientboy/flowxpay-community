import contract from "./merchant-openapi.json";

export const merchantContract = contract;
export type Text = readonly [en: string, zh: string];
const paymentID = "ININDEMO123456789";
const refundID = "RFINDEMO123456789";
const payment = {
  id: paymentID, merchant_reference: "DEMO-IN-001", market: "IN", currency: "INR", method: "gateway",
  amount_minor: 24900, status: "requires_action", checkout_url: "/sandbox/checkout/EXAMPLE",
  next_action: { type: "redirect", url: "/sandbox/checkout/EXAMPLE/pay" },
  created_at: "2026-01-01T12:00:00Z", expires_at: "2026-01-01T12:15:00Z",
};
const refund = {
  id: refundID, payment_id: paymentID, currency: "INR", amount_minor: 1000,
  status: "pending_confirmation", created_at: "2026-01-01T12:30:00Z", updated_at: "2026-01-01T12:30:00Z",
};
export const eventSample = {
  id: "evt_demo_succeeded", type: "payment.succeeded", payment_id: paymentID, status: "succeeded",
  currency: "INR", amount_minor: 24900, occurred_at: "2026-01-01T12:10:00Z",
};
export const json = (value: unknown) => JSON.stringify(value, null, 2);

type Endpoint = {
  id: string; title: Text; note: Text; method: "get" | "post"; path: keyof typeof contract.paths;
  uri: string; output: unknown; body?: object; idempotency?: string;
};
const spendOffer = { id: "report", payee: "reports.example", amount_usd_minor: 1200,
  card_merchant: "sandbox-mid-reports", wallet_destination: "sandbox:usdc:reports" };
const spendRoute = { account_id: "fund_example", provider: "lithic_sandbox", rail: "card", fee_usd_minor: 0, priority: 4 };
const spendQuote = {
  id: "quote_example", offer: spendOffer.id, payee: spendOffer.payee, destination: spendOffer.card_merchant,
  rail: "card", policy: "lowest_fee", amount_usd_minor: 1200, fee_usd_minor: 0, total_usd_minor: 1200,
  approval_required: true, candidates: [spendRoute], expires_at: "2026-01-01T12:10:00Z",
  budget_currency: "USD", sandbox_usdc_atomic: null, network: null, asset: null,
};
const spendIntent = {
  id: "spend_example", order_ref: "report-101", grant_id: "grant_example", quote_id: spendQuote.id,
  state: "awaiting_approval", account_id: spendRoute.account_id, total_usd_minor: 1200, amount_usd_minor: 1200,
  fee_usd_minor: 0, selection_policy: spendQuote.policy, offer: spendOffer.id, payee: spendOffer.payee,
  destination: spendQuote.destination, rail: "card", created_at: "2026-01-01T12:01:00Z", updated_at: "2026-01-01T12:01:00Z",
  approved_by: null, receipt: null, refund_receipt: null, refunded_by: null, reason: "", attempts: [],
  provider_phase: null, settlement_evidence: null,
};
export const endpoints: Endpoint[] = [
  { id: "capabilities", title: ["List capabilities", "查询可用支付能力"],
    note: ["Read the enabled market, currency and method combinations for your merchant and sites.",
      "查询当前商户及站点可用的市场、币种和支付方式组合。"],
    method: "get", path: "/capabilities", uri: "/capabilities", output: {
      environment: "sandbox", capability_version: "sandbox-collections-v1",
      merchant: { id: "M10028", name: "Demo Merchant" },
      payments: [{ market: "IN", currency: "INR", method: "gateway" }],
      sites: [{ id: "DEMO-SITE", name: "Demo Site", default: true, accounts: [], payments: [{ market: "IN", currency: "INR", method: "gateway" }] }],
    } },
  { id: "create-payment", title: ["Create a payment", "创建代收订单"],
    note: ["Use a capability from the previous call. If the status is requires_action, open checkout_url on the sandbox web origin or follow next_action. A checkout return does not confirm payment.",
      "使用能力查询返回的组合。状态为 requires_action 时，打开沙盒网页域名下的 checkout_url，或按 next_action 操作。收银台跳回后应通过查单或已验签通知确认支付结果。"],
    method: "post", path: "/payments", uri: "/payments", idempotency: "DEMO-PAYMENT-001",
    body: contract.paths["/payments"].post.requestBody.content["application/json"].examples.indiaGateway.value,
    output: { ...payment, merchant_reference: "IN-DEMO-01" } },
  { id: "list-payments", title: ["List or look up payments", "列出或按商户单号查找代收"],
    note: ["After a timeout, query the original merchant_reference. To retry creation, keep the original payload and idempotency key.",
      "超时后先查询原 merchant_reference。需要重试创建时，保留原请求内容和原幂等键。"],
    method: "get", path: "/payments", uri: "/payments?merchant_reference=DEMO-IN-001", output: { data: [payment] } },
  { id: "get-payment", title: ["Get a payment", "查询代收订单详情"],
    note: ["Use the FlowXPay order ID. Treat pending_confirmation as unresolved. Only succeeded confirms payment.",
      "使用 FlowXPay 订单号。pending_confirmation 表示结果待确认，succeeded 表示付款成功。"],
    method: "get", path: "/payments/{id}", uri: "/payments/" + paymentID, output: payment },
  { id: "create-refund", title: ["Create a refund", "发起退款"],
    note: ["Refund a succeeded payment using a separate idempotency key. Use the refund ID to check its final status.",
      "仅已支付成功的订单可退款。退款使用独立幂等键，并用返回的退款 ID 查询最终状态。"],
    method: "post", path: "/payments/{id}/refunds", uri: "/payments/" + paymentID + "/refunds",
    idempotency: "DEMO-REFUND-001", body: { amount_minor: 1000 }, output: refund },
  { id: "list-refunds", title: ["List refunds for a payment", "列出原单的退款"],
    note: ["Each refund has its own amount and status.", "每笔退款分别记录金额和状态。"],
    method: "get", path: "/payments/{id}/refunds", uri: "/payments/" + paymentID + "/refunds", output: { data: [refund] } },
  { id: "get-refund", title: ["Get a refund", "查询退款详情"],
    note: ["Check for succeeded, failed or pending_confirmation.", "通过 succeeded、failed 或 pending_confirmation 判断退款进度。"],
    method: "get", path: "/refunds/{id}", uri: "/refunds/" + refundID, output: refund },
  { id: "exceptions", title: ["List collection exceptions", "查询代收异常"],
    note: ["Review unresolved confirmations, conflicting updates and failed Webhook deliveries.",
      "查看待确认订单、状态冲突和 Webhook 投递失败。"],
    method: "get", path: "/collection-exceptions", uri: "/collection-exceptions", output: {
      data: [{ kind: "payment_confirmation_pending", payment_id: paymentID, subject_id: paymentID, at: "2026-01-01T12:05:00Z" }],
    } },
  { id:"user-bill", title:["Read a product user's statement","查询产品用户账单"],
    note:["Use the product application key and the user reference from your authenticated session. Amounts are USD cents. Use the same snapshot and next_before as before when paging.","使用产品应用密钥。从产品登录会话取得用户编号。金额单位为美元美分；翻页时保留 snapshot，并把 next_before 传作 before。"],
    method:"get",path:"/agent-pay/billing",uri:"/agent-pay/billing?user_ref=customer-17&period=2026-01",output:{period:"2026-01",currency:"USD",snapshot:"0",summary:{purchase_count:0,refund_count:0,purchase_minor:0,fee_minor:0,refund_minor:0,net_minor:0,closing_hold_minor:0,possible_undated_purchases:0},entries:[]}},
  { id:"user-bill-order",title:["View a billed purchase","查看账单原单"],note:["Replace the intent ID with a statement entry’s intent_id. The order reflects its current status.","使用明细中的 intent_id 查询原单。原单显示当前状态。"],
    method:"get",path:"/agent-pay/billing/orders/{id}",uri:"/agent-pay/billing/orders/spend_example?user_ref=customer-17",output:{id:"spend_example",order_ref:"report-101",app_id:"app_example",app_name:"Reports",user_ref:"customer-17",state:"refunded",rail:"card",payee:"reports.example",account_id:"fund_example",total_minor:1205,purchase_minor:1200,fee_minor:5,receipt:"sale_example",refund_receipt:"return_example",reason:"",created_at:"2026-01-01T12:01:00Z",updated_at:"2026-02-02T00:02:00Z"}},
  { id: "spend-capabilities", title: ["Discover Agent spending permissions", "查询 Agent 消费权限"],
    note: ["Use the spending grant issued in Agent payments. Inspect authorized accounts, offers and remaining budget before quoting.",
      "使用商户在 Agent 支付页签发的消费授权。先核对可用付款账户、商品和剩余预算，再报价。"],
    method: "get", path: "/agent-pay/capabilities", uri: "/agent-pay/capabilities", output: {
      environment: "sandbox", currency: "USD", offers: [spendOffer], monthly_remaining_usd_minor: 4000,
      accounts: [{ account_id: spendRoute.account_id, provider: spendRoute.provider, available_usd_minor: 2000 }],
      authorization: { id: spendIntent.grant_id, merchant_id: "M10028", accounts: [spendRoute.account_id],
        payees: [spendOffer.payee], per_order: 2000, monthly: 4000, approval_above: 1000, can_pay: true },
    } },
  { id: "spend-quote", title: ["Quote an Agent purchase", "获取 Agent 消费报价"],
    note: ["Use an offer from capabilities. Review destination, fee-inclusive total, route and approval requirement. The quote expires in ten minutes.",
      "选择权限接口返回的商品。核对收款目标、含费金额、候选通道及是否需要审批。报价十分钟有效。"],
    method: "post", path: "/agent-pay/quotes", uri: "/agent-pay/quotes", idempotency: "report-101-quote",
    body: { offer: spendOffer.id, rail: "card", policy: "lowest_fee", expected_destination: spendOffer.card_merchant }, output: spendQuote },
  { id: "spend-submit", title: ["Submit an Agent purchase", "提交 Agent 消费"],
    note: ["Replace quote_example with the returned quote ID. Use a separate submission key and persist the order reference. A 201 acknowledges the request.",
      "把 quote_example 替换为上一步返回的报价 ID。提交时使用独立幂等键并保存业务单号。201 表示已受理，支付结果见 state。"],
    method: "post", path: "/agent-pay/intents", uri: "/agent-pay/intents", idempotency: "report-101-submit",
    body: { quote_id: spendQuote.id, order_ref: spendIntent.order_ref }, output: spendIntent },
  { id: "spend-status", title: ["Check an Agent purchase", "查询 Agent 消费结果"],
    note: ["Use the intent ID returned at submission. For awaiting_approval, ask a merchant admin to review. For unknown, keep checking the original intent.",
      "使用提交时返回的消费 ID。awaiting_approval 需商户管理员审批，unknown 请继续查原单。"],
    method: "get", path: "/agent-pay/intents/{id}", uri: "/agent-pay/intents/" + spendIntent.id, output: spendIntent },
  { id: "service-payout", title: ["Create a payout draft", "创建代付草稿"], note: ["Requires a payout grant. A workspace reviewer approves separately.", "需代付授权，草稿由工作台另行审核。"], method: "post", path: "/service/payouts", uri: "/service/payouts", idempotency: "demo-payout-1", body: {merchant_reference:"demo-pay-1", account_id:"default_M10028_mock_pix",recipient_id:"EXAMPLE",currency:"BRL",amount_minor:100},output:{id:"EXAMPLE",status:"draft"} },
  { id: "service-payouts", title:["Find payout drafts","查找代付订单"],note:["Filter by exact reference.","按原单号精确匹配。"],method:"get",path:"/service/payouts",uri:"/service/payouts?reference=demo-pay-1",output:[] },
  { id: "service-get-payout",title:["Read a payout","查询代付详情"],note:["Read the original platform order.","读取原平台订单。"],method:"get",path:"/service/payouts/{id}",uri:"/service/payouts/EXAMPLE",output:{id:"EXAMPLE",status:"draft"} },
  { id: "service-settlement", title:["Submit a settlement request","提交结算申请"],note:["The request ID and idempotency key must match.","申请 UUID 须与幂等键一致。"],method:"post",path:"/service/settlements",uri:"/service/settlements",idempotency:"88888888-0000-4000-8000-000000000101", body:{action:"submit",request_id:"88888888-0000-4000-8000-000000000101",account_id:"default_M10028_mock_card",currency:"USD",source_minor:"100",destination_currency:"USD",network:"testnet",recipient:"demo-receiver"},output:{result:"EXAMPLE"} },
  { id:"service-settlements", title:["Read settlement requests","查询结算申请"],note:["Use request_id to find the original submission.","使用 request_id 查回原申请。"],method:"get",path:"/service/settlements",uri:"/service/settlements",output:[] },
  { id:"insight-balances",title:["Reconcile a balance","余额流水复算"],note:["Use a dedicated read-only merchant insight key.","使用商户管理员签发的专用只读查询密钥。"],method:"get",path:"/insights/balances",uri:"/insights/balances",output:[{account_id:"demo_account",currency:"USD"}] },
  { id:"insight-recovery",title:["Investigate stopped checks","查找停止补查的订单"],note:["Use a dedicated read-only merchant insight key.","使用商户管理员签发的专用只读查询密钥。"],method:"get",path:"/insights/recovery",uri:"/insights/recovery?mode=manual",output:{items:[],next_cursor:null} },
  { id:"insight-deliveries",title:["Inspect notification evidence","只读查询通知记录"],note:["Use a dedicated read-only merchant insight key.","使用商户管理员签发的专用只读查询密钥。"],method:"get",path:"/insights/webhooks",uri:"/insights/webhooks?order_id=example",output:[] },
  { id:"service-notices",title:["List webhook deliveries","查询通知投递"],note:["Filter by event ID or delivery state.","可按事件 ID 或投递状态筛选。"],method:"get",path:"/service/webhooks",uri:"/service/webhooks?state=failed",output:[] },
  { id:"service-replay",title:["Replay a failed webhook","重投失败通知"],note:["Replay the original event after fixing its receiver.","修复接收端后重投原事件。"],method:"post",path:"/service/webhooks/{id}/replay",uri:"/service/webhooks/EXAMPLE/replay",body:{},idempotency:"demo-replay-1",output:{event_id:"EXAMPLE",state:"pending"} },
];

export const languages = ["cURL", "Node.js", "Python"] as const;
export type SampleLanguage = typeof languages[number];

export function requestExample(endpoint: Endpoint, language: SampleLanguage) {
  const uri = "/v1" + endpoint.uri;
  let credential = "FLOWXPAY_API_KEY";
  if (endpoint.path.startsWith("/insights/")) credential = "FLOWXPAY_INSIGHT_KEY";
  if (endpoint.path.startsWith("/agent-pay/")) credential = "FLOWXPAY_SPEND_KEY";
  if (endpoint.path.startsWith("/agent-pay/billing")) credential = "FLOWXPAY_APP_KEY";
  const body = endpoint.body && JSON.stringify(endpoint.body);
  if (language === "cURL") {
    const lines = ['curl -sS -i "${FLOWXPAY_BASE_URL}' + uri + '"', '  -H "Authorization: Bearer ${' + credential + '}"'];
    if (body) lines.push("  -H 'Content-Type: application/json'",
      `  -H 'Idempotency-Key: ${endpoint.idempotency}'`, `  --data '${body}'`);
    return lines.join(" \\" + "\n");
  }
  if (language === "Node.js") {
    return [
      'const base = process.env.FLOWXPAY_BASE_URL;', 'const key = process.env.' + credential + ';',
      `const response = await fetch(base + "${uri}", {`,
      `  method: "${endpoint.method.toUpperCase()}",`, '  headers: { Authorization: `Bearer ${key}`,',
      ...(body ? ['    "Content-Type": "application/json",', `    "Idempotency-Key": "${endpoint.idempotency}",`] : []),
      '  },', ...(body ? [`  body: JSON.stringify(${body}),`] : []),
      '});', 'console.log(response.status, await response.json());',
    ].join("\n");
  }
  return [
    'import json, os', 'from urllib.request import Request, urlopen', 'from urllib.error import HTTPError', '',
    'base = os.environ["FLOWXPAY_BASE_URL"]', 'key = os.environ["' + credential + '"]',
    'headers = {"Authorization": f"Bearer {key}"}',
    ...(body ? [`headers.update({"Content-Type": "application/json", "Idempotency-Key": "${endpoint.idempotency}"})`] : []),
    `request = Request(base + "${uri}", headers=headers${body ? `, data=json.dumps(${body}).encode("utf-8")` : ""})`,
    'try:', '    with urlopen(request, timeout=10) as response:', '        print(response.status, json.load(response))',
    'except HTTPError as error:', '    print(error.code, json.load(error))',
  ].join("\n");
}

export const webhookPython = String.raw`import hashlib, hmac, json, time

def verify_webhook(raw_body, headers, merchant_id, signing_key):
    # Retrieve exactly one value for each header before calling this function.
    timestamp = headers["FlowXPay-Timestamp"]
    signature = headers["FlowXPay-Signature"]
    if not timestamp.isascii() or not timestamp.isdecimal():
        raise ValueError("Invalid timestamp")
    seconds = int(timestamp)
    if str(seconds) != timestamp or abs(int(time.time()) - seconds) > 300:
        raise ValueError("Expired or invalid timestamp")
    prefix = f"v1\n{timestamp}\n{merchant_id}\n".encode("utf-8")
    expected = hmac.new(signing_key, prefix + raw_body, hashlib.sha256).digest()
    if len(signature) != 64 or not hmac.compare_digest(expected, bytes.fromhex(signature)):
        raise ValueError("Bad signature")
    event = json.loads(raw_body)
    if event["id"] != headers["FlowXPay-Event-ID"]:
        raise ValueError("Event ID mismatch")
    return event

# Store the event ID and apply the verified update atomically before returning 2xx.`;

export const errors: Record<string, { note: Text; code: string; message: string }> = {
  "400": { note: ["Check missing or invalid parameters and headers.", "检查必填字段、参数值和请求头。"],
    code: "invalid_idempotency_key", message: "Supply one valid Idempotency-Key." },
  "401": { note: ["Check the API key and environment.", "检查 API 密钥及所用环境。"],
    code: "unauthorized", message: "A valid sandbox API key is required." },
  "403": {note:["Check the key’s service grant and active operator.","核对密钥授权范围与绑定的操作员。"],code:"service_scope_required",message:"A scoped platform-issued API key is required."},
  "422": {note:["Check the payout account, amount and recipient.","核对代付账户、金额和收款人。"],code:"ineligible_payout",message:"The payout account is ineligible."},
  "404": { note: ["Check the order ID, site or assigned payment capability.", "检查订单号、站点及可用支付能力。"],
    code: "payment_not_found", message: "Payment not found." },
  "409": { note: ["Check conflicting references, idempotency input or refundable balance.", "核对冲突的单号、幂等请求内容或可退金额。"],
    code: "idempotency_conflict", message: "The key is already assigned to a different request." },
  "415": { note: ["Use Content-Type: application/json.", "使用 Content-Type: application/json。"],
    code: "invalid_content_type", message: "Send application/json." },
  "429": { note: ["Honor Retry-After. Retry with the same key and payload.", "按 Retry-After 等待，重试沿用原幂等键与请求内容。"],
    code: "channel_rate_limited", message: "Retry with the original Idempotency-Key." },
  "503": { note: ["Look up an uncertain order before retrying with the original key.", "结果不确定时先查原单，重试时保留原幂等键。"],
    code: "database_unavailable", message: "Sandbox key authentication is unavailable." },
};

export const signedRequestNode = String.raw`import { createHash, randomBytes, sign } from "node:crypto";
import { readFileSync } from "node:fs";

const method = "POST";
const target = "/v1/payments";
const contentType = "application/json";
const body = JSON.stringify({
  merchant_reference: "SIGNED-ORDER-001", market: "US",
  currency: "USD", method: "card", amount_minor: 4900
});
const idempotencyKey = "SIGNED-ORDER-001"; // Keep this value on retries.
const timestamp = String(Math.floor(Date.now() / 1000));
const nonce = randomBytes(24).toString("base64url"); // Generate again on each retry.
const merchantId = process.env.FLOWXPAY_MERCHANT_ID;
const keyId = process.env.FLOWXPAY_SIGNING_KEY_ID;
const privateKey = readFileSync(process.env.FLOWXPAY_SIGNING_KEY_FILE);
const bodyHash = createHash("sha256").update(body, "utf8").digest("hex");
const signingInput = ["flowxpay-request-v1", "sandbox", merchantId, keyId,
  method, target, contentType, bodyHash, idempotencyKey, timestamp, nonce].join("\n");
const signature = sign(null, Buffer.from(signingInput, "utf8"), privateKey).toString("base64url");
const response = await fetch(process.env.FLOWXPAY_BASE_URL + target, {
  method, body, redirect: "error",
  headers: {
    "Authorization": "Bearer " + process.env.FLOWXPAY_API_KEY,
    "Content-Type": contentType,
    "Idempotency-Key": idempotencyKey,
    "FlowXPay-Key-ID": keyId,
    "FlowXPay-Request-Timestamp": timestamp,
    "FlowXPay-Request-Nonce": nonce,
    "FlowXPay-Request-Signature": signature
  }
});
console.log(response.status, await response.json());`;
