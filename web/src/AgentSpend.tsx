import { useState } from "react";
import { activationGuide } from "./agentActivationGuide";
import { AgentApplications, type AgentApplication } from "./AgentApplications";
import { Dialog } from "./Dialog";
import {
  InventoryForm,
  LoadState,
  WorkspaceTable,
  useWorkspaceData,
} from "./WorkspaceInventoryUI";
import { useLocale } from "./locale";

type Account = {
  id: string;
  provider: string;
  enabled: boolean;
  behavior: string;
  available_minor: number;
};
type Provider = { id: string; rail: string; fee_usd_minor: number };
type Offer = {
  id: string;
  payee: string;
  amount_usd_minor: number;
  card_merchant?: string;
  wallet_destination?: string;
};
type Grant = {
  id: string;
  label: string;
  can_pay: boolean;
  per_order: number;
  monthly: number;
  approval_above: number;
  expires_at: string;
  revoked_at: string | null;
  accounts: string[];
  payees: string[];
  approver: string;
};
type Intent = {
  app_name?: string;
  user_ref?: string;
  id: string;
  order_ref: string;
  grant_id: string;
  payee: string;
  rail: string;
  state: string;
  account_id: string;
  total_usd_minor: number;
  amount_usd_minor: number;
  fee_usd_minor: number;
  selection_policy: string;
  settlement_evidence?: {
    asset: string;
    network: string;
    atomic_amount: number;
    verified: boolean;
  } | null;
  receipt: string | null;
  provider_phase?: string | null;
  refund_receipt: string | null;
  reason: string;
  attempts: {
    id: string;
    account_id: string;
    outcome: string;
    reason: string;
  }[];
};
type Model = {
  applications?: AgentApplication[];
  accounts: Account[];
  providers: Provider[];
  offers: Offer[];
  grants: Grant[];
  intents: Intent[];
};
type Action =
  | { type: "connect" | "grant" | "offer" }
  | { type: "account"; account: Account }
  | { type: "revoke"; grant: Grant }
  | { type: "approve" | "cancel" | "refund"; intent: Intent };
const base = "/sandbox/workspace/agent-pay";
const number = (f: FormData, k: string) => Number(f.get(k));
const field = (f: FormData, k: string) => String(f.get(k) ?? "").trim();
const names: Record<string, [string, string]> = {
  sandbox_card_a: ["模拟发卡商 A", "Sandbox issuer A"],
  sandbox_card_b: ["模拟发卡商 B", "Sandbox issuer B"],
  find_card: ["核对发卡结果", "Checking issued card"],
  issue: ["发卡", "Issuing card"],
  authorize: ["发起授权", "Authorizing"],
  find_auth: ["核对授权", "Checking authorization"],
  clear: ["提交清算", "Submitting clearing"],
  find_clear: ["核对清算", "Checking clearing"],
  paid: ["已核实清算", "Clearing verified"],
  refund: ["提交退款", "Submitting refund"],
  find_refund: ["核对退款", "Checking refund"],
  done: ["已核实退款", "Refund verified"],
  seal: ["关闭已消费卡片", "Closing spent card"],
  find_sealed: ["确认消费卡已关闭", "Verifying spent card closure"],
  close: ["关闭卡片", "Closing card"],
  find_closed: ["核对关卡结果", "Checking card closure"],
  stopped: ["已终止", "Stopped"],
  review: ["需人工核对", "Review needed"],
  lithic_sandbox: ["Lithic 官方沙盒", "Lithic sandbox"],
  sandbox_wallet: ["模拟 USDC 钱包", "Sandbox USDC wallet"],
  normal: ["正常", "Normal"],
  lose_response: ["受理后丢失响应", "Lost response after acceptance"],
  reject_before_accept: ["受理前拒绝", "Reject before acceptance"],
  queued: ["等待执行", "Queued"],
  awaiting_approval: ["待审批", "Awaiting approval"],
  unknown: ["原单查证中", "Checking original attempt"],
  succeeded: ["已支付", "Paid"],
  cancelled: ["已取消", "Cancelled"],
  failed: ["失败", "Failed"],
  refunded: ["已退款", "Refunded"],
  card: ["虚拟卡", "Virtual card"],
  stablecoin: ["测试稳定币", "Test stablecoin"],
  confirm: ["已核对", "Verified"],
  confirmed: ["已核对", "Verified"],
  rejected: ["受理前拒绝", "Rejected before acceptance"],
};
export function AgentSpend({
  token,
  admin,
}: {
  token: string;
  admin: boolean;
}) {
  const { locale } = useLocale();
  const zh = locale === "zh-CN";
  const l = (cn: string, en: string) => (zh ? cn : en);
  const [action, setAction] = useState<Action>();
  const [secret, setSecret] = useState("");
  const [selected, setSelected] = useState<Intent>();
  const [reference, setReference] = useState("");
  const [filter, setFilter] = useState("");
  const state = useWorkspaceData<Model>(
    base + (filter ? "?order_ref=" + encodeURIComponent(filter) : ""),
    token,
  );
  const text = (key: string) => names[key]?.[zh ? 0 : 1] ?? key;
  const money = (minor: number) =>
    new Intl.NumberFormat(locale, {
      style: "currency",
      currency: "USD",
    }).format(minor / 100);
  const close = () => setAction(undefined);
  const done = () => {
    close();
    state.refresh();
  };
  return (
    <LoadState state={state} label={l("Agent 支付", "Agent payments")}>
      {(data) => {
        const form = { token, close, created: done };
        return (
          <>
            <section className="workspace-panel">
              <div className="heading panel-heading">
                <h2>{l("付款账户", "Funding accounts")}</h2>
                {admin && (
                  <button
                    className="primary"
                    onClick={() => setAction({ type: "connect" })}
                  >
                    {l("连接付款方式", "Connect payment method")}
                  </button>
                )}
              </div>
              <p className="muted">
                {l(
                  "社区沙盒使用独立测试余额，以美元核算预算。",
                  "The sandbox uses separate test balances and USD budgets.",
                )}
              </p>
              <p><a href={activationGuide(zh)}>{l("发卡通道开通与 API 接入指南", "Card issuing activation and API guide")}</a></p>
              {data.accounts.length === 0 ? (
                <p>
                  {l("尚未连接付款账户。", "No funding accounts connected.")}
                </p>
              ) : (
                <WorkspaceTable
                  label={l("资金账户", "Funding")}
                  columns={[
                    l("服务商", "Provider"),
                    l("可用余额", "Available"),
                    l("状态", "Status"),
                    l("操作", "Action"),
                  ]}
                >
                  {data.accounts.map((a) => (
                    <tr key={a.id}>
                      <td>
                        {text(a.provider)}
                        <br />
                        <small>{a.id}</small>
                      </td>
                      <td>{money(a.available_minor)}</td>
                      <td>
                        {a.enabled ? text(a.behavior) : l("已停用", "Disabled")}
                      </td>
                      <td>
                        {admin && (
                          <button
                            className="secondary"
                            onClick={() =>
                              setAction({ type: "account", account: a })
                            }
                          >
                            {l("设置", "Settings")}
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </WorkspaceTable>
              )}
            </section>
            <AgentApplications token={token} admin={admin} applications={data.applications ?? []} accounts={data.accounts.filter(a=>a.enabled).map(a=>({id:a.id,name:text(a.provider)}))} payees={[...new Set(data.offers.map(o=>o.payee))]} refresh={state.refresh}/>
            <section className="workspace-panel">
              <div className="heading panel-heading">
                <h2>{l("支付授权", "Spending grants")}</h2>
                {admin && (
                  <button
                    className="primary"
                    disabled={!data.accounts.some((a) => a.enabled)}
                    onClick={() => setAction({ type: "grant" })}
                  >
                    {l("创建支付授权", "Create spending grant")}
                  </button>
                )}
              </div>
              <WorkspaceTable
                label={l("授权", "Grants")}
                columns={[
                  l("用途", "Purpose"),
                  l("单笔 / 月度", "Per order / month"),
                  l("到期", "Expires"),
                  l("操作", "Action"),
                ]}
              >
                {data.grants.map((g) => (
                  <tr key={g.id}>
                    <td>
                      {g.label}
                      <br />
                      <small>
                        {g.can_pay
                          ? l("可付款", "Spend enabled")
                          : l("只读", "Read only")}{" "}
                        · {g.payees.join(", ")}
                      </small>
                    </td>
                    <td>
                      {money(g.per_order)} / {money(g.monthly)}
                    </td>
                    <td>{new Date(g.expires_at).toLocaleString(locale)}</td>
                    <td>
                      {g.revoked_at
                        ? l("已撤销", "Revoked")
                        : admin && (
                            <button
                              className="secondary"
                              onClick={() =>
                                setAction({ type: "revoke", grant: g })
                              }
                            >
                              {l("撤销", "Revoke")}
                            </button>
                          )}
                    </td>
                  </tr>
                ))}
              </WorkspaceTable>
            </section>
            <section className="workspace-panel">
              <div className="heading panel-heading">
                <h2>{l("支出记录", "Purchases")}</h2>
                <button className="secondary" onClick={state.refresh}>
                  {l("刷新", "Refresh")}
                </button>
              </div>
              <form
                className="header-actions"
                onSubmit={(e) => {
                  e.preventDefault();
                  setFilter(reference.trim());
                }}
              >
                <input
                  aria-label={l("完整业务单号", "Exact order reference")}
                  value={reference}
                  placeholder={l("完整业务单号", "Exact order reference")}
                  onChange={(e) => setReference(e.target.value)}
                />
                <button className="secondary">{l("查询", "Find")}</button>
              </form>
              <WorkspaceTable
                label={l("最近支出", "Recent purchases")}
                columns={[
                  l("订单 / 收款方", "Order / payee"),
                  l("含费总额", "Total with fees"),
                  l("状态", "Status"),
                  l("操作", "Action"),
                ]}
              >
                {data.intents.map((i) => (
                  <tr key={i.id}>
                    <td>
                      {i.order_ref}
                      <br />
                      <small>{i.payee}</small>
                      {i.app_name && <div className="muted small">{i.app_name} · {i.user_ref}</div>}
                    </td>
                    <td>{money(i.total_usd_minor)}</td>
                    <td>
                      {text(i.state)}
                      {i.reason === "lithic_refund_pending" && (
                        <small> · {l("退款核对中", "Verifying refund")}</small>
                      )}
                    </td>
                    <td>
                      <div className="header-actions">
                        <button
                          className="secondary"
                          onClick={() => setSelected(i)}
                        >
                          {l("详情", "Details")}
                        </button>
                        {admin && i.state === "awaiting_approval" && (
                          <button
                            className="primary"
                            onClick={() =>
                              setAction({ type: "approve", intent: i })
                            }
                          >
                            {l("批准", "Approve")}
                          </button>
                        )}
                        {admin &&
                          ["awaiting_approval", "queued"].includes(i.state) && (
                            <button
                              className="secondary"
                              onClick={() =>
                                setAction({ type: "cancel", intent: i })
                              }
                            >
                              {l("取消", "Cancel")}
                            </button>
                          )}
                        {admin && !i.reason && i.state === "succeeded" && (
                          <button
                            className="secondary"
                            onClick={() =>
                              setAction({ type: "refund", intent: i })
                            }
                          >
                            {l("沙盒退款", "Sandbox refund")}
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </WorkspaceTable>
            </section>
            <section className="workspace-panel">
              <div className="heading panel-heading">
                <h2>{l("已核定的沙盒商品", "Verified sandbox offers")}</h2>
                {admin && (
                  <button
                    className="secondary"
                    onClick={() => setAction({ type: "offer" })}
                  >
                    {l("登记商品", "Register offer")}
                  </button>
                )}
              </div>
              <WorkspaceTable
                label={l("商品", "Offers")}
                columns={[
                  l("商品 / 收款方", "Offer / payee"),
                  l("价格", "Price"),
                  l("支付方式", "Rails"),
                ]}
              >
                {data.offers.map((o) => (
                  <tr key={o.id}>
                    <td>
                      {o.id} · {o.payee}
                    </td>
                    <td>{money(o.amount_usd_minor)}</td>
                    <td>
                      {[
                        o.card_merchant && text("card"),
                        o.wallet_destination && text("stablecoin"),
                      ]
                        .filter(Boolean)
                        .join(" / ")}
                    </td>
                  </tr>
                ))}
              </WorkspaceTable>
            </section>
            {action?.type === "connect" && (
              <InventoryForm
                {...form}
                path={base + "/accounts"}
                title={l("连接付款方式", "Connect payment method")}
              >
                <label>
                  {l("模拟服务商", "Sandbox provider")}
                  <select name="provider" required>
                    {data.providers.map((p) => (
                      <option key={p.id} value={p.id}>
                        {text(p.id)} · {money(p.fee_usd_minor)}
                      </option>
                    ))}
                  </select>
                </label>
              </InventoryForm>
            )}
            {action?.type === "account" && (
              <InventoryForm
                {...form}
                path={base + "/accounts/" + action.account.id}
                title={text(action.account.provider)}
                submitLabel="Save"
                payload={(f) => ({
                  enabled: f.has("enabled"),
                  behavior: field(f, "behavior"),
                })}
              >
                <label>
                  <input
                    name="enabled"
                    type="checkbox"
                    defaultChecked={action.account.enabled}
                  />
                  {l("允许新付款", "Accept new purchases")}
                </label>
                <label>
                  {l("沙盒场景", "Sandbox scenario")}
                  <select
                    name="behavior"
                    defaultValue={action.account.behavior}
                  >
                    {(action.account.provider === "lithic_sandbox"
                      ? ["normal"]
                      : ["normal", "lose_response", "reject_before_accept"]
                    ).map((k) => (
                      <option key={k} value={k}>
                        {text(k)}
                      </option>
                    ))}
                  </select>
                </label>
              </InventoryForm>
            )}
            {action?.type === "offer" && (
              <InventoryForm
                {...form}
                path={base + "/offers"}
                title={l("登记沙盒商品", "Register sandbox offer")}
                payload={(f) => ({
                  id: field(f, "id"),
                  payee: field(f, "payee"),
                  amount_usd_minor: number(f, "amount"),
                  card_merchant: field(f, "card"),
                  wallet_destination: field(f, "wallet"),
                })}
              >
                <label>
                  {l("商品编号", "Offer ID")}
                  <input name="id" required />
                </label>
                <label>
                  {l("收款方编号", "Payee ID")}
                  <input name="payee" required />
                </label>
                <label>
                  {l("金额（美分）", "Price (USD cents)")}
                  <input type="number" min="1" name="amount" required />
                </label>
                <label>
                  {l("模拟卡商户号", "Sandbox card merchant ID")}
                  <input name="card" placeholder="sandbox-mid-…" />
                </label>
                <label>
                  {l("模拟 USDC 地址", "Sandbox USDC destination")}
                  <input name="wallet" placeholder="sandbox:usdc:…" />
                </label>
              </InventoryForm>
            )}
            {action?.type === "grant" && (
              <InventoryForm<{ secret: string }>
                token={token}
                close={close}
                created={(v) => {
                  done();
                  setSecret(v?.secret ?? "");
                }}
                path={base + "/grants"}
                title={l("创建支付授权", "Create spending grant")}
                payload={(f) => ({
                  label: field(f, "label"),
                  accounts: f.getAll("accounts"),
                  payees: f.getAll("payees"),
                  per_order: number(f, "per"),
                  monthly: number(f, "month"),
                  approval_above: number(f, "approval"),
                  can_pay: f.has("pay"),
                  approver: field(f, "approver"),
                  expires_at: new Date(field(f, "expiry")).toISOString(),
                })}
              >
                <label>
                  {l("授权用途", "Purpose")}
                  <input name="label" required maxLength={100} />
                </label>
                <fieldset>
                  <legend>{l("可用付款账户", "Allowed accounts")}</legend>
                  {data.accounts
                    .filter((a) => a.enabled)
                    .map((a) => (
                      <label key={a.id}>
                        <input name="accounts" type="checkbox" value={a.id} />
                        {text(a.provider)}
                      </label>
                    ))}
                </fieldset>
                <fieldset>
                  <legend>{l("允许的收款方", "Allowed payees")}</legend>
                  {[...new Set(data.offers.map((o) => o.payee))].map((p) => (
                    <label key={p}>
                      <input name="payees" type="checkbox" value={p} />
                      {p}
                    </label>
                  ))}
                </fieldset>
                {(
                  [
                    [
                      "per",
                      l("单笔上限（美分）", "Per-order limit (USD cents)"),
                      1,
                    ],
                    [
                      "month",
                      l(
                        "每月上限（美分，UTC）",
                        "Monthly limit (USD cents, UTC)",
                      ),
                      1,
                    ],
                    [
                      "approval",
                      l(
                        "超过此金额需审批（美分）",
                        "Approval above (USD cents)",
                      ),
                      0,
                    ],
                  ] as const
                ).map(([key, label, min]) => (
                  <label key={key}>
                    {label}
                    <input name={key} type="number" min={min} required />
                  </label>
                ))}
                <label>
                  {l(
                    "指定审批管理员 ID（可选）",
                    "Approver administrator ID (optional)",
                  )}
                  <input name="approver" />
                </label>
                <label>
                  {l("到期时间（本地时间）", "Expiry (local time)")}
                  <input type="datetime-local" name="expiry" required />
                </label>
                <label>
                  <input type="checkbox" name="pay" />
                  {l("允许提交付款", "Allow payment submission")}
                </label>
              </InventoryForm>
            )}
            {action?.type === "revoke" && (
              <InventoryForm
                {...form}
                title={l("撤销授权", "Revoke grant")}
                submitLabel="Revoke"
                path={base + "/grants/" + action.grant.id + "/revoke"}
              >
                <p>
                  {action.grant.label} ·{" "}
                  {l(
                    "尚未提交上游的付款会取消。",
                    "Unsubmitted purchases will be cancelled.",
                  )}
                </p>
              </InventoryForm>
            )}
            {action && "intent" in action && (
              <InventoryForm
                {...form}
                title={text(
                  action.type === "refund"
                    ? "refunded"
                    : action.type === "approve"
                      ? "awaiting_approval"
                      : "cancelled",
                )}
                submitLabel="Confirm"
                path={base + "/intents/" + action.intent.id + "/" + action.type}
              >
                <p>
                  {action.intent.order_ref} · {action.intent.payee} ·{" "}
                  {money(action.intent.total_usd_minor)}
                </p>
              </InventoryForm>
            )}
            {secret && (
              <Dialog
                title={l(
                  "一次性显示的支付授权密钥",
                  "One-time spending credential",
                )}
                close={() => setSecret("")}
              >
                <p>
                  {l(
                    "保存到外部应用的服务端凭据配置。",
                    "Save this in the external application's server credential configuration.",
                  )}
                </p>
                <code className="wrap">{secret}</code>
              </Dialog>
            )}
            {selected && (
              <Dialog
                title={selected.order_ref}
                close={() => setSelected(undefined)}
              >
                <dl>
                  {Object.entries({
                    ID: selected.id,
                    [l("授权", "Grant")]: selected.grant_id,
                    [l("账户", "Account")]: selected.account_id,
                    [l("路由偏好", "Routing policy")]:
                      selected.selection_policy,
                    [l("费用", "Fee")]: money(selected.fee_usd_minor),
                    [l("回执", "Receipt")]: selected.receipt,
                    [l("退款凭证", "Refund receipt")]: selected.refund_receipt,
                    ...(selected.provider_phase
                      ? {
                          [l("上游步骤", "Issuer step")]: text(
                            selected.provider_phase,
                          ),
                        }
                      : {}),
                    [l("结算证明", "Settlement proof")]:
                      selected.settlement_evidence
                        ? (selected.settlement_evidence.asset === "USDC-test"
                            ? (
                                selected.settlement_evidence.atomic_amount /
                                1_000_000
                              ).toFixed(6) + " USDC-test"
                            : money(
                                selected.settlement_evidence.atomic_amount,
                              )) +
                          " · " +
                          selected.settlement_evidence.network
                        : null,
                    [l("处理原因", "Reason")]: selected.reason,
                  }).map(([k, v]) => (
                    <div key={k}>
                      <dt>{k}</dt>
                      <dd className="wrap">{v || "—"}</dd>
                    </div>
                  ))}
                </dl>
                {selected.attempts.map((a) => (
                  <p className="wrap" key={a.id}>
                    {a.account_id} · {text(a.outcome)} · {a.reason}
                  </p>
                ))}
              </Dialog>
            )}
          </>
        );
      }}
    </LoadState>
  );
}
