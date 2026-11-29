import { useRef, useState, type FormEvent } from "react";
import { request } from "./api";
import { useLocale } from "./locale";
import { base, message } from "./WorkspaceAccess";
import { platformAPI } from "./platformEnvironment";
import {
  LoadState,
  useWorkspaceData,
  WorkspaceTable,
} from "./WorkspaceInventoryUI";

async function loadEvidence<T>(
  path: string,
  token?: string,
  init?: RequestInit,
) {
  return { path, value: await request<T>(path, token, init) };
}
function useEvidence<T>(path: string | undefined, token: string) {
  const state = useWorkspaceData(path, token, loadEvidence<T>);
  return {
    ...state,
    data: state.data && state.data.path === path ? state.data.value : undefined,
  };
}
const demo = import.meta.env.MODE === "community-demo";
function useText() {
  const { locale } = useLocale();
  return (zh: string, en: string) => (locale === "zh-CN" ? zh : en);
}

type Key = { id: string; label: string; revoked_at?: string };
export function InsightKeys({ token }: { token: string }) {
  const t = useText();
  const path = base + "/api-keys/insights";
  const state = useEvidence<Key[]>(path, token);
  const [issued, setIssued] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function update(event: FormEvent<HTMLFormElement>, id?: string) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    setError("");
    setBusy(true);
    setIssued("");
    try {
      if (id)
        await request(path + "/" + id + "/revoke", token, {
          method: "POST",
          body: "{}",
        });
      else {
        const key = await request<{ secret: string }>(path, token, {
          method: "POST",
          body: JSON.stringify({ label: fields.get("label") }),
        });
        setIssued(key.secret);
      }
      state.reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="workspace-panel">
      <h2>{t("只读查询密钥", "Read-only insight keys")}</h2>
      <p>
        {t(
          "供财务、客服或 AI 查询本商户余额、订单查证和通知投递记录。",
          "For finance, support or AI to read this merchant’s balances, recovery records and notification deliveries.",
        )}
      </p>
      {!demo && (
        <form onSubmit={(e) => update(e)}>
          <label>
            {t("用途名称", "Purpose")}{" "}
            <input name="label" required maxLength={100} />
          </label>{" "}
          <button disabled={busy}>
            {t("签发只读密钥", "Issue read-only key")}
          </button>
        </form>
      )}
      {issued && (
        <label>
          {t("本次密钥，仅显示一次", "Key shown once")}{" "}
          <input readOnly value={issued} onFocus={(e) => e.target.select()} />
          <button onClick={() => setIssued("")}>{t("隐藏", "Hide")}</button>
        </label>
      )}
      {error && <p role="alert">{error}</p>}
      <LoadState state={state} label={t("只读密钥", "Insight keys")}>
        {(rows) =>
          rows.length ? (
            <ul>
              {rows.map((k) => (
                <li key={k.id}>
                  {k.label} ·{" "}
                  {k.revoked_at ? t("已撤销", "Revoked") : t("启用", "Active")}
                  {!k.revoked_at && !demo && (
                    <form onSubmit={(e) => update(e, k.id)}>
                      <button disabled={busy}>
                        {t("撤销此密钥", "Revoke key")}
                      </button>
                    </form>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p>{t("尚未签发只读密钥。", "No insight keys issued.")}</p>
          )
        }
      </LoadState>
    </section>
  );
}

type Account = { account_id: string; currency: string };
type Journal = {
  opening: string[];
  movement: string[];
  closing: string[];
  coverage_start: string;
  coverage: string;
  matches_live: boolean;
  has_payout_pool: boolean;
  entries: {
    cursor: string;
    reference: string;
    kind: string;
    recorded_at: string;
    available_delta: string;
    reserved_delta: string;
    settlement_held_delta: string;
  }[];
  next_cursor: string | null;
};
function JournalPanel({ path, token }: { path: string; token: string }) {
  const t = useText();
  const { dateTime, exactMoney } = useLocale();
  const accounts = useEvidence<Account[]>(path, token);
  const [index, select] = useState(0);
  const [day, setDay] = useState("");
  const [reference, setReference] = useState("");
  const [cursor, setCursor] = useState("");
  const account = accounts.data?.[index];
  const params = new URLSearchParams({
    account: account?.account_id ?? "",
    currency: account?.currency ?? "",
    day,
  });
  if (cursor) params.set("after", cursor);
  if (reference) params.set("reference", reference);
  const rows = useEvidence<Journal>(
    account ? path + "?" + params : undefined,
    token,
  );
  const cols = [
    t("可用", "Available"),
    t("代付预留", "Payout reserved"),
    t("结算占用", "Settlement held"),
  ];
  const reasons: Record<string, string> = {
    pool_opening: t("余额池期初", "Opening pool balance"),
    settlement_opening: t("结算占用期初", "Opening settlement hold"),
    payout_reserved: t("代付预留", "Reserve payout"),
    payout_succeeded: t("代付成功扣减", "Settle payout"),
    payout_failed: t("代付失败释放", "Release failed payout"),
    settlement_requested: t("发起结算", "Request settlement"),
    settlement_cancelled: t("取消结算", "Cancel settlement"),
    settlement_confirmed: t("确认结算", "Confirm settlement"),
    settlement_pool_reserved: t(
      "结算占用余额池",
      "Reserve pool for settlement",
    ),
    settlement_pool_released: t("结算退回余额池", "Release settlement to pool"),
    account_adjustment: t("账户余额调整", "Account adjustment"),
  };
  const money = (v: string) => exactMoney(v, account!.currency, false);
  return (
    <LoadState state={accounts} label={t("余额账户", "Balance accounts")}>
      {(items) =>
        items.length ? (
          <>
            <label>
              {t("账户与币种", "Account and currency")}{" "}
              <select
                value={index}
                onChange={(e) => {
                  select(Number(e.target.value));
                  setCursor("");
                }}
              >
                {items.map((a, i) => (
                  <option key={a.account_id + a.currency} value={i}>
                    {a.account_id} · {a.currency}
                  </option>
                ))}
              </select>
            </label>{" "}
            <label>
              {t("UTC 日期", "UTC date")}{" "}
              <input
                type="date"
                value={day}
                onChange={(e) => {
                  setDay(e.target.value);
                  setCursor("");
                }}
              />
            </label>
            <form
              onSubmit={(event) => {
                event.preventDefault();
                setReference(
                  String(
                    new FormData(event.currentTarget).get("reference") ?? "",
                  ).trim(),
                );
                setCursor("");
              }}
            >
              <label>
                {t("流水关联原单", "Journal reference")}{" "}
                <input name="reference" />
              </label>{" "}
              <button>{t("筛选明细", "Filter entries")}</button>
            </form>
            {account && (
              <LoadState state={rows} label={t("余额流水", "Balance journal")}>
                {(j) => (
                  <>
                    <p>
                      {t("起始记录", "Coverage starts")}{" "}
                      {dateTime(j.coverage_start)} ·{" "}
                      {j.matches_live
                        ? t(
                            "累计流水与当前余额一致",
                            "Journal agrees with current balances",
                          )
                        : t("当前余额存在差异", "Current balances differ")}
                    </p>
                    {!j.has_payout_pool && (
                      <p>
                        {t(
                          "该账户仅记录结算占用。",
                          "This account tracks settlement holds only.",
                        )}
                      </p>
                    )}
                    {j.coverage === "from_opening" && (
                      <p>
                        {t(
                          "当日仅覆盖起始记录以后的变动。",
                          "This day starts at the first recorded balance.",
                        )}
                      </p>
                    )}
                    {j.coverage === "through_now" && (
                      <p>
                        {t(
                          "今日余额截至当前查询时间。",
                          "Today’s balances run through query time.",
                        )}
                      </p>
                    )}
                    {["before_coverage", "future"].includes(j.coverage) ? (
                      <p>
                        {t(
                          "所选日期没有可核验的余额区间。",
                          "No verifiable balance period for this date.",
                        )}
                      </p>
                    ) : (
                      <WorkspaceTable
                        label={t("区间余额", "Period balances")}
                        columns={["", ...cols]}
                      >
                        {[
                          [t("期初", "Opening"), j.opening],
                          [t("变动", "Movement"), j.movement],
                          [t("期末", "Closing"), j.closing],
                        ].map(([name, values]) => (
                          <tr key={String(name)}>
                            <th>{name}</th>
                            {(values as string[]).map((v, i) => (
                              <td key={i}>
                                {i < 2 && !j.has_payout_pool ? "—" : money(v)}
                              </td>
                            ))}
                          </tr>
                        ))}
                      </WorkspaceTable>
                    )}
                    <WorkspaceTable
                      label={t("流水明细", "Journal entries")}
                      columns={[
                        t("时间", "Time"),
                        t("原因 / 原单", "Reason / reference"),
                        ...cols,
                      ]}
                    >
                      {j.entries.map((e) => (
                        <tr key={e.cursor}>
                          <td>{dateTime(e.recorded_at)}</td>
                          <td>
                            {reasons[e.kind] ?? e.kind}
                            <small> {e.reference}</small>
                          </td>
                          {[
                            e.available_delta,
                            e.reserved_delta,
                            e.settlement_held_delta,
                          ].map((v, i) => (
                            <td key={i}>{money(v)}</td>
                          ))}
                        </tr>
                      ))}
                    </WorkspaceTable>
                    {cursor && (
                      <button onClick={() => setCursor("")}>
                        {t("首页", "First page")}
                      </button>
                    )}{" "}
                    {j.next_cursor && (
                      <button onClick={() => setCursor(j.next_cursor!)}>
                        {t("下一页", "Next page")}
                      </button>
                    )}
                  </>
                )}
              </LoadState>
            )}
          </>
        ) : (
          <p>{t("没有余额流水。", "No balance entries.")}</p>
        )
      }
    </LoadState>
  );
}

type RecoveryRow = {
  direction: string;
  subject_id: string;
  order_id: string;
  mode: string;
  reason: string | null;
  last_check_at: string | null;
  next_check_at: string | null;
  owner: string | null;
  check_attempts: number;
  history: {
    revision: string;
    actor: string;
    action: string;
    note: string;
    recorded_at: string;
  }[];
};
function RecoveryPanel({
  path,
  token,
  user,
  operator,
}: {
  path: string;
  token: string;
  user: string;
  operator: boolean;
}) {
  const t = useText();
  const { dateTime } = useLocale();
  const [mode, setMode] = useState("manual");
  const [cursor, setCursor] = useState("");
  const [id, setId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const q = new URLSearchParams({ mode, after: cursor, id });
  const state = useEvidence<{
    items: RecoveryRow[];
    next_cursor: string | null;
  }>(path + "?" + q, token);
  const retry = useRef<{ signature: string; id: string } | null>(null);
  async function act(event: FormEvent<HTMLFormElement>, row: RecoveryRow) {
    event.preventDefault();
    const form = event.currentTarget;
    const fields = new FormData(form);
    const submitter = (event.nativeEvent as SubmitEvent)
      .submitter as HTMLButtonElement;
    const note = String(fields.get("note") ?? "");
    const action = submitter.value;
    const signature = JSON.stringify([
      row.direction,
      row.subject_id,
      action,
      note,
    ]);
    if (retry.current?.signature !== signature)
      retry.current = { signature, id: crypto.randomUUID() };
    setBusy(true);
    setError("");
    try {
      await request(
        path + "/" + row.direction + "/" + encodeURIComponent(row.subject_id),
        token,
        {
          method: "POST",
          body: JSON.stringify({ action, note, request_id: retry.current.id }),
        },
      );
      retry.current = null;
      form.reset();
      state.reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const reasons: Record<string, string> = {
    historical_stop: t(
      "历史补查已停止，原因未记录",
      "Historical checks stopped; reason unavailable",
    ),
    checks_exhausted: t("已到补查上限", "Check limit reached"),
    original_route_unavailable: t(
      "原单路由不可用",
      "Original route unavailable",
    ),
    unscheduled: t("未排定补查", "No check scheduled"),
  };
  return (
    <>
      <label>
        {t("查证状态", "Recovery mode")}{" "}
        <select
          value={mode}
          onChange={(e) => {
            setMode(e.target.value);
            setCursor("");
          }}
        >
          <option value="manual">{t("待人工处理", "Manual follow-up")}</option>
          <option value="automatic">{t("自动补查", "Automatic checks")}</option>
          <option value="">{t("全部", "All")}</option>
        </select>
      </label>{" "}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setId(String(new FormData(e.currentTarget).get("id") ?? "").trim());
          setMode("");
          setCursor("");
        }}
      >
        <label>
          {t("原单或退款编号", "Order or refund ID")} <input name="id" />
        </label>{" "}
        <button>{t("查询", "Search")}</button>
      </form>
      {error && <p role="alert">{error}</p>}
      <LoadState state={state} label={t("查证记录", "Recovery records")}>
        {(result) => (
          <>
            {result.items.length ? (
              <ul>
                {result.items.map((r) => (
                  <li key={r.direction + r.subject_id}>
                    <strong>{r.subject_id}</strong> ·{" "}
                    {r.reason
                      ? reasons[r.reason]
                      : r.mode === "automatic"
                        ? t("自动补查", "Automatic checks")
                        : t("已结束", "Resolved")}{" "}
                    · {t("责任人", "Owner")} {r.owner ?? "—"}
                    <p>
                      {t("查证次数", "Checks")} {r.check_attempts} ·{" "}
                      {t("上次", "Last")}{" "}
                      {r.last_check_at ? dateTime(r.last_check_at) : "—"} ·{" "}
                      {t("下次", "Next")}{" "}
                      {r.next_check_at ? dateTime(r.next_check_at) : "—"}
                    </p>
                    {r.history?.map((h) => (
                      <p key={h.revision}>
                        {dateTime(h.recorded_at)} · {h.actor} · {h.action}{" "}
                        {h.note}
                      </p>
                    ))}
                    {operator &&
                      !demo &&
                      r.mode === "manual" &&
                      (!r.owner || r.owner === user) && (
                        <form onSubmit={(e) => act(e, r)}>
                          <input
                            name="note"
                            aria-label={t("处理备注", "Follow-up note")}
                            maxLength={300}
                          />
                          {r.owner ? (
                            <>
                              <button disabled={busy} value="note">
                                {t("记录备注", "Save note")}
                              </button>{" "}
                              <button disabled={busy} value="release">
                                {t("释放接手", "Release")}
                              </button>
                            </>
                          ) : (
                            <button disabled={busy} value="claim">
                              {t("由我接手", "Assign to me")}
                            </button>
                          )}
                        </form>
                      )}
                  </li>
                ))}
              </ul>
            ) : (
              <p>{t("没有符合条件的记录。", "No matching records.")}</p>
            )}
            {cursor && (
              <button onClick={() => setCursor("")}>
                {t("首页", "First page")}
              </button>
            )}{" "}
            {result.next_cursor && (
              <button onClick={() => setCursor(result.next_cursor!)}>
                {t("下一页", "Next page")}
              </button>
            )}
          </>
        )}
      </LoadState>
    </>
  );
}

export function EvidencePanel({
  merchant,
  merchants,
  token,
  user,
  operator,
  journal = false,
}: {
  merchant: string;
  merchants: { id: string; name: string }[];
  token: string;
  user: string;
  operator: boolean;
  journal?: boolean;
}) {
  const t = useText();
  const [selected, select] = useState("");
  const id = merchant || selected || merchants[0]?.id;
  const path = platformAPI + "/merchants/" + encodeURIComponent(id ?? "");
  return (
    <section className="workspace-panel">
      <h2>
        {journal
          ? t("账户余额流水", "Account balance journal")
          : t("订单查证与接手", "Order recovery and ownership")}
      </h2>
      {!merchant && (
        <label>
          {t("商户", "Merchant")}{" "}
          <select value={id ?? ""} onChange={(e) => select(e.target.value)}>
            {merchants.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name} · {m.id}
              </option>
            ))}
          </select>
        </label>
      )}
      {id &&
        (journal ? (
          <JournalPanel
            key={id}
            path={path + "/balance-journal"}
            token={token}
          />
        ) : (
          <RecoveryPanel
            key={id}
            path={path + "/recovery"}
            token={token}
            user={user}
            operator={operator}
          />
        ))}
    </section>
  );
}
