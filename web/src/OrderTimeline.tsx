import { useLocale } from "./locale";
import { LoadState, useWorkspaceData } from "./WorkspaceInventoryUI";
import { platformAPI } from "./platformEnvironment";

export interface OrderTrace {
  created_at: string; status: string; account_id?: string; channel_id?: string; route_change_id?: string; fallback_from?: string; selection_reason?: string;
  reviewed_at?: string; submitted_at?: string; paid_at?: string;
  callbacks: { id: string; received_at: string; outcome: string; replay_conflict_at?: string }[];
  notifications: { id: string; created_at: string; event_type?: string; state: string; attempts: number; delivered_at?: string;
    recent_attempts?: {attempt: number; finished_at: string; outcome: string; http_status: number | null}[] }[];
}

export function OrderTimeline({ id, payout, token }: { id: string; payout: boolean; token: string }) {
  const { locale, dateTime } = useLocale();
  const l = (zh: string, en: string) => locale === "zh-CN" ? zh : en;
  const title = l("订单处理时间线", "Order timeline");
  const state = useWorkspaceData<OrderTrace>(platformAPI + "/order-timeline/" + (payout ? "payout/" : "collection/") + encodeURIComponent(id), token);
  const outcomes: Record<string,string> = {
    applied: l("已应用", "Applied"), ignored: l("未变更状态", "No state change"),
    terminal_conflict: l("终态冲突", "Conflicting terminal state"),
  };
  const delivery: Record<string,string> = {
    pending: l("待投递", "Pending delivery"), delivered: l("已收到 HTTP 2xx", "HTTP 2xx received"),
    failed: l("投递失败", "Delivery failed"), unconfigured: l("未配置接收地址", "Endpoint unconfigured"),
  };
  return <section className="order-timeline" aria-label={title}>
    <h3>{title}</h3>
    <LoadState state={state} label={title}>{trace => {
      const events: { key: string; at: string; title: string; detail?: string }[] = [];
      function add(key: string, at: string | undefined, title: string, detail?: string) {
        if (at) events.push({key, at, title, detail});
      }
      add("created", trace.created_at, l("平台创建订单", "Order created"));
      if (trace.account_id || trace.channel_id) {
        const reasons: Record<string, string> = {
          default_account: l("默认账户", "Default account"), configured_primary: l("已配置主通道", "Configured primary"),
          operator_pause: l("运营暂停主通道新单", "Primary paused by operator"), primary_capacity: l("主通道新单限流", "Primary admission limit"),
          primary_cooldown: l("主通道故障冷却", "Primary cooldown"), recovery_probe: l("主通道恢复试单", "Primary recovery probe"),
        };
        const fields = [trace.selection_reason && reasons[trace.selection_reason], trace.fallback_from && l("原主通道 ", "Primary account ") + trace.fallback_from, trace.channel_id, trace.account_id, trace.route_change_id && l("路由变更单 ", "Route change ") + trace.route_change_id];
        add("route", trace.created_at, l("原单通道记录", "Original route recorded"), fields.filter(Boolean).join(" · "));
      }
      add("review", trace.reviewed_at, l("人工审核已记录", "Manual review recorded"));
      add("submitted", trace.submitted_at, l("已提交至沙盒通道", "Submitted to sandbox channel"));
      for (const event of trace.callbacks) {
        add("cb-" + event.id, event.received_at, l("收到上游回调", "Upstream callback received"), (outcomes[event.outcome] ?? event.outcome) + " · " + event.id);
        add("conflict-" + event.id, event.replay_conflict_at, l("检测到同一事件内容冲突", "Conflicting replay detected"), event.id);
      }
      add("paid", trace.paid_at, l("平台记录收款成功", "Payment recorded as paid"));
      for (const notice of trace.notifications) {
        const status = delivery[notice.state] ?? notice.state;
        let details = (notice.event_type ? notice.event_type + " · " : "") + l("当前投递状态：", "Current delivery status: ") + status + " · " + l("尝试次数 ", "Attempts ") + notice.attempts + " · " + notice.id;
        if (notice.state === "delivered" && !notice.delivered_at) details += " · " + l("签收时间未记录", "Acknowledgement time unavailable");
        add("notice-" + notice.id, notice.created_at, l("平台生成商户通知", "Merchant notification created"), details);
        for (const attempt of notice.recent_attempts ?? []) {
          const reasons: Record<string, string> = {timeout: l("请求超时", "Request timed out"), transport_error: l("连接失败", "Transport error"), request_error: l("请求构建失败", "Request setup failed")};
          const result = attempt.http_status != null ? "HTTP " + attempt.http_status : (reasons[attempt.outcome] ?? attempt.outcome);
          add("attempt-" + notice.id + "-" + attempt.attempt, attempt.finished_at,
            l("通知投递 #", "Delivery attempt #") + attempt.attempt + " · " + result, notice.id);
        }
        add("ack-" + notice.id, notice.delivered_at, l("商户通知端点返回成功", "Merchant endpoint acknowledged delivery"), notice.id);
      }
      events.sort((a,b) => Date.parse(a.at) - Date.parse(b.at));
      return <>
        <ol>{events.map(e => <li key={e.key}><strong>{e.title}</strong><time dateTime={e.at}>{dateTime(e.at)}</time>
          {e.detail && <small>{e.detail}</small>}</li>)}</ol>
        {(!trace.account_id && !trace.channel_id) && <p>{l("原单通道未记录。", "Original route unavailable.")}</p>}
        {!trace.callbacks.length && <p>{l("暂无上游回调记录。", "No upstream callback recorded.")}</p>}
        {!trace.notifications.length && <p>{l("暂无商户通知记录。", "No merchant notification recorded.")}</p>}
        {(trace.callbacks.length >= 20 || trace.notifications.length >= 20) && <p>{l("回调与商户通知各展示最近 20 条。", "Showing up to 20 recent records per event type.")}</p>}
        {trace.status === "pending_confirmation" && <p>{l("上游结果待确认，请沿原通道查单。", "Outcome pending. Check the original order on its original channel.")}</p>}
      </>;
    }}</LoadState>
  </section>;
}
