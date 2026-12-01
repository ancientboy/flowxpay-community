# 外部 Agent 支付 · External agent payments

[English setup](#english-setup)

在自部署社区沙盒中，商户管理员为外部应用选择付款账户、收款方和预算。应用通过 HTTP 或本地 MCP 进程使用这份授权。接入方可以沿用自己的 Agent、模型和业务订单号。

<a id="activation-zh"></a>

## 商户如何开通

| 你想做什么 | 谁来准备 | 开通后能做什么 |
| --- | --- | --- |
| 本机体验 Agent 消费 | 商户管理员按下节连接模拟付款账户，无需向发卡商申请 | 用测试预算走通报价、审批、消费和查单 |
| 用 Lithic 官方沙盒联调 | 部署方准备带发卡权限的 Lithic 沙盒密钥，按下文配置允许使用的商户 ID。当前每个自部署实例仅绑定一个商户使用这份上游凭据 | 指定商户可通过同一套消费 API 测试按单开卡、模拟消费、查单及全额退款 |
| 上线真实发卡 | 首次申请正式项目时，项目申请方联系 Lithic 商务，确认项目模式、地区、持卡人类型、资金来源和 Agent 用途。如已有获批项目，请客户经理确认现有授权范围 | 取得适用的项目批准后，还需单独完成生产适配、测试和上线。当前社区版仅提供沙盒连接器 |

商户自带发卡项目时，由商户与其发卡商确认正式权限。如果由平台统一承接下游商户或向个人发卡，平台应先与发卡商确认这种分发方式、谁负责审核企业／持卡人以及谁提供资金。企业自用卡、员工业务卡和面向消费者发行的卡需要分别确认。开卡数量、地区、费用和资料清单以获批项目为准。[Lithic 正式开通说明](https://docs.lithic.com/docs/sign-up) · [项目接入说明](https://docs.lithic.com/docs/client-onboarding-guide) · [联系商务](https://www.lithic.com/about/contact)

**商户交付给开发者的只有沙盒 API 地址和消费授权。** 管理员在 **Agent 支付 → 付款账户** 连接所需通道，再在 **支付授权** 中选择账户、收款方、单笔／月度预算、审批阈值及有效期；需要下单时开启提交权限。将一次性展示的 `fxg_` 授权密钥保存到应用服务端。上游密钥由部署方管理。

开发者在 **商户后台 → API 文档 → Agent 消费 API** 查看四个接口的 cURL、Node.js 或 Python 示例，依次查询权限、报价、提交、查原单。以 12 USD 的报告为例，先确认返回的商品包含 `report`、收款方为 `reports.example`、报价候选为预期账户。提交使用返回的报价 ID，保存消费 ID 和业务单号。返回 `awaiting_approval` 时在商户后台审批，`unknown` 时只查原单；确认 `succeeded` 后可核对回执。接口按已授权订单使用沙盒卡，商户和 Agent 无需接收卡号或 CVV。个人自助开户、真实充值和第三方网站刷卡尚未开放。

## 将 Agent 消费嵌入商户自己的产品

运营开户时可以选 **仅 Agent 支付**、**仅传统收付** 或两者。独立 Agent 商户直接进入 Agent 工作台，无需站点或订单 API 密钥。运营可在商户配置的激活区域为已有单业务商户增开另一项业务。自部署沙盒中的既有商户延用原有两类能力。

1. 商户管理员在 **Agent 支付** 连接测试付款账户，在 **产品应用** 中为每个产品分别配置付款账户、收款方、单笔和每用户月度上限（美元美分）。保存单次展示的 `fxapp_` 密钥到该产品后端。
2. 外部 Agent 在独立的本地 MCP 进程中配置 `FLOWXPAY_BASE_URL`，首次授权时省略 `FLOWXPAY_SPEND_KEY`。调用 `authorization_challenge()`，将公开的 `code_challenge` 交给产品。直接接 HTTP 时，由 Agent 生成 32 个随机字节转为 64 位小写十六进制 verifier；对该 ASCII 字符串做 SHA-256，以无填充 base64url 编码得到 challenge。
3. 产品服务端先认证自己的用户，从登录会话获取稳定的 `user_ref`。在用户主动连接 Agent 的流程中，把挑战值与该次会话关联。调用下例时替换字段；同一请求保留原幂等键。服务端只将 `approval_path` 交给该用户的浏览器，在已配置的 FlowXPay 前端域名打开；给 Agent 的结果仅含 `id`。不要实现把完整响应返回给 Agent 的透传接口。签发链接有效十分钟。
4. 用户在独立页面核对产品、用户、Agent、账户、允许的收款方、额度和到期日，选择同意或拒绝。Agent 调用 `connect_authorization(authorization_id="返回的 id")`，成功后可沿用原来四个消费工具。MCP 进程在内存持有 verifier 和授权，关闭进程后可重新授权；长期服务可用 HTTP 将凭据存到服务端秘密存储。
5. 在产品的「已连接的 Agent」页面，用应用密钥调用 `GET /v1/agent-pay/authorizations?user_ref=customer-17` 展示当前登录用户的授权记录；通过 `next_after` 翻页。用户取消连接时，产品后端以应用密钥请求 `POST /v1/agent-pay/authorizations/{id}/revoke`，正文为登录会话对应的 `{"user_ref":"customer-17"}`。管理员也可以停用整个应用。商户工作台的消费记录带有产品名称及用户编号。

以下调用在产品后端执行，输入的挑战值来自 Agent，用户编号由产品的认证会话提供。

```sh
curl --fail-with-body "$FLOWXPAY_BASE_URL/v1/agent-pay/authorizations" \
  -H "Authorization: Bearer $FLOWXPAY_APP_KEY" -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: connect-request-101' \
  --data '{"user_ref":"customer-17","agent_name":"Travel assistant","code_challenge":"<S256 challenge>","per_order":1300,"monthly":2000}'
```

HTTP Agent 用私有 verifier 作 Bearer，调用 `POST /v1/agent-pay/authorizations/{id}/exchange`。未确认返回 `409 authorization_pending`；拒绝或撤销后的申请无法发放有效密钥。成功返回的 `secret` 用于消费接口。重复交换只恢复同一份授权。授权期为 30 天；同一产品、同一用户的多份授权共用该用户本月已用金额，重新授权不会重置预算。产品之间及不同用户之间可以复用自己的业务单号。产品只为已登录用户委托商户的沙盒资金；持卡人开户、个人长期卡和真实资金尚需另行接入。

## 用一份授权体验两种支付

1. 在仓库根目录按 README 安装本地开发依赖并运行 `bash scripts/local-sandbox.sh run`。打开终端给出的地址，使用启动时生成的成员会话登录商户后台，进入 **Agent 支付**。公开静态演示仅供浏览。
2. 连接模拟发卡商 A、B 和模拟钱包。每个账户初始有 1,000.00 沙盒美元，重复连接保留原余额。这里的资金独立于商户代收、代付和结算余额。
3. 创建支付授权，勾选三个账户以及 `reports.example`、`tools.example`。单笔上限填 `2000`、月度上限填 `4000`、审批阈值填 `2000`（均为美分），设置到期时间并勾选允许提交付款。把只显示一次的授权密钥保存到外部应用的服务端凭据配置，供 MCP 进程读取。
4. 按下方示例分别购买 `report` 和 `tool-call`，在支出记录中按完整业务单号查阅路由、费用、尝试和回执。管理员可以全额退还已成功的沙盒支付。

| 商品与路由 | 价格 | 模拟通道费 | 含费支出 |
| --- | ---: | ---: | ---: |
| report，经优先级最高的发卡商 A | 12.00 USD | 0.05 USD | 12.05 USD |
| report，指定卡支付并按最低费用选 B | 12.00 USD | 0.03 USD | 12.03 USD |
| tool-call，经模拟 USDC 钱包 | 0.50 USD | 0.01 USD | 0.51 USD |

钱包按固定模拟比价 1 USD = 1 USDC-test 计算，0.50 对应 500000 个最小单位，通道费单列。签名绑定收款地址、资产、网络、数量和本次尝试。上述数据均由本地模拟器生成。

## MCP 和 HTTP

在仓库根目录准备 MCP 运行环境：

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r sdk/requirements-mcp.txt
```

在支持 stdio 的 MCP 客户端中将 command 指向本仓库 `.venv/bin/python` 的绝对路径，将 args 设为本仓库 `sdk/spend_mcp.py` 的绝对路径。通过客户端的服务端凭据配置注入 `FLOWXPAY_SPEND_KEY`，通过 `FLOWXPAY_BASE_URL` 指定沙盒源地址（本机默认 `http://127.0.0.1:4173`）。远程沙盒使用 HTTPS。支付授权与商户订单 API 密钥、成员登录令牌、只读查询 MCP 密钥分别签发。

| 工具 | HTTP | 外部应用传入 |
| --- | --- | --- |
| payment_capabilities | GET /v1/agent-pay/capabilities | 无。返回允许的商品、账户、授权范围和本月剩余额度 |
| preview_payment | POST /v1/agent-pay/quotes | offer、request_key，可选 rail、policy、expected_destination |
| submit_payment | POST /v1/agent-pay/intents | quote_id、order_ref、request_key |
| payment_status | GET /v1/agent-pay/intents/{id} | intent_id |

HTTP 通过 `Authorization: Bearer <spending-grant>` 鉴权，两个 POST 使用 `Idempotency-Key` 请求头传入 request_key。以下是外部 Agent 调用 MCP 工具的参数示例，替换尖括号中的返回值。每笔独立购买使用自己的业务单号，同一笔重试复用原始参数。

```text
payment_capabilities()
preview_payment(offer="report", rail="card", policy="priority", request_key="report-101-quote")
submit_payment(quote_id="<quote id>", order_ref="report-101", request_key="report-101-submit")
payment_status(intent_id="<intent id>")

preview_payment(offer="tool-call", rail="stablecoin", request_key="tool-102-quote")
submit_payment(quote_id="<quote id>", order_ref="tool-102", request_key="tool-102-submit")
payment_status(intent_id="<intent id>")
```

报价有效期为 10 分钟。提交时原子预占含费预算及付款账户资金，按提交时所属 UTC 自然月计入授权。超过审批阈值的订单等待管理员审批，超过单笔或月度上限则拒绝。撤销授权会取消尚未提交上游的订单；结果未知的原单继续核对。退款恢复资金账户余额，已使用的月度授权额度仍保留。

要测试主备切换，在账户设置中把 A 设为受理前拒绝，把 B 设为丢失响应，再为 report 获取优先级卡报价并提交。只有报价已包含、支付方式与目的地相同且总额不增加的备用账户才可接手。收到未知结果后保留预占，只查原尝试。收款方地址变更需要新建收款方并重新授权。

## 接入 Lithic 官方发卡沙盒

在自部署 API 服务环境中设置 `FLOWXPAY_LITHIC_MERCHANT_ID`（允许使用该项目的一个 FlowXPay 商户 ID）和 `FLOWXPAY_LITHIC_SANDBOX_KEY`（Lithic 沙盒 Issuing API 密钥）。从服务端凭据管理器注入密钥，重启 API；使用 Compose 时重建 API 容器使环境变量生效。仅两个变量都存在时，对应商户才可在 **Agent 支付 → 连接付款方式** 选择 **Lithic 官方沙盒**。连接时显示的起始预算为 FlowXPay 的本地沙盒额度。沙盒报价中该通道费用设为零。

为一份新授权只选择 Lithic 账户和 `reports.example`，单笔上限 1200 美分，开启付款。用上面的 `report` 卡报价和提交流程，便能从原来的 HTTP 或 MCP 客户端购买。订单会经过以下步骤：

1. 系统为已批准的订单申请一张一次性沙盒卡，终身限额等于商品金额。卡号仅在服务端请求处理中使用，商户后台和 MCP 回执中显示上游交易编号。
2. 通过 Lithic 的沙盒收单模拟接口提交授权，按卡、收款方标识、金额及币种核对原交易。核实清算后，系统显式关闭卡并查证关卡结果，再将订单标记为成功。初次查单出现 404 时会保留原订单和预算。
3. 在订单详情发起全额退款。完成前保留已支付状态并显示退款进度。确认原卡上同额反向交易及 RETURN 事件后，订单显示已退款，保留原消费回执和独立退款回执。

每次上游写入前持久化尝试记录。超时或重启后按原尝试核对；未知结果持续预占额度。运营可在订单详情查看上游处理步骤。当前接入使用主动查单，支持官方沙盒模拟卡消费，不涉及生产网络、商户网站结账或 Agentic Token。

<a id="activation-en"></a>

## Merchant activation

| Goal | Who prepares access | Available outcome |
| --- | --- | --- |
| Try the local simulator | A merchant admin connects the simulated accounts below. No issuer application is needed. | Quote, approve, submit and check purchases with a test budget. |
| Test the official Lithic sandbox | The deployment operator supplies an issuing-enabled sandbox key and designates one FlowXPay merchant per instance. | The designated merchant can test purchase-specific issuance, simulated clearing and full refunds through the spending API. |
| Issue live cards | A new program applicant contacts Lithic Sales. Existing customers should confirm the intended countries, cardholder types, funding and Agent use with their account team. | An approved live program, a separate production connector and end-to-end verification are needed before launch. The community connector targets the sandbox. |

For a merchant-owned program the merchant confirms its issuer approval. For a platform-sponsored program, first agree with the issuer on downstream distribution, business and cardholder onboarding, and funding responsibility. Corporate spending, employee cards and consumer issuance each need explicit program coverage. The issuer confirms documentation, limits and pricing. [Go live with Lithic](https://docs.lithic.com/docs/sign-up) · [Client onboarding](https://docs.lithic.com/docs/client-onboarding-guide) · [Contact Sales](https://www.lithic.com/about/contact)

The merchant admin connects the funding account under **Agent payments**, then issues a spending grant with eligible accounts, payees, per-order and monthly limits, an approval threshold, expiry and submission permission. Give the developer the sandbox API origin and the one-time `fxg_` grant via the application's secret store. The operator retains the issuer key.

Under **Merchant workspace → API docs → Agent spending API**, select cURL, Node.js or Python. Discover capabilities, quote a permitted offer, submit the returned quote ID and look up the resulting intent. For the USD 12 report verify the offer, the reports payee and the selected funding account first. Keep the intent ID, business reference and original idempotency keys. For `awaiting_approval`, ask a merchant admin to review. For `unknown`, keep looking up the original intent. Check the receipt after `succeeded`. The sandbox issues a card for the approved order. The Agent receives no card number or CVV. Consumer enrollment, live top-ups and external merchant checkout are outside this connector's current capabilities.

## English setup

Start the self-hosted sandbox with `bash scripts/local-sandbox.sh run` after installing the repository prerequisites. Use the local member session to sign in to the merchant workspace. Under **Agent payments**, connect both simulated card providers and the simulated wallet. Create one spending grant for the three accounts and the two payees in the examples above. Enter 2000 cents per purchase, 4000 cents monthly and a 2000-cent approval threshold, choose an expiry and enable payment submission. Save the one-time secret in the external application's server-side credential store.

Install the pinned MCP dependency using the commands above. Configure your stdio client to launch the virtual environment's Python with the absolute path to `sdk/spend_mcp.py`. Provide `FLOWXPAY_SPEND_KEY` and `FLOWXPAY_BASE_URL` to the process. For HTTP use the same bearer grant and pass the request key as the `Idempotency-Key` header on both POST operations. Use the four tool examples above to purchase a report by card and a tool invocation by simulated USDC. Check the original intent for the outcome, attempt history and verified sandbox receipt. Use a stable business reference and idempotency key across retries.

Quotes last ten minutes. Submission reserves the fee-inclusive total, applies the grant's UTC calendar-month limit and requests approval above the configured threshold. A confirmed pre-acceptance rejection can fail over within the quoted rail and destination at or below the original charge. An unknown outcome retains the hold and requires original-attempt lookup. Full refunds restore the sandbox funding account and retain the grant's consumed allowance.

### Embed user-authorized spending in your product

An operator can open an Agent-only, traditional payments or combined sandbox merchant. Agent-only onboarding opens the Agent workspace without provisioning a traditional API key or site. Existing single-business merchants can enable the other business in Operations.

1. In **Agent payments**, connect funding accounts and create one application per product. Configure eligible accounts, the payee and limits in USD cents. Keep the one-time `fxapp_` key on the product server.
2. Start one stdio MCP process per external Agent/user session with the API origin and no spending key. Call `authorization_challenge` and send the public challenge to the product. An HTTP Agent generates a random 32-byte verifier encoded as 64 lowercase hex characters, then sends the unpadded base64url SHA-256 digest of the ASCII verifier.
3. Authenticate the user in your own product. Bind the challenge to this user-initiated session. Your backend calls `POST /v1/agent-pay/authorizations` using its application key, the signed-in user's reference and an idempotency key (see the cURL example above). Keep the authorization ID for the user's connected-Agents list. Give the Agent only the ID. Deliver the private approval link only to that user's browser on your configured FlowXPay frontend origin. Links expire in ten minutes.
4. The user reviews the exact funding scope, payee, limits, Agent and expiry before approving or declining. The MCP tool `connect_authorization` exchanges the original ID and keeps the credential within the process. HTTP clients call `POST /v1/agent-pay/authorizations/{id}/exchange` with the verifier as Bearer. Pending returns 409. Successful retries recover the original grant. Use the four spending methods below with the resulting grant. MCP credentials live in process memory; a new process can start a new authorization.
5. For the user's connected-Agents screen, call `GET /v1/agent-pay/authorizations?user_ref=customer-17` using the application key and the signed-in user's reference. Follow `next_after` to paginate. To disconnect, your backend calls `POST /v1/agent-pay/authorizations/{id}/revoke` with its application key and the authenticated user's `user_ref`. A merchant admin can also disable the product. Grants last 30 days. Monthly usage is shared across grants for the same product/user. Order references are independent per product/user. This sandbox authorizes purchases from merchant funding accounts. Individual cardholder enrollment and production card issuance require a separate program.

### Lithic issuer sandbox

Set `FLOWXPAY_LITHIC_MERCHANT_ID` and `FLOWXPAY_LITHIC_SANDBOX_KEY` in the API service environment and restart it (recreate the API container for Compose). The key must have sandbox issuing privileges. In the specified merchant's **Agent payments** workspace connect **Lithic sandbox**, create a spending grant limited to this account and the reports payee, then follow the card example above. The local funding allowance and zero sandbox routing fee are test settings.

Each approved purchase issues a single-use card capped at the purchase amount. The worker simulates authorization and clearing on the official sandbox, verifies the issuer's transaction, then closes the card and confirms closure. Refunds use the original card and retain both issuer references. Recovery polls the original card or transaction. An interrupted request never triggers an automatic second purchase. Card credentials and the issuer API key are excluded from order history and tool responses. [Lithic sandbox transaction guide](https://docs.lithic.com/docs/simulating-transactions)

## 接入真实合作方 / Live provider integration

每家合作方需要单独确认客户开户、可用地区、资金账户、可接受的收款场景及测试权限。真实适配需要该合作方支持的受控支付凭据或钱包签名、持久化发送记录、原请求查单、回调验证、退款和账单对账。先用合作方测试环境验收拒绝、受理后超时、重复回执和退款，再决定是否开通真实资金权限。

The built-in test connectors run locally. The optional Lithic connector calls its official sandbox. Production card issuance and checkout, on-chain settlement and x402 facilitator integration require separate partner implementations and verification. Never supply real card data, wallet seeds or production provider credentials to these simulators.

## Agent 商户月账单

在商户后台打开 **Agent 账单**，按 UTC 月份、产品和产品内用户查询。消费按确认月份入账，退款按退款确认月份入账。例：11 月消费 12.00 USD，沙箱手续费 0.05 USD，12 月确认全额退款。11 月净支出为 12.05 USD，12 月这笔退款对净支出的影响为 −12.05 USD。待审批或结果未知的金额单列为占款，跨月延续，确认消费或释放后扣除。未结束月份显示截至查询时的占款。

点击订单参考号可查看原单当前状态及已有回执。用「导出全部明细 CSV」下载当前筛选范围的所有页。商户直接授权的消费也计入商户账单；只有归属某产品和用户的订单才会出现在该用户账单。迁移时无法还原消费确认时间的旧单列在「历史待归期」，可能受影响的月份会显示提示。无法重建的历史期末占款以空值表示。

产品服务端使用应用密钥查询已登录用户的账单，从产品会话取得 `user_ref`，并在服务器保管应用密钥。请求方法示例（金额单位为美分）：

```sh
curl -G "$FLOWXPAY_BASE_URL/v1/agent-pay/billing" \
  -H "Authorization: Bearer $FLOWXPAY_APP_KEY" \
  --data-urlencode "user_ref=customer-17" --data-urlencode "period=2026-11"
```

净支出等于 `purchase_minor + fee_minor - refund_minor`。需要下一页时，把首个响应的 `snapshot` 和上一页的 `next_before`（作为 `before`）一起传回，保持原查询条件。CSV 使用 `format=csv`，从响应头 `X-Bill-Snapshot` 和 `X-Next-After` 取得相应值。查询原单使用 `GET /v1/agent-pay/billing/orders/{intent_id}?user_ref=customer-17`。当前金额来自沙箱消费及退款记录；生产通道结算单、合同费率和税务发票另行处理。

## Agent merchant statements

Open **Agent billing** in the merchant workspace. Filter by UTC month, product and end user. A confirmed purchase posts principal and the sandbox fee in its confirmation month. A confirmed full refund posts the fee-inclusive amount in its own month. A USD 12.00 purchase with a USD 0.05 fee in November contributes USD 12.05 to November net spend. Its full refund in December contributes USD −12.05 to December net spend. Pending holds carry across periods until captured or released. The current month's hold reflects the statement snapshot.

Select an order reference to view its current state and available receipts. **Export all entries (CSV)** downloads every matching page. Direct merchant grants are included in the merchant-wide view. Product statements contain only orders attributable to the authenticated product and the specified user. **Undated history** contains migrated purchases with no reliable confirmation date. Affected months show a warning. An unreconstructable historical closing hold is returned as null.

Use the server-side application key and derive the user reference from the signed-in product session, as in the cURL example above. Amounts are integer USD cents. Net spend equals principal plus fee minus confirmed refunds. Preserve the original filters and snapshot when paging. Send the previous JSON page's `next_before` as `before`. CSV pages return `X-Bill-Snapshot` and `X-Next-After`. For order details, pass the intent ID and the same authenticated user reference to the order endpoint. Sandbox statements cover recorded purchases and refunds. Live provider settlement, contractual pricing and tax invoices require separate records.
