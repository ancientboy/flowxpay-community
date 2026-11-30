# 代收主备路由 / Collection routing

在运营后台进入商户的「代收路由」，为同一站点、市场、币种及支付方式选定主账户和备用账户。两者都须已开通。商户 API 继续使用原有下单和查单接口；绑定单个账户的密钥仍受原授权范围限制。

| 新单遇到的情况 | 处理 |
| --- | --- |
| 运营暂停主通道新单 | 后续符合权限的新单选备用。再次提交相同暂停指令是幂等的。 |
| 主账户本地每秒接单配额已满，尚未向上游提交 | 有资格使用备用账户的新单可直接走备用，按实际账户锁定费用。 |
| 已向主通道提交，结果未知 | 原单固定在原账户查证，后续新单进入 60 秒备用期。上游返回限流也会触发新单备用期。 |
| 运营恢复，或冷却到期 | 下一笔符合条件的新单探测主通道，其他新单仍走备用。主通道有明确响应后恢复；探测发生故障时继续冷却。 |
| 付款人未扫码或放弃 | 不计入通道提交故障。已出码、未知或终态单均不自动跨上游重发。 |

在订单详情的时间线可看选路原因。订单 API 返回的 route_snapshot 保存原账户和 selection_reason。旧版本订单可能没有原因字段。单笔沙盒结果不代表上游长期成功率。

平台运营 API 使用 POST /sandbox/ops/merchants/{merchant}/routes/{id}/traffic。JSON 正文为 {"primary_paused":true} 或 {"primary_paused":false}。控制仅作用于生效且已配置备用的路由；操作留有审计记录。线上静态演示为只读，自部署社区沙盒可执行操作。

[查看只读路由演示](https://ancientboy.github.io/flowxpay-community/?workspace=operator&page=routing&lang=zh-CN)

## English

In the platform console, open the merchant's Collection routing table. Activate a primary and a backup for the same site and payment capability. Pause primary traffic to send eligible new orders to the backup. Resume with one probe; other new orders stay on backup until the primary responds. An interrupted probe can be replaced after its 60-second lease. Actual account selection and the reason are available in each new order's route snapshot and timeline.

Account-scoped credentials retain their original permissions. A saturated local primary can yield a fresh order before dispatch. Unknown submissions keep their original order ID and upstream account for reconciliation. The router never repeats a submitted charge on another account automatically. Customer abandonment does not change submission health.

The operator-only traffic endpoint above accepts a desired boolean state. The static online demo is read-only; run the self-hosted sandbox to exercise controls.
