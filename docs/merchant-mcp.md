# 商户只读 MCP 接入

[English setup](#english-setup)

连接后，商户可以问 AI「这笔订单为什么还在等确认？」「通知投递了几次，最后一次返回什么？」「昨天 USD 账户的可用余额为什么变化？」客户端在本机通过标准输入输出启动工具进程，每次调用都会读取所配置实例的商户 API。

1. 启动 FlowXPay 社区版自部署沙盒。在商户管理员后台打开 **API 密钥 → 只读查询密钥**，签发一把专用密钥。商户交易密钥不能用于此连接。
2. 在仓库根目录使用 Python 3.10 或更新版本安装依赖。

   ```sh
   python3 -m venv .venv
   .venv/bin/python -m pip install -r sdk/requirements-mcp.txt
   ```

3. 为支持本地 stdio 的 MCP 客户端添加下面的服务，将两个绝对路径替换为自己的安装路径。通过客户端的密钥设置或启动器，将密钥作为环境变量 `FLOWXPAY_INSIGHT_KEY` 传给工具子进程。部分客户端会过滤父进程环境变量。密钥只填在本机私密配置中。
4. `FLOWXPAY_BASE_URL` 填自己的 API 服务地址。示例指向本地沙盒；远程实例需要 HTTPS。连接后请客户端列出 FlowXPay 的工具。

```json
{
  "mcpServers": {
    "flowxpay-insights": {
      "command": "/absolute/path/flowxpay-community/.venv/bin/python",
      "args": ["/absolute/path/flowxpay-community/sdk/insight_mcp.py"],
      "env": {
        "FLOWXPAY_BASE_URL": "http://127.0.0.1:4173"
      }
    }
  }
}
```

| 工具 | 查询与解读 |
| --- | --- |
| `order_recovery` | 用平台原单号或退款 ID 查补查原因、最近和下次补查时间。没有匹配记录时，订单状态仍待确认。 |
| `notification_delivery` | 查指定单号最近最多 100 个通知事件和各事件近期投递尝试。HTTP 2xx 只证明对端接收，商户入账需另行核实。 |
| `list_balance_accounts` | 列出当前商户有流水的账户和币种，用于选择要核对的账户。 |
| `balance_journal` | 按账户、币种、UTC 日期查期初、变动、期末。金额为最小货币单位的整数字符串，按返回的 `balance_fields` 解读。无覆盖的金额为 `null`。 |

补查和流水均支持将返回的 `next_cursor` 作为下一次查询的 `after`。流水的 `reference` 只筛选明细；`matches_live` 核对整个账户的当前余额。回答中应分别引用事件时间和查询时间。撤销密钥后，下次调用立即重新鉴权。

## English setup

Run a self-hosted FlowXPay Community sandbox. In the merchant administrator workspace, open **API keys** and issue a dedicated read-only insight key. From the repository root, install the dependencies in a Python 3.10+ virtual environment using the shell commands above. Add the JSON example to a local stdio MCP client, substituting the absolute paths to that environment and the server script. Provide `FLOWXPAY_INSIGHT_KEY` to the server subprocess through the client's private environment or secret settings. Set `FLOWXPAY_BASE_URL` to your own API origin. Remote origins require HTTPS.

Ask “Why is this platform order awaiting confirmation?” with the original platform order or refund ID, “What did the merchant endpoint return on the last delivery?”, or “Which entries explain yesterday's USD balance movement?” List the accounts first, then choose a recorded account and currency. Dates are UTC. Amount strings are exact minor units in the order given by `balance_fields`. A missing recovery record or a period outside journal coverage leaves the result unconfirmed. A webhook acknowledgement confirms endpoint receipt only. Each call checks the current key against the merchant API, including after revocation.
