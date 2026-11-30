# FlowXPay Community · Server SDKs

Copy `flowxpay.py` (Python 3) or `flowxpay.mjs` (Node.js 20+) into your server project. Set `FLOWXPAY_BASE_URL` to the server origin without `/v1`. Keep API keys on the server. Use the workspace to find an assigned payout account and recipient.

将对应文件复制到商户服务端，配置沙盒地址与密钥。普通商户密钥可以查能力、建代收和退款。代付草稿、结算申请及通知操作需要运营额外授权。超时后按原单查证；确需重试时复用原请求体与幂等键。

```python
import os
from flowxpay import FlowXPay

api = FlowXPay(os.environ["FLOWXPAY_BASE_URL"], os.environ["FLOWXPAY_API_KEY"])
print(api.capabilities()["service_permissions"])
print(api.webhooks(state="failed"))
```

```js
import { FlowXPay } from "./flowxpay.mjs";

const api = new FlowXPay(process.env.FLOWXPAY_BASE_URL, process.env.FLOWXPAY_API_KEY);
console.log((await api.capabilities()).service_permissions);
console.log(await api.webhooks({ state: "failed" }));
```

For Ed25519 request signing, pass a Node `{ merchant, keyId, privateKey }` object (privateKey is an Ed25519 KeyObject) or a Python `(merchant_id, key_id, private_key.sign)` tuple. Each signed call generates a fresh nonce and signs the exact transmitted body. Supply the original idempotency key explicitly to writes. The SDKs make one HTTP request per call. They do not automatically retry money operations. Non-success API replies carry `status` and `code` on the raised API error.

[中文接口指南](../docs/merchant-api.md) · [English API guide](../docs/merchant-api.en.md) · [OpenAPI](../docs/openapi.yaml)

For support or AI queries, instantiate the same client with a dedicated insight key stored in `FLOWXPAY_INSIGHT_KEY`. Python offers `balance_journal(account=..., currency=...)`, `recovery(mode="manual")` and `delivery_evidence(order_id=...)`. Node offers `balanceJournal({account, currency})`, `recovery({mode: "manual"})` and `deliveryEvidence({order_id})`. A non-null `next_cursor` can be passed back as `after` for journal or recovery pagination.

External purchasing applications can connect the stdio spending server and use scoped grants for quotes and payment submission. [Agent payments](../docs/agent-spend.md#english-setup)
