import {
  Bank,
  Key,
  ListMagnifyingGlass,
  MagnifyingGlass,
  Wallet,
  LockSimple,
  ArrowsLeftRight,
  CheckCircle,
  WarningCircle,
  Tray,
  UserCircle,
  Clock,
} from "@phosphor-icons/react";
import "./operations-evidence.css";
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

type Key = {
  id: string;
  label: string;
  created_at?: string;
  last_used_at?: string;
  revoked_at?: string;
};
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
  const { dateTime } = useLocale();
  return (
    <section className="workspace-panel evidence-panel">
      <header className="evidence-head">
        <div className="evidence-heading">
          <span className="evidence-mark">
            <Key />
          </span>
          <div>
            <h2>{t("只读查询密钥", "Read-only insight keys")}</h2>
            <p>
              {t(
                "供财务、客服或 AI 查询本商户的余额、订单查证和通知投递。",
                "Read-only access to this merchant’s balances, recovery records and deliveries.",
              )}
            </p>
          </div>
        </div>
      </header>
      {!demo && (
        <form
          className="evidence-tools evidence-issue"
          onSubmit={(e) => update(e)}
        >
          <label>
            {t("用途名称", "Purpose")}
            <input
              name="label"
              required
              maxLength={100}
              placeholder={t("例如：财务对账", "e.g. Finance reconciliation")}
            />
          </label>
          <button className="primary" disabled={busy}>
            {t("签发只读密钥", "Issue read-only key")}
          </button>
        </form>
      )}
      {issued && (
        <div className="evidence-issued">
          <label>
            {t("本次密钥，仅显示一次", "Key shown once")}
            <input readOnly value={issued} onFocus={(e) => e.target.select()} />
          </label>
          <button className="secondary" onClick={() => setIssued("")}>
            {t("隐藏", "Hide")}
          </button>
        </div>
      )}
      {error && (
        <p className="evidence-error" role="alert">
          {error}
        </p>
      )}
      <LoadState state={state} label={t("只读密钥", "Insight keys")}>
        {(rows) =>
          rows.length ? (
            <div className="evidence-key-list">
              {rows.map((k) => (
                <div className="evidence-key-row" key={k.id}>
                  <span className="evidence-small-icon">
                    <Key />
                  </span>
                  <div className="evidence-key-info">
                    <strong>{k.label}</strong>
                    <small>{t("最近使用", "Last used")} · {k.last_used_at ? dateTime(k.last_used_at) : "—"}</small>
                    {k.created_at && (
                      <small>
                        {t("签发于", "Issued")} {dateTime(k.created_at)}
                      </small>
                    )}
                  </div>
                  <span
                    className={
                      "evidence-status " + (!k.revoked_at ? "positive" : "")
                    }
                  >
                    {k.revoked_at
                      ? t("已撤销", "Revoked")
                      : t("启用", "Active")}
                  </span>
                  {!k.revoked_at && !demo && (
                    <form onSubmit={(e) => update(e, k.id)}>
                      <button className="secondary" disabled={busy}>
                        {t("撤销此密钥", "Revoke key")}
                      </button>
                    </form>
                  )}
                </div>
              ))}
            </div>
          ) : (
            <div className="evidence-empty">
              <Key size={24} />
              <p>{t("尚未签发只读密钥。", "No insight keys issued.")}</p>
            </div>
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
  const captions = [t("可用余额", "Available balance"), cols[1], cols[2]];
  const icons = [Wallet, LockSimple, ArrowsLeftRight];
  return (
    <LoadState state={accounts} label={t("余额账户", "Balance accounts")}>
      {(items) =>
        items.length ? (
          <>
            <form
              className="evidence-tools journal-tools"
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
                {t("账户与币种", "Account and currency")}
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
              </label>
              <label>
                {t("UTC 日期", "UTC date")}
                <input
                  type="date"
                  value={day}
                  onChange={(e) => {
                    setDay(e.target.value);
                    setCursor("");
                  }}
                />
              </label>
              <label>
                {t("流水关联原单", "Journal reference")}
                <span className="evidence-search">
                  <MagnifyingGlass />
                  <input
                    name="reference"
                    placeholder={t("代付或结算单号", "Payout or settlement ID")}
                  />
                </span>
              </label>
              <button className="primary">
                {t("筛选明细", "Filter entries")}
              </button>
            </form>
            {account && (
              <LoadState state={rows} label={t("余额流水", "Balance journal")}>
                {(j) => (
                  <>
                    <div className="evidence-summary">
                      <div className="evidence-subhead">
                        <h3>{t("区间余额", "Period balances")}</h3>
                        <span
                          className={
                            "evidence-status " +
                            (j.matches_live ? "positive" : "attention")
                          }
                        >
                          {j.matches_live ? <CheckCircle /> : <WarningCircle />}
                          {j.matches_live
                            ? t(
                                "累计流水与当前余额一致",
                                "Journal agrees with current balances",
                              )
                            : t("当前余额存在差异", "Current balances differ")}
                        </span>
                      </div>
                      {!["before_coverage", "future"].includes(j.coverage) ? (
                        <div className="evidence-balances">
                          {captions.map((name, i) => {
                            const Icon = icons[i];
                            const valid = i === 2 || j.has_payout_pool;
                            return (
                              <div className="evidence-balance" key={name}>
                                <div className="evidence-balance-label">
                                  <Icon />
                                  {name}
                                </div>
                                <small>{t("期末", "Closing")}</small>
                                <strong>
                                  {valid ? money(j.closing[i]) : "—"}
                                </strong>
                                <dl>
                                  <div>
                                    <dt>{t("期初", "Opening")}</dt>
                                    <dd>{valid ? money(j.opening[i]) : "—"}</dd>
                                  </div>
                                  <div>
                                    <dt>{t("期间变动", "Movement")}</dt>
                                    <dd>
                                      {valid ? money(j.movement[i]) : "—"}
                                    </dd>
                                  </div>
                                </dl>
                              </div>
                            );
                          })}
                        </div>
                      ) : (
                        <div className="evidence-empty">
                          <Tray />
                          <p>
                            {t(
                              "所选日期没有可核验的余额区间。",
                              "No verifiable balance period for this date.",
                            )}
                          </p>
                        </div>
                      )}
                      <div className="evidence-caption">
                        <Clock />
                        {t("起始记录", "Coverage starts")}{" "}
                        {dateTime(j.coverage_start)}
                        {!j.has_payout_pool && (
                          <span>
                            {" "}
                            ·{" "}
                            {t(
                              "该账户仅记录结算占用。",
                              "This account tracks settlement holds only.",
                            )}
                          </span>
                        )}
                        {j.coverage === "from_opening" && (
                          <span>
                            {" "}
                            ·{" "}
                            {t(
                              "当日仅覆盖起始记录以后的变动。",
                              "This day starts at the first recorded balance.",
                            )}
                          </span>
                        )}
                        {j.coverage === "through_now" && (
                          <span>
                            {" "}
                            ·{" "}
                            {t(
                              "今日余额截至当前查询时间。",
                              "Today’s balances run through query time.",
                            )}
                          </span>
                        )}
                      </div>
                    </div>
                    <div className="evidence-subhead evidence-detailhead">
                      <h3>{t("流水明细", "Journal entries")}</h3>
                    </div>
                    {j.entries.length ? (
                      <div className="evidence-entries">
                        <WorkspaceTable
                          label={t("流水明细", "Journal entries")}
                          columns={[
                            t("原因 / 原单", "Reason / reference"),
                            t("记录时间", "Recorded"),
                            ...captions,
                          ]}
                        >
                          {j.entries.map((e) => (
                            <tr key={e.cursor}>
                              <td>
                                <strong>{reasons[e.kind] ?? e.kind}</strong>
                                <small>{e.reference}</small>
                              </td>
                              <td>{dateTime(e.recorded_at)}</td>
                              {[
                                e.available_delta,
                                e.reserved_delta,
                                e.settlement_held_delta,
                              ].map((v, i) => (
                                <td key={i} data-label={captions[i]}>
                                  {money(v)}
                                </td>
                              ))}
                            </tr>
                          ))}
                        </WorkspaceTable>
                      </div>
                    ) : (
                      <div className="evidence-empty">
                        <Tray />
                        <p>
                          {t(
                            "此条件下没有流水明细。",
                            "No entries match these filters.",
                          )}
                        </p>
                      </div>
                    )}
                    {(cursor || j.next_cursor) && (
                      <div className="evidence-paging">
                        {cursor && (
                          <button
                            className="secondary"
                            onClick={() => setCursor("")}
                          >
                            {t("首页", "First page")}
                          </button>
                        )}
                        {j.next_cursor && (
                          <button
                            className="secondary"
                            onClick={() => setCursor(j.next_cursor!)}
                          >
                            {t("下一页", "Next page")}
                          </button>
                        )}
                      </div>
                    )}
                  </>
                )}
              </LoadState>
            )}
          </>
        ) : (
          <div className="evidence-empty">
            <Wallet />
            <p>{t("没有余额流水。", "No balance entries.")}</p>
          </div>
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
  const modes = [
    ["manual", t("待人工处理", "Manual follow-up")],
    ["automatic", t("自动补查", "Automatic checks")],
    ["", t("全部", "All")],
  ];
  const actions: Record<string, string> = {
    claim: t("接手", "Claimed"),
    release: t("释放", "Released"),
    note: t("备注", "Note"),
  };
  const directions: Record<string, string> = {
    payout: t("代付", "Payout"),
    collection: t("代收", "Collection"),
    refund: t("退款", "Refund"),
  };
  return (
    <>
      <div className="evidence-tools recovery-tools">
        <div
          className="evidence-segments"
          role="group"
          aria-label={t("查证状态", "Recovery mode")}
        >
          {modes.map(([value, text]) => (
            <button
              type="button"
              key={value}
              aria-pressed={mode === value}
              onClick={() => {
                setMode(value);
                setCursor("");
              }}
            >
              {text}
            </button>
          ))}
        </div>
        <form
          className="evidence-find"
          onSubmit={(e) => {
            e.preventDefault();
            setId(String(new FormData(e.currentTarget).get("id") ?? "").trim());
            setMode("");
            setCursor("");
          }}
        >
          <label className="evidence-search">
            <MagnifyingGlass />
            <input
              name="id"
              aria-label={t("原单或退款编号", "Order or refund ID")}
              placeholder={t("原单或退款编号", "Order or refund ID")}
            />
          </label>
          <button className="primary">{t("查询", "Search")}</button>
        </form>
      </div>
      {error && (
        <p className="evidence-error" role="alert">
          {error}
        </p>
      )}
      <LoadState state={state} label={t("查证记录", "Recovery records")}>
        {(result) => (
          <>
            {result.items.length ? (
              <ul className="evidence-cases">
                {result.items.map((r) => (
                  <li key={r.direction + r.subject_id}>
                    <div className="evidence-case-head">
                      <div>
                        <small>{directions[r.direction] ?? r.direction}</small>
                        <strong>{r.subject_id}</strong>
                      </div>
                      <span
                        className={
                          "evidence-status " +
                          (r.mode === "manual"
                            ? "attention"
                            : r.mode === "automatic"
                              ? ""
                              : "positive")
                        }
                      >
                        {r.reason
                          ? (reasons[r.reason] ?? r.reason)
                          : r.mode === "automatic"
                            ? t("自动补查", "Automatic checks")
                            : t("已结束", "Resolved")}
                      </span>
                    </div>
                    <dl className="evidence-case-facts">
                      <div>
                        <dt>{t("责任人", "Owner")}</dt>
                        <dd>
                          <UserCircle />
                          {r.owner ?? t("未分配", "Unassigned")}
                        </dd>
                      </div>
                      <div>
                        <dt>{t("查证次数", "Checks")}</dt>
                        <dd>{r.check_attempts}</dd>
                      </div>
                      <div>
                        <dt>{t("上次查证", "Last check")}</dt>
                        <dd>
                          {r.last_check_at ? dateTime(r.last_check_at) : "—"}
                        </dd>
                      </div>
                      <div>
                        <dt>{t("下次查证", "Next check")}</dt>
                        <dd>
                          {r.next_check_at ? dateTime(r.next_check_at) : "—"}
                        </dd>
                      </div>
                    </dl>
                    {!!r.history?.length && (
                      <details className="evidence-history">
                        <summary>
                          {t("处理记录", "Follow-up history")} (
                          {r.history.length})
                        </summary>
                        <ol>
                          {r.history.map((h) => (
                            <li key={h.revision}>
                              <strong>
                                {h.actor} · {actions[h.action] ?? h.action}
                              </strong>
                              <time>{dateTime(h.recorded_at)}</time>
                              {h.note && <p>{h.note}</p>}
                            </li>
                          ))}
                        </ol>
                      </details>
                    )}
                    {operator &&
                      !demo &&
                      r.mode === "manual" &&
                      (!r.owner || r.owner === user) && (
                        <form
                          className="evidence-note"
                          onSubmit={(e) => act(e, r)}
                        >
                          <input
                            name="note"
                            placeholder={t("处理备注", "Follow-up note")}
                            aria-label={t("处理备注", "Follow-up note")}
                            maxLength={300}
                          />
                          {r.owner ? (
                            <>
                              <button
                                className="primary"
                                disabled={busy}
                                value="note"
                              >
                                {t("记录备注", "Save note")}
                              </button>
                              <button
                                className="secondary"
                                disabled={busy}
                                value="release"
                              >
                                {t("释放接手", "Release")}
                              </button>
                            </>
                          ) : (
                            <button
                              className="primary"
                              disabled={busy}
                              value="claim"
                            >
                              {t("由我接手", "Assign to me")}
                            </button>
                          )}
                        </form>
                      )}
                  </li>
                ))}
              </ul>
            ) : (
              <div className="evidence-empty">
                <ListMagnifyingGlass />
                <p>{t("没有符合条件的记录。", "No matching records.")}</p>
              </div>
            )}
            {(cursor || result.next_cursor) && (
              <div className="evidence-paging">
                {cursor && (
                  <button className="secondary" onClick={() => setCursor("")}>
                    {t("首页", "First page")}
                  </button>
                )}
                {result.next_cursor && (
                  <button
                    className="secondary"
                    onClick={() => setCursor(result.next_cursor!)}
                  >
                    {t("下一页", "Next page")}
                  </button>
                )}
              </div>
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
    <section className="workspace-panel evidence-panel">
      <header className="evidence-head">
        <div className="evidence-heading">
          <span className="evidence-mark">
            {journal ? <Bank /> : <ListMagnifyingGlass />}
          </span>
          <h2>
            {journal
              ? t("账户余额流水", "Account balance journal")
              : t("订单查证与接手", "Order recovery and ownership")}
          </h2>
        </div>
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
      </header>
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
