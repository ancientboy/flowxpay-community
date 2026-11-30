# FlowXPay 商户 API 接入指南

简体中文 · [English](merchant-api.en.md) · [在线文档](https://ancientboy.github.io/flowxpay-community/?workspace=merchant&page=api-docs&lang=zh-CN)

本指南适用于 FlowXPay 社区版沙盒。这里的订单、退款和回调均使用模拟数据。接口字段、状态及响应结构见 [OpenAPI 规范](openapi.yaml)。

外部应用以付款方身份采购时，请使用单独签发的支付授权。[Agent 支付接入](agent-spend.md)

## 1. 获取沙盒密钥并查询可用通道

从商户后台的「API 密钥」获取沙盒 API Key。由商户服务端发送 `Authorization: Bearer <API_KEY>`，FlowXPay 根据密钥识别商户。请求不需要传商户号或计算 MD5。已开通逐笔签名的沙盒商户必须在创建代收和退款时提供 Ed25519 签名，详见下方。密钥只应保存在服务端的密钥管理系统或环境变量中，调用时放在请求头，避免写入 URL、浏览器代码和日志。通过网络访问时使用 HTTPS。本地开发可使用仅监听回环地址的 HTTP 服务。

将 `FLOWXPAY_BASE_URL` 设为平台提供的沙盒 API 根地址，不包含 `/v1`。以下示例从环境变量读取密钥。

```sh
curl -sS "${FLOWXPAY_BASE_URL}/v1/capabilities" \
  -H "Authorization: Bearer ${FLOWXPAY_API_KEY}"
```

从返回的 `payments` 或对应 `sites` 中读取允许的市场、币种和方式。使用同一份 API 按能力创建订单。下表是沙盒示例，以商户实际返回的能力为准。

| 市场 | 币种 | `method` |
| --- | --- | --- |
| 美国 `US` | `USD` | `card` |
| 巴西 `BR` | `BRL` | `pix` |
| 印度 `IN` | `INR` | `gateway` |

## 2. 创建代收订单并打开收银台

金额使用最小货币单位的整数。例如 `amount_minor: 24900` 表示 INR 249.00。每笔业务订单保存唯一的 `merchant_reference` 和 `Idempotency-Key`。

**站点可选。** 只按商户接入时无需另建站点。代收和代付草稿省略 `site_id`，订单仅归密钥对应的商户，即使商户只有一个站点。金额、手续费和结算仍按实际通道账户处理。

按站点统计代收时，从 `GET /v1/capabilities` 的 `sites[].payments` 选择已启用的方式，并传对应的站点 `id`。代付请求仍须传 `account_id`，可另传该账户所属的 `site_id`。跨商户或与产品、账户不匹配的站点会被拒绝。重试须保留原幂等键和首次的站点值或省略状态。统计时以订单顶层的 `site_id` 为准。代收的 `route_snapshot.site_id` 记录通道路由配置。

```sh
curl -sS -X POST "${FLOWXPAY_BASE_URL}/v1/payments" \
  -H "Authorization: Bearer ${FLOWXPAY_API_KEY}" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: IN-DEMO-ORDER-001' \
  --data '{"merchant_reference":"IN-DEMO-001","market":"IN","currency":"INR","method":"gateway","amount_minor":24900}'
```

保存返回的 `id`。当 `status` 是 `requires_action` 时，可将返回的相对路径 `checkout_url` 拼在平台提供的**沙盒收银台网页域名**后交给用户。自建前端按 `next_action.type` 处理 `redirect` 或 `display_qr`。没有可用动作时查询原单。用户返回页面或打开收银台只代表页面操作，发货或入账前应由服务端确认最终订单状态。

| 操作 | API |
| --- | --- |
| 按平台订单号查单 | `GET /v1/payments/{id}` |
| 按原商户订单号查单 | `GET /v1/payments?merchant_reference=IN-DEMO-001` |
| 发起退款 | `POST /v1/payments/{id}/refunds`，传 `amount_minor` 和退款自己的幂等键 |
| 查询退款 | `GET /v1/refunds/{id}` |

首次创建返回 `201`。同一请求使用原幂等键重试时返回原订单和 `200`。遇到网络超时先按原商户订单号查单。结果未知时，保留请求内容和原幂等键。需要重试时使用同一请求和同一键。出现 `pending_confirmation` 时继续查原单。以下是常见错误处理。

| 返回 | 处理 |
| --- | --- |
| `400` 或 `415` | 检查请求字段、幂等键和 Content-Type |
| `401` | 检查沙盒环境以及密钥是否有效或已撤销 |
| `409` | 核对原业务订单、幂等键与请求内容 |
| `429` | 按响应中的 `Retry-After` 等待，重试保留原幂等键 |
| `503` 或网络超时 | 查原单，确认需要重试时沿用原幂等键 |

工作台成员继续使用 `/v1/payouts`。商户服务端使用下表的独立沙盒接口，审批仍在工作台完成。

### 商户服务端接口

运营在后台签发密钥时，可绑定该商户的有效操作员，分别勾选代付草稿、结算申请、通知查询与重投。运营接口为 `POST /sandbox/ops/merchants/{merchant}/api-keys`，示例请求如下。

```json
{"label":"erp-sandbox","service":{"member_id":"已有操作员ID","payouts":true,"settlements":true,"webhooks":true}}
```

这些权限叠加在普通沙盒密钥上。存量密钥默认没有这三项权限。每次调用都会核查当前密钥、成员状态和授权范围；用 `GET /v1/capabilities` 的 `service_permissions` 查询当前密钥实际权限。

| 服务端接口 | 用途 |
| --- | --- |
| `POST /v1/service/payouts` | 使用已分配的代付账户、已有收款人、币种、最小单位金额、商户单号及幂等键创建草稿。由另一个有权限的成员在后台审核。 |
| `GET /v1/service/payouts`、`GET /v1/service/payouts/{id}` | 按完整 `reference` 检索，或按平台单号查回原单。 |
| `POST /v1/service/settlements` | 从可结算沙盒余额发起申请。`action` 填 `submit`，`request_id` 与 `Idempotency-Key` 使用相同 UUID。沿用原报价、审批和凭证流程。 |
| `GET /v1/service/settlements` | 按 `request_id` 查回原申请，按 `page` 翻页，或用 `part=accounts` 查可结算余额。 |
| `GET /v1/service/webhooks` | 查最近 100 条投递记录，可按 `id` 或 `state` 筛选。 |
| `POST /v1/service/webhooks/{id}/replay` | 发送 `{}` 与幂等键。失败或原来未配置接收端的通知可重新入队；相同幂等键查回同一次重投。 |

沙盒终态事件包括 `payment.succeeded/failed`、`refund.succeeded/failed`、`payout.succeeded/failed/rejected`，斜线后的每个状态代表一种独立事件。每个投递周期最多尝试五次 HTTP 请求。先修复本机接收端，再重投原事件；保留事件号、原始正文及累计尝试次数。收到 202 表示已入队，最终签收以投递记录为准。

查询通知时，`recent_attempts` 按倒序返回最近十条已记录的投递结果，包含序号、时间、结果类型及实际收到的 HTTP 状态码。超时或连接错误时状态码为空。升级前的尝试保留累计次数，历史明细可能为空。通知超时表示未取得签收证据，订单结果请查原单。

[Python SDK](../sdk/flowxpay.py) · [Node.js SDK](../sdk/flowxpay.mjs) · [调用与签名示例](../sdk/README.md)。超时后用原幂等键和原请求体重试。开通逐笔签名的商户，服务端 POST 同样需要 Ed25519 签名。本版使用模拟资金。

## 3. 验证 FlowXPay Webhook

当前仅支持平台在本地配置的回环 Webhook 接收地址。沙盒接收端使用**独立的每商户 Webhook 签名密钥**，与 Bearer API Key 分开。配置随机测试根密钥 `FLOWXPAY_SANDBOX_WEBHOOK_ROOT` 和商户接收地址（例如 `FLOWXPAY_SANDBOX_WEBHOOK_M10028`）。地址使用字面回环 IP。每商户签名密钥由根密钥对 `flowxpay-sandbox-v1\nwebhook\n<merchant-id>` 做 HMAC-SHA256 派生。

1. 获取原始请求体字节，读取 `FlowXPay-Timestamp`、`FlowXPay-Signature` 和 `FlowXPay-Event-ID`，每个头都应只有一个值。
2. 时间戳为 UTC Unix 秒，仅接受与当前时间相差不超过 300 秒的事件。将 `v1\n<timestamp>\n<merchant_id>\n` 编为 UTF-8 后拼接原始请求体字节。每个 `\n` 表示一个换行字节。使用 Webhook 签名密钥计算 HMAC-SHA256，并用恒定时间比较校验十六进制签名。校验前保留 JSON 字节原样。
3. 校验签名后，确认请求头的事件 ID 等于已签名 JSON 里的 `id`。按事件 ID 持久去重，并在业务状态写入成功后回复 2xx。投递可能重试，也可能乱序。处理终态前核对订单、币种和金额。状态冲突时查询原订单。

**验签测试向量**用于核对字节拼接和 HMAC 实现。时间戳为历史固定值，通过接收端时间窗口检查时应使用测试时钟。

| 项目 | 值 |
| --- | --- |
| 签名密钥的十六进制编码 | `000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f` |
| 商户标识 | `M10028` |
| 时间戳 | `1700000000` |
| 原始请求体，无结尾换行 | `{"id":"evt_demo"}` |
| 预期签名 | `7633e1259cf76158fe581bfde873ecf73527f1413ab0cd50cb7abaa79cf70558` |

计算 HMAC 时先把十六进制密钥解码成 32 字节。测试向量只验证签名，实际事件还须通过 [OpenAPI 中的事件结构](openapi.yaml) 校验。


## 4. 为沙盒商户启用逐笔请求签名

运营通过沙盒服务环境变量 `FLOWXPAY_SANDBOX_REQUEST_PUBLIC_KEYS` 按商户 ID 登记公钥，格式为 `{"M10028":{"key-2026":"<32 字节原始 Ed25519 公钥的无填充 Base64URL>"}}`。允许同一商户在迁移时同时登记不同公钥及 ID。私钥只在商户服务端保存。登记后，该商户的创建代收、退款及服务端 POST 接口要求 Bearer 认证和签名。读取类接口继续使用 Bearer 认证。工作台会话和服务端授权密钥分别使用各自的代付入口。

始终发送单个 `Content-Type: application/json`，签名使用以下 11 行的 UTF-8 文本，每行用 LF 分隔，末尾没有额外换行。

```text
flowxpay-request-v1
sandbox
<merchant_id>
<FlowXPay-Key-ID>
<HTTP method>
<原始路径和查询串>
<Content-Type>
<原始请求体的 SHA-256 小写十六进制>
<Idempotency-Key>
<FlowXPay-Request-Timestamp>
<FlowXPay-Request-Nonce>
```

将二进制 Ed25519 签名编码为无填充 Base64URL，设置 `FlowXPay-Request-Signature`。时间戳为 UTC Unix 秒，窗口 ±300 秒。nonce 建议使用至少 16 个随机字节的无填充 Base64URL。网络超时先查原单，重试时使用原幂等键、同一请求体、新时间戳和新 nonce。重复 nonce 返回 HTTP 409；错误签名或超时签名返回 HTTP 401。商户端 API 文档包含 Node.js 签名示例。正式交易取决于商户权限、通道路由和资金可用状态。

### 正式环境交易通知

商户管理员在「API 密钥 → 商户交易通知」中配置公网 HTTPS 地址，端口为 443。配置或轮换时，系统会展示一次 Base64URL 编码的通知密钥，请保存在商户服务端。此密钥独立于商户 API 请求签名凭据。

当代收或代付进入终态时，FlowXPay 通过 POST 发送 JSON。字段包括 `event_id`、`type`（例如 `collection.succeeded`）、`order_id`、`merchant_id`、`merchant_reference`、`status`、`currency` 和字符串类型的 `amount_minor`。先用 Base64URL 解码密钥，再对 `timestamp + "." + event_id + "." + raw_body` 的原始字节计算 HMAC-SHA256，并用恒定时间比较核对小写十六进制签名。时间戳与服务端时钟的差值不得超过五分钟。核对请求头与正文中的事件编号，以及正文中的商户标识。验签前须保留原始字节。

Python 示例（请求头名称不区分大小写）：

```python
import base64, hashlib, hmac, json, time

def verify_event(headers, raw, secret, merchant):
    ts = headers["X-FlowXPay-Timestamp"]
    event_id = headers["X-FlowXPay-Event"]
    key = base64.urlsafe_b64decode(secret + "=" * (-len(secret) % 4))
    expected = hmac.new(key, f"{ts}.{event_id}.".encode() + raw, hashlib.sha256).hexdigest()
    if abs(time.time() - int(ts)) > 300 or not hmac.compare_digest(expected, headers["X-FlowXPay-Signature"]):
        raise ValueError("Invalid signature or expired timestamp")
    event = json.loads(raw)
    if event["event_id"] != event_id or event["merchant_id"] != merchant:
        raise ValueError("Event identity mismatch")
    return event
```

在同一个数据库事务中写入带唯一约束的事件编号并更新订单。提交成功后返回 HTTP 2xx；收到已提交的重复事件时也返回 2xx。重定向及其他响应均不表示投递成功。重试间隔依次为 10 秒、30 秒、2 分钟、10 分钟、30 分钟、2 小时、6 小时和 12 小时。进程中断可能导致重复投递。配置地址前记录的事件和重试已耗尽的事件，可使用原事件编号手动重新投递。变更接收地址不会自动将原队列中的事件改投到新地址。

## 财务与 AI 的只读查询

自部署沙盒中，商户管理员在「API 密钥 → 只读查询密钥」签发或撤销专用密钥。密钥只展示一次，适合由服务端保存。它仅用于下列 GET 接口，权限固定为签发商户；签发管理员被停用或失去管理员角色后，查询权限随即失效。

| 查询 | 用法 |
| --- | --- |
| `/v1/insights/balances` | 不带参数列举账户；指定 `account`、`currency` 查流水，可选 UTC 日期 `day=YYYY-MM-DD`。返回期初、区间变动、期末，以及当前复算是否一致。用可选的 `reference` 追溯一笔代付或结算的流水，区间汇总仍覆盖整户。各数组按可用余额、代付预留、结算占用排列，单位为最小货币单位的十进制字符串。三个数分别核对。 |
| `/v1/insights/recovery` | `mode=automatic` 表示原单仍在自动补查，`mode=manual` 表示已停止。按 `id` 可追查原单或退款编号及已结束的记录。返回最后查证、下一次查证、停止原因及责任人。运营内部备注仅在运营后台可见。 |
| `/v1/insights/webhooks` | 按 `order_id`、事件 `id` 或 `state` 查通知及投递证据。重投使用独立的服务授权。 |

余额、查证查询每页最多 100 项；返回 `next_cursor` 时作为下一次的 `after`。历史账户以升级时可验证的余额建立期初。查询覆盖前或未来日期时，区间余额为空；当日数据截至查询时。结算占用来自结算申请，可能与代付资金池重叠。没有代付资金池的账户以 `has_payout_pool=false` 标注。原单结果不明时，运营在「概览 → 订单查证与接手」接手原单、写备注或释放责任，所有操作均保留记录。

### 商户自助交易密钥（自部署社区沙箱）

运营在商户详情的「商户自助发钥权限」选择已分配的通道账户、业务方向和允许的操作。代付需绑定本商户有效的操作员。授权后，商户管理员在「接入 → API 密钥 → 生成交易密钥」填写用途，选择一个授权产品和操作。一个产品对应一个通道账户及方向，可为不同应用分别签发。密钥正文仅在签发时展示。

交易密钥支持查询自己的授权账户，允许写入时可以创建代收订单或代付草稿。使用原有的商户请求签名、幂等键和代付审核流程。调用 `GET /v1/capabilities` 的 `key_access` 可查看当前自助密钥的账户、方向和写入权限。专用只读查询密钥另行签发，用于财务、查证和通知接口。

商户管理员从密钥详情发起轮换；新旧密钥最多并行 24 小时。最近认证时间按分钟更新，表示 Bearer 凭据通过认证。确认新钥已在应用中使用后可立即停用旧钥。撤销对后续请求生效。运营收回产品授权会停用该授权下的全部密钥，重新授权需要重新发钥。原平台签发的密钥可以由商户停用，重新签发仍由运营处理。
