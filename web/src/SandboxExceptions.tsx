import { useLocale } from "./locale";
import { LoadState, WorkspaceTable, useWorkspaceData } from "./WorkspaceInventoryUI";
import { OrderTime, useOrderClock } from "./OrderContext";
import { platformAPI } from "./platformEnvironment";

type Item = { kind: "pending" | "notification" | "statement"; merchant_id: string; direction: string;
  reference: string; order_id?: string; currency: string; amount: string; at: string; detail: string };

export function SandboxExceptions({ token, merchant, openOrder }: {token: string; merchant: string;
  openOrder: (order: {direction: "payout" | "collection"; reference: string}) => void}) {
  const {locale, exactMoney} = useLocale();
  const zh = locale === "zh-CN";
  const now = useOrderClock();
  const state = useWorkspaceData<Item[]>(platformAPI + "/order-exceptions?" + new URLSearchParams({merchant}), token);
  const title = zh ? "待核查订单与账单" : "Orders and statements to investigate";
  const labels = zh ? ["待办","商户","订单 / 凭证","原单或账单金额","记录时间"] : ["Issue","Merchant","Order / evidence","Order or statement amount","Recorded"];
  const reasons: Record<string,string> = {failed:"投递失败",pending:"待投递",unconfigured:"未配置通知地址",missing:"未匹配订单",ambiguous:"匹配到多单",net_amount_mismatch:"净额与毛额减手续费不符",amount_mismatch:"金额不符",status_mismatch:"状态不符"};
  return <section className="workspace-panel"><div className="heading"><h2>{title}</h2>
    <button type="button" className="secondary" onClick={state.reload}>{zh ? "刷新" : "Refresh"}</button></div>
    <LoadState label={title} state={state}>{items => items.length ? <>
      <p className="muted small">{zh ? "按等待时间展示最早的 100 条。待确认订单和待投递通知超过 5 分钟后列入。" : "Oldest 100 first. Pending orders and deliveries appear after five minutes."}</p>
      <WorkspaceTable label={title} columns={labels}>{items.map(item => {
        const kind = item.kind === "pending" ? (zh ? "沿原通道查单" : "Check original channel") : item.kind === "notification" ? (zh ? "核对商户通知" : "Check delivery") : (zh ? "核对上游账单" : "Review statement");
        const direction = item.direction;
        return <tr key={[item.kind,item.merchant_id,item.direction,item.reference].join("|")}><td>{kind}{item.kind !== "pending" && <small className="muted"> · {zh ? reasons[item.detail] ?? item.detail : item.detail.replaceAll("_"," ")}</small>}</td>
          <td>{item.merchant_id}</td><td className="wrap">{item.order_id && (direction === "payout" || direction === "collection")
            ? <button className="text-button" onClick={() => openOrder({direction,reference:item.order_id!})}>{item.order_id}</button> : item.order_id}
            {item.reference !== item.order_id && <div>{item.reference}</div>}</td><td>{exactMoney(item.amount,item.currency,false)}</td><td><OrderTime at={item.at} now={now} /></td></tr>;
      })}</WorkspaceTable></> : <p>{zh ? "当前没有待核查记录。" : "No outstanding exceptions."}</p>}</LoadState>
  </section>;
}
