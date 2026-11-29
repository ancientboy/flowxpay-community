import { useState } from "react";
import { useLocale } from "./locale";
import { request } from "./api";
import { ControlAction } from "./WorkspaceControls";
import { LoadState, useWorkspaceData } from "./WorkspaceInventoryUI";
import type { ChannelAccount } from "./MemberWorkspace";
import { channelTitle } from "./ChannelIdentity";

export interface KeyGrant {
  id: string;
  account_id: string;
  provider: string;
  direction: "collection" | "payout";
  allow_write: boolean;
  active: boolean;
}
export function GrantSettings({
  path,
  token,
  accounts,
  editable,
}: {
  path: string;
  token: string;
  accounts: ChannelAccount[];
  editable: boolean;
}) {
  const { locale, t } = useLocale(),
    zh = locale === "zh-CN";
  const rows = useWorkspaceData<KeyGrant[]>(path, token);
  const [edit, setEdit] = useState<true | KeyGrant>();
  const [direction, setDirection] = useState("collection");
  const canEdit = editable && import.meta.env.MODE !== "community-demo";
  const title = zh ? "商户自助发钥权限" : "Merchant key issuance permissions";
  return (
    <section className="workspace-panel platform-control-panel">
      <div className="heading panel-heading">
        <h2>{title}</h2>
        {canEdit && accounts.length > 0 && (
          <button
            className="secondary"
            onClick={() => {
              setDirection("collection");
              setEdit(true);
            }}
          >
            {zh ? "开通产品权限" : "Enable product access"}
          </button>
        )}
      </div>
      <LoadState state={rows} label={title}>
        {(items) =>
          items.length ? (
            items.map((g) => (
              <div key={g.id} className="evidence-key-row">
                <div className="evidence-key-info">
                  <strong>{g.account_id}</strong>
                  <small>
                    {g.direction === "payout" ? t("Payouts") : t("Collections")}{" "}
                    ·{" "}
                    {g.allow_write
                      ? zh
                        ? "查询和创建"
                        : "Read and create"
                      : zh
                        ? "仅查询"
                        : "Read only"}
                    {!g.active && " · " + t("Disabled")}
                  </small>
                </div>
                {canEdit && (
                  <button
                    className="secondary danger"
                    onClick={() => setEdit(g)}
                  >
                    {zh ? "收回授权" : "Withdraw access"}
                  </button>
                )}
              </div>
            ))
          ) : (
            <p className="muted empty">
              {zh
                ? "尚未开通可自助发钥的产品。"
                : "No products enabled for self-service issuance."}
            </p>
          )
        }
      </LoadState>
      {edit && (
        <ControlAction
          title={
            edit === true
              ? title
              : zh
                ? "收回此产品授权"
                : "Withdraw this product authorization"
          }
          close={() => setEdit(undefined)}
          refresh={rows.reload}
          submitLabel={
            edit === true ? t("Save") : zh ? "收回授权" : "Withdraw access"
          }
          action={async (fields) => {
            const url =
              edit === true ? path : path + "/" + edit.id + "/disable";
            const payload =
              edit === true
                ? {
                    account_id: fields.get("account"),
                    direction,
                    allow_write: fields.has("write"),
                    operator_id:
                      direction === "payout" ? fields.get("operator") : "",
                  }
                : {};
            await request(url, token, {
              method: "POST",
              body: JSON.stringify(payload),
            });
          }}
        >
          {edit === true ? (
            <>
              <label className="key-form-field">
                {t("Account")}
                <select required name="account">
                  {accounts.map((a) => (
                    <option key={a.id} value={a.id}>
                      {channelTitle(a, t)} · {a.id}
                    </option>
                  ))}
                </select>
              </label>
              <label className="key-form-field">
                {zh ? "业务方向" : "Direction"}
                <select
                  value={direction}
                  onChange={(e) => setDirection(e.target.value)}
                >
                  <option value="collection">{t("Collections")}</option>
                  <option value="payout">{t("Payouts")}</option>
                </select>
              </label>
              {direction === "payout" && (
                <label className="key-form-field">
                  {zh ? "绑定商户操作员 ID" : "Merchant operator ID"}
                  <input name="operator" required maxLength={80} />
                </label>
              )}
              <label className="platform-checkbox">
                <input type="checkbox" name="write" />{" "}
                {direction === "payout"
                  ? zh
                    ? "允许创建代付草稿"
                    : "Allow payout drafts"
                  : zh
                    ? "允许创建代收订单"
                    : "Allow payment creation"}
              </label>
            </>
          ) : (
            <p>
              {zh
                ? "此授权下所有密钥将立即停止接受新请求。"
                : "All keys under this authorization will stop accepting new requests."}
            </p>
          )}
        </ControlAction>
      )}
    </section>
  );
}
