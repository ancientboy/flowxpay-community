import { useEffect, useRef, useState, type FormEvent } from "react";
import { useLocale } from "./locale";
import { Dialog } from "./Dialog";
import {
  Details,
  LoadState,
  useWorkspaceData,
  WorkspaceTable,
} from "./WorkspaceInventoryUI";

const base = "/sandbox/workspace/agent-pay/billing";
type Entry = {
  entry_id: string;
  booked_at: string | null;
  kind: string;
  intent_id: string;
  order_ref: string;
  app_name: string;
  user_ref: string;
  payee: string;
  purchase_minor: number;
  fee_minor: number;
  refund_minor: number;
  net_minor: number;
  hold_delta_minor: number;
  receipt: string;
};
type Summary = {
  purchase_count: number;
  refund_count: number;
  purchase_minor: number;
  fee_minor: number;
  refund_minor: number;
  net_minor: number;
  closing_hold_minor: number | null;
  possible_undated_purchases: number;
};
type Page = {
  period: string;
  snapshot: string;
  next_before?: string;
  summary: Summary;
  entries: Entry[];
  applications?: { id: string; name: string }[];
};
type Order = {
  id: string;
  order_ref: string;
  app_name: string | null;
  user_ref: string | null;
  state: string;
  rail: string;
  account_id: string;
  payee: string;
  total_minor: number;
  receipt: string | null;
  refund_receipt: string | null;
  reason: string;
  created_at: string;
  updated_at: string;
};
const isDemo = import.meta.env.MODE === "community-demo";
const labels: Record<string, [string, string]> = {
  reserve: ["预占", "Reserved"],
  adjust: ["调整占款", "Hold adjustment"],
  release: ["释放占款", "Released"],
  purchase: ["消费确认", "Purchase"],
  refund: ["退款确认", "Refund"],
  opening_hold: ["迁移时占款", "Opening hold"],
  succeeded: ["已成功", "Succeeded"],
  refunded: ["已退款", "Refunded"],
  queued: ["排队中", "Queued"],
  unknown: ["待确认", "Unconfirmed"],
  awaiting_approval: ["待审批", "Awaiting approval"],
  cancelled: ["已取消", "Cancelled"],
  failed: ["已失败", "Failed"],
};
export function AgentBilling({ token }: { token: string }) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const current = new Date().toISOString().slice(0, 7);
  const [filters, setFilters] = useState({
    period: isDemo ? "2026-11" : current,
    app_id: "",
    user_ref: "",
  });
  const [apps, setApps] = useState<Page["applications"]>([]);
  const [undated, setUndated] = useState(false);
  const [revision, setRevision] = useState(0);
  function apply(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    setFilters({
      period: undated ? "undated" : String(data.get("period")),
      app_id: String(data.get("app_id") || ""),
      user_ref: String(data.get("user_ref") || "").trim(),
    });
    setRevision((n) => n + 1);
  }
  const query = new URLSearchParams(filters);
  if (!filters.user_ref) query.delete("user_ref");
  if (!filters.app_id) query.delete("app_id");
  return (
    <>
      <section className="workspace-panel">
        <form className="overview-filters" onSubmit={apply}>
          <label>
            {zh ? "账期（UTC）" : "Period (UTC)"}
            <input
              type="month"
              name="period"
              required
              disabled={undated}
              max={current}
              defaultValue={isDemo ? "2026-11" : current}
            />
          </label>
          <label>
            {zh ? "产品应用" : "Application"}
            <select name="app_id">
              <option value="">{zh ? "全部产品" : "All applications"}</option>
              {apps?.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            {zh ? "用户编号" : "User reference"}
            <input
              name="user_ref"
              maxLength={80}
              placeholder={zh ? "全部用户" : "All users"}
            />
          </label>
          <label>
            <input
              type="checkbox"
              checked={undated}
              onChange={(e) => setUndated(e.target.checked)}
            />
            {zh ? "历史待归期" : "Undated history"}
          </label>
          <button className="primary">
            {zh ? "查询账单" : "View statement"}
          </button>
        </form>
      </section>
      <BillingPeriod
        key={query.toString() + "/" + revision}
        query={query.toString()}
        token={token}
        onApps={setApps}
      />
    </>
  );
}
function BillingPeriod({
  query,
  token,
  onApps,
}: {
  query: string;
  token: string;
  onApps: (apps: Page["applications"]) => void;
}) {
  const [cursors, setCursors] = useState<string[]>([""]);
  const [snapshot, setSnapshot] = useState("");
  const params = new URLSearchParams(query);
  if (snapshot) params.set("snapshot", snapshot);
  if (cursors.at(-1)) params.set("before", cursors.at(-1)!);
  return (
    <BillRows
      key={params.toString()}
      query={query}
      url={base + "?" + params}
      token={token}
      onApps={onApps}
      back={
        cursors.length > 1 ? () => setCursors((c) => c.slice(0, -1)) : undefined
      }
      next={(page) => {
        if (page.next_before) {
          setSnapshot(page.snapshot);
          setCursors((c) => [...c, page.next_before!]);
        }
      }}
    />
  );
}
function BillRows({
  query,
  url,
  token,
  back,
  next,
  onApps,
}: {
  query: string;
  url: string;
  token: string;
  back?: () => void;
  next: (p: Page) => void;
  onApps: (apps: Page["applications"]) => void;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const l = (cn: string, en: string) => (zh ? cn : en);
  const state = useWorkspaceData<Page>(url, token);
  const [order, setOrder] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const activeExport = useRef<AbortController | null>(null);
  useEffect(() => () => activeExport.current?.abort(), []);
  useEffect(() => {
    if (state.data) onApps(state.data.applications ?? []);
  }, [state.data, onApps]);
  const money = (n: number) =>
    new Intl.NumberFormat(locale, {
      style: "currency",
      currency: "USD",
    }).format(n / 100);
  const display = (s: string) => labels[s]?.[zh ? 0 : 1] ?? s;
  async function download(p: Page) {
    if (activeExport.current) return;
    const controller = new AbortController();
    activeExport.current = controller;
    setBusy(true);
    setError("");
    try {
      const parts: BlobPart[] = ["\ufeff"];
      const params = new URLSearchParams(query);
      params.set("snapshot", p.snapshot);
      params.set("limit", "500");
      params.set("format", "csv");
      let prev = "";
      do {
        if (prev) params.set("before", prev);
        const response = isDemo
          ? (await import("./demo/agentBilling")).demoCSV(params)
          : await fetch(base + "?" + params, {
              headers: { Authorization: "Bearer " + token },
              cache: "no-store",
              signal: controller.signal,
            });
        if (
          !response.ok ||
          response.headers.get("X-Bill-Snapshot") !== p.snapshot
        )
          throw Error(
            l(
              "导出中断，请重新导出本期账单。",
              "Export interrupted. Retry this statement.",
            ),
          );
        const text = await response.text();
        parts.push(prev ? text.slice(text.indexOf("\n") + 1) : text);
        const following = response.headers.get("X-Next-After") ?? "";
        if (following && prev && BigInt(following) >= BigInt(prev))
          throw Error(l("分页游标无效", "Invalid export cursor"));
        prev = following;
      } while (prev);
      const link = document.createElement("a");
      const href = URL.createObjectURL(
        new Blob(parts, { type: "text/csv;charset=utf-8" }),
      );
      link.href = href;
      link.download = "agent-bill-" + p.period + ".csv";
      link.click();
      window.setTimeout(() => URL.revokeObjectURL(href), 1000);
    } catch (e) {
      if (!controller.signal.aborted)
        setError(
          e instanceof Error ? e.message : l("导出失败", "Export failed"),
        );
    } finally {
      activeExport.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return (
    <LoadState state={state} label={l("Agent 账单", "Agent statement")}>
      {(p) => {
        const s = p.summary;
        return (
          <>
            <section className="workspace-panel">
              <div className="heading panel-heading">
                <h2>
                  {p.period === "undated"
                    ? l("历史待归期", "Undated history")
                    : p.period + " · USD"}
                </h2>
                <button
                  className="secondary"
                  disabled={busy}
                  onClick={() => void download(p)}
                >
                  {busy
                    ? l("正在导出…", "Exporting…")
                    : l("导出全部明细 CSV", "Export all entries (CSV)")}
                </button>
              </div>
              <div className="overview-metrics platform-metrics">
                {[
                  [l("消费本金", "Purchases"), money(s.purchase_minor)],
                  [
                    l("通道费（沙盒）", "Channel fees (sandbox)"),
                    money(s.fee_minor),
                  ],
                  [l("已确认退款", "Confirmed refunds"), money(s.refund_minor)],
                  [l("净支出", "Net spending"), money(s.net_minor)],
                  [
                    l("期末占款", "Closing holds"),
                    s.closing_hold_minor === null
                      ? "—"
                      : money(s.closing_hold_minor),
                  ],
                ].map(([k, v]) => (
                  <div key={k} className="metric">
                    <span>{k}</span>
                    <strong>{v}</strong>
                  </div>
                ))}
              </div>
              <p className="muted small">
                {l("成功消费", "Purchases")} {s.purchase_count} ·{" "}
                {l("退款", "Refunds")} {s.refund_count} ·{" "}
                {l(
                  "本月占款截至查询快照，历史月份截至 UTC 月末。",
                  "Current-month holds are measured at the snapshot. Past months close at UTC month-end.",
                )}
              </p>
              {s.possible_undated_purchases > 0 && (
                <p role="status">
                  {l(
                    "本期可能涉及缺少原消费确认时间的历史订单，请核对「历史待归期」。",
                    "Some legacy purchases may belong to this period. Review Undated history.",
                  )}{" "}
                  ({s.possible_undated_purchases})
                </p>
              )}
              {p.period !== "undated" && s.closing_hold_minor === null && (
                <p>
                  {l(
                    "旧数据缺少本期完整的占款变更记录。",
                    "The legacy data does not contain a complete hold history for this month.",
                  )}
                </p>
              )}
              {error && <p role="alert">{error}</p>}
            </section>
            <section className="workspace-panel">
              <h2>{l("账单明细", "Statement entries")}</h2>
              {p.entries.length ? (
                <WorkspaceTable
                  label={l("账单明细", "Statement entries")}
                  columns={[
                    l("入账时间 · UTC", "Booked · UTC"),
                    l("原单 / 用户", "Order / user"),
                    l("类型", "Entry"),
                    l("产品 / 收款方", "Product / payee"),
                    l("净支出", "Net spending"),
                    l("占款变动", "Hold change"),
                  ]}
                >
                  {p.entries.map((e) => (
                    <tr key={e.entry_id}>
                      <td>
                        {e.booked_at
                          ? new Date(e.booked_at)
                              .toISOString()
                              .slice(0, 19)
                              .replace("T", " ")
                          : l("待归期", "Undated")}
                      </td>
                      <td>
                        <button
                          className="text-button"
                          onClick={() => setOrder(e.intent_id)}
                        >
                          {e.order_ref}
                        </button>
                        <div className="small muted">{e.user_ref}</div>
                      </td>
                      <td>{display(e.kind)}</td>
                      <td>
                        {e.app_name ||
                          l("商户直接授权", "Direct merchant grant")}
                        <div className="muted small">{e.payee}</div>
                      </td>
                      <td>{money(e.net_minor)}</td>
                      <td>{money(e.hold_delta_minor)}</td>
                    </tr>
                  ))}
                </WorkspaceTable>
              ) : (
                <p className="muted">
                  {l(
                    "当前筛选下没有入账记录。",
                    "No entries match these filters.",
                  )}
                </p>
              )}
              {(back || p.next_before) && (
                <div className="header-actions">
                  <button className="secondary" disabled={!back} onClick={back}>
                    {l("上一页", "Previous")}
                  </button>
                  <button
                    className="secondary"
                    disabled={!p.next_before}
                    onClick={() => next(p)}
                  >
                    {l("下一页", "Next")}
                  </button>
                </div>
              )}
            </section>
            {order && (
              <BillOrder token={token} id={order} close={() => setOrder("")} />
            )}
          </>
        );
      }}
    </LoadState>
  );
}
function BillOrder({
  id,
  token,
  close,
}: {
  id: string;
  token: string;
  close: () => void;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const state = useWorkspaceData<Order>(
    base + "/orders/" + encodeURIComponent(id),
    token,
  );
  return (
    <Dialog
      drawer
      title={zh ? "原始消费订单" : "Original purchase"}
      close={close}
    >
      <LoadState state={state} label={id}>
        {(o) => (
          <Details
            fields={[
              [zh ? "业务单号" : "Order reference", o.order_ref],
              [zh ? "消费 ID" : "Purchase ID", o.id],
              [
                zh ? "当前状态" : "Current status",
                labels[o.state]?.[zh ? 0 : 1] ?? o.state,
              ],
              [zh ? "产品" : "Application", o.app_name ?? "—"],
              [zh ? "用户" : "User", o.user_ref ?? "—"],
              [zh ? "付款账户" : "Funding account", o.account_id],
              [zh ? "收款方" : "Payee", o.payee],
              [
                zh ? "原单含费金额" : "Original total",
                new Intl.NumberFormat(locale, {
                  style: "currency",
                  currency: "USD",
                }).format(o.total_minor / 100),
              ],
              [zh ? "消费回执" : "Purchase receipt", o.receipt ?? "—"],
              [zh ? "退款回执" : "Refund receipt", o.refund_receipt ?? "—"],
            ]}
          />
        )}
      </LoadState>
    </Dialog>
  );
}
