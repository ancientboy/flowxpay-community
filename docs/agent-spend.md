# 外部 Agent 支付 · External agent payments

[English setup](#english-setup)

在自部署社区沙盒中，商户管理员为外部应用选择付款账户、收款方和预算。应用通过 HTTP 或本地 MCP 进程使用这份授权。接入方可以沿用自己的 Agent、模型和业务订单号。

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

## English setup

Start the self-hosted sandbox with `bash scripts/local-sandbox.sh run` after installing the repository prerequisites. Use the local member session to sign in to the merchant workspace. Under **Agent payments**, connect both simulated card providers and the simulated wallet. Create one spending grant for the three accounts and the two payees in the examples above. Enter 2000 cents per purchase, 4000 cents monthly and a 2000-cent approval threshold, choose an expiry and enable payment submission. Save the one-time secret in the external application's server-side credential store.

Install the pinned MCP dependency using the commands above. Configure your stdio client to launch the virtual environment's Python with the absolute path to `sdk/spend_mcp.py`. Provide `FLOWXPAY_SPEND_KEY` and `FLOWXPAY_BASE_URL` to the process. For HTTP use the same bearer grant and pass the request key as the `Idempotency-Key` header on both POST operations. Use the four tool examples above to purchase a report by card and a tool invocation by simulated USDC. Check the original intent for the outcome, attempt history and verified sandbox receipt. Use a stable business reference and idempotency key across retries.

Quotes last ten minutes. Submission reserves the fee-inclusive total, applies the grant's UTC calendar-month limit and requests approval above the configured threshold. A confirmed pre-acceptance rejection can fail over within the quoted rail and destination at or below the original charge. An unknown outcome retains the hold and requires original-attempt lookup. Full refunds restore the sandbox funding account and retain the grant's consumed allowance.

## 接入真实合作方 / Live provider integration

每家合作方需要单独确认客户开户、可用地区、资金账户、可接受的收款场景及测试权限。真实适配需要该合作方支持的受控支付凭据或钱包签名、持久化发送记录、原请求查单、回调验证、退款和账单对账。先用合作方测试环境验收拒绝、受理后超时、重复回执和退款，再决定是否开通真实资金权限。

The community connectors run locally. Actual card issuance and checkout, on-chain settlement and x402 facilitator integration require separate partner implementations and verification. Never supply real card data, wallet seeds or production provider credentials to these simulators.
