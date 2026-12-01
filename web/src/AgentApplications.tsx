import { useState, type FormEvent } from "react";
import { request } from "./api";
import { Dialog } from "./Dialog";
import { useLocale } from "./locale";

export type AgentApplication = {
  id: string;
  name: string;
  payee: string;
  per_order: number;
  monthly: number;
  disabled_at: string | null;
};
export function AgentApplications({
  token,
  admin,
  applications,
  accounts,
  payees,
  refresh,
}: {
  token: string;
  admin: boolean;
  applications: AgentApplication[];
  accounts: { id: string; name: string }[];
  payees: string[];
  refresh: () => void;
}) {
  const { locale } = useLocale();
  const l = (zh: string, en: string) => (locale === "zh-CN" ? zh : en);
  const [dialog, setDialog] = useState<"create" | AgentApplication>();
  const [secret, setSecret] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const close = () => {
    if (!busy) {
      setDialog(undefined);
      setSecret("");
      setError("");
    }
  };
  const base = "/sandbox/workspace/agent-pay/applications";
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy) return;
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      if (dialog === "create") {
        const body = {
          name: f.get("name"),
          accounts: f.getAll("accounts"),
          payee: f.get("payee"),
          per_order: Number(f.get("per_order")),
          monthly: Number(f.get("monthly")),
        };
        const result = await request<{ secret: string }>(base, token, {
          method: "POST",
          body: JSON.stringify(body),
        });
        setSecret(result.secret);
      } else if (dialog) {
        await request(base + "/" + dialog.id + "/disable", token, {
          method: "POST",
          body: "{}",
        });
        setDialog(undefined);
      }
      refresh();
    } catch (ex) {
      setError(
        ex instanceof Error ? ex.message : l("操作失败", "Request failed"),
      );
    } finally {
      setBusy(false);
    }
  }
  const usd = (minor: number) =>
    new Intl.NumberFormat(locale, {
      style: "currency",
      currency: "USD",
    }).format(minor / 100);
  return (
    <section className="workspace-panel">
      <div className="heading panel-heading">
        <h2>{l("产品应用", "Product applications")}</h2>
        {admin && (
          <button
            className="secondary"
            disabled={!accounts.length}
            onClick={() => setDialog("create")}
          >
            {l("创建应用", "Create application")}
          </button>
        )}
      </div>
      {!applications.length && (
        <p className="muted">
          {accounts.length
            ? l(
                "创建产品应用，让登录用户授权自己的 Agent。",
                "Create an application so signed-in users can authorize their Agents.",
              )
            : l(
                "先连接付款账户，再创建产品应用。",
                "Connect a funding account before creating an application.",
              )}
        </p>
      )}
      {applications.map((a) => (
        <div key={a.id} className="workspace-panel">
          <strong>{a.name}</strong>
          <p>
            {a.payee} · {l("单笔", "Per order")} {usd(a.per_order)} ·{" "}
            {l("每人每月", "Monthly per user")} {usd(a.monthly)}
          </p>
          <code>{a.id}</code>
          {a.disabled_at ? (
            <span className="tag gray">{l("已停用", "Disabled")}</span>
          ) : (
            admin && (
              <button className="text-button" onClick={() => setDialog(a)}>
                {l("停用", "Disable")}
              </button>
            )
          )}
        </div>
      ))}
      {dialog && (
        <Dialog
          title={
            dialog === "create"
              ? l("创建产品应用", "Create product application")
              : l("停用应用", "Disable application")
          }
          close={close}
        >
          {secret ? (
            <>
              <p>
                {l(
                  "把应用密钥保存到产品服务端。关闭后无法再次显示。",
                  "Store the application key on your product server. It is shown once.",
                )}
              </p>
              <code className="wrap">{secret}</code>
              <button className="secondary" onClick={close}>
                {l("完成", "Done")}
              </button>
            </>
          ) : (
            <form className="workspace-fields" onSubmit={save}>
              {dialog === "create" ? (
                <>
                  <label>
                    {l("产品名称", "Product name")}
                    <input name="name" required maxLength={100} />
                  </label>
                  <fieldset>
                    <legend>
                      {l("允许使用的付款账户", "Allowed funding accounts")}
                    </legend>
                    {accounts.map((a) => (
                      <label key={a.id}>
                        <input type="checkbox" name="accounts" value={a.id} />
                        {a.name}
                      </label>
                    ))}
                  </fieldset>
                  <label>
                    {l("收款方", "Payee")}
                    <select name="payee">
                      {payees.map((p) => (
                        <option key={p}>{p}</option>
                      ))}
                    </select>
                  </label>
                  <label>
                    {l("单笔上限（美分）", "Per-order limit (USD cents)")}
                    <input
                      name="per_order"
                      type="number"
                      required
                      min="1"
                      max="1000000000"
                    />
                  </label>
                  <label>
                    {l(
                      "每用户月上限（美分）",
                      "Monthly limit per user (USD cents)",
                    )}
                    <input
                      name="monthly"
                      type="number"
                      required
                      min="1"
                      max="1000000000"
                    />
                  </label>
                </>
              ) : (
                <p>
                  {l(
                    "停用后，该产品的密钥和所有用户消费授权将失效。",
                    "Disabling this product revokes its application key and all its user spending grants.",
                  )}
                </p>
              )}
              {error && <p role="alert">{error}</p>}
              <button className="primary" disabled={busy}>
                {l("确认", "Confirm")}
              </button>
            </form>
          )}
        </Dialog>
      )}
    </section>
  );
}
