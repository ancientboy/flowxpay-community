import { useEffect, useState } from "react";
import { request } from "./api";
import { LanguageSelect, useLocale } from "./locale";

type Consent = {
  application: string;
  user_ref: string;
  agent_name: string;
  payee: string;
  accounts: string[];
  per_order: number;
  monthly: number;
  decision: string;
  grant_expires_at: string;
};
const path = "/v1/agent-pay/consent";
export function AgentConsent() {
  const { locale } = useLocale();
  const l = (zh: string, en: string) => (locale === "zh-CN" ? zh : en);
  const [ticket] = useState(() => location.hash.slice(1));
  const [data, setData] = useState<Consent>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    history.replaceState(null, "", location.pathname + location.search);
    let current = true;
    request<Consent>(path, ticket)
      .then((v) => {
        if (current) setData(v);
      })
      .catch((e) => {
        if (current) setError(e.message);
      });
    return () => {
      current = false;
    };
  }, [ticket]);
  async function decide(decision: string) {
    if (busy || !data || window.top !== window.self) return;
    setBusy(true);
    setError("");
    try {
      await request(path, ticket, {
        method: "POST",
        body: JSON.stringify({ decision }),
      });
      setData({ ...data, decision });
    } catch (e) {
      setError(
        e instanceof Error ? e.message : l("操作失败", "Request failed"),
      );
    } finally {
      setBusy(false);
    }
  }
  const usd = (n: number) =>
    new Intl.NumberFormat(locale, {
      style: "currency",
      currency: "USD",
    }).format(n / 100);
  return (
    <main className="connect-shell">
      <section className="connect">
        <header className="access-header">
          <strong>FlowXPay</strong>
          <LanguageSelect />
        </header>
        <h1>
          {l("确认沙盒消费授权", "Review sandbox spending authorization")}
        </h1>
        {data && (
          <>
            <p>
              {data.application} · {data.user_ref}
            </p>
            <dl>
              {[
                [l("申请授权的 Agent", "Requesting Agent"), data.agent_name],
                [l("付款账户", "Funding accounts"), data.accounts.join(", ")],
                [l("允许的收款方", "Authorized payee"), data.payee],
                [l("单笔上限", "Per purchase"), usd(data.per_order)],
                [l("月度上限", "Monthly limit"), usd(data.monthly)],
                [
                  l("授权到期", "Grant expires"),
                  new Date(data.grant_expires_at).toLocaleString(locale),
                ],
              ].map(([k, v]) => (
                <div key={k}>
                  <dt>{k}</dt>
                  <dd>{v}</dd>
                </div>
              ))}
            </dl>
            {data.decision === "pending" ? (
              <div className="header-actions">
                <button
                  className="secondary"
                  disabled={busy}
                  onClick={() => void decide("denied")}
                >
                  {l("拒绝", "Decline")}
                </button>
                <button
                  className="primary"
                  disabled={busy}
                  onClick={() => void decide("approved")}
                >
                  {l("同意授权", "Authorize")}
                </button>
              </div>
            ) : (
              <p role="status">
                {data.decision === "approved"
                  ? l(
                      "已授权，可以返回产品。",
                      "Authorized. Return to the product.",
                    )
                  : l("授权已关闭。", "Authorization closed.")}
              </p>
            )}
          </>
        )}
        {error && <p role="alert">{error}</p>}
      </section>
    </main>
  );
}
