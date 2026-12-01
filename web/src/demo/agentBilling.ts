// The same sample purchase displayed in the read-only Agent payments workspace.
const intent = {
  id: "demo_purchase_01",
  order_ref: "DEMO-REPORT-01",
  payee: "reports.example",
  state: "succeeded",
  rail: "card",
  account_id: "demo_fund_card",
  app_name: null,
  user_ref: null,
  total_minor: 1205,
  purchase_minor: 1200,
  fee_minor: 5,
  receipt: "sim_card_demo_01",
  refund_receipt: null,
  reason: "",
  created_at: "2026-11-28T09:00:00Z",
  updated_at: "2026-11-28T09:01:00Z",
};
export const sampleBillOrder = intent;
const common = {
  intent_id: intent.id,
  order_ref: intent.order_ref,
  app_id: "",
  app_name: "",
  user_ref: "",
  account_id: intent.account_id,
  payee: intent.payee,
  refund_minor: 0,
  source: "recorded",
};
const entries = [
  {
    ...common,
    entry_id: "2",
    booked_at: intent.updated_at,
    kind: "purchase",
    purchase_minor: 1200,
    fee_minor: 5,
    net_minor: 1205,
    hold_delta_minor: -1205,
    receipt: intent.receipt,
  },
  {
    ...common,
    entry_id: "1",
    booked_at: intent.created_at,
    kind: "reserve",
    purchase_minor: 0,
    fee_minor: 0,
    net_minor: 0,
    hold_delta_minor: 1205,
    receipt: "",
  },
];
export function demoBill(q: URLSearchParams) {
  const period = q.get("period") || "2026-11";
  const rows =
    period === "2026-11" && !q.get("app_id") && !q.get("user_ref")
      ? entries
      : [];
  return {
    period,
    currency: "USD",
    snapshot: "2",
    applications: [],
    summary: {
      purchase_count: rows.length ? 1 : 0,
      refund_count: 0,
      purchase_minor: rows.length ? 1200 : 0,
      fee_minor: rows.length ? 5 : 0,
      refund_minor: 0,
      net_minor: rows.length ? 1205 : 0,
      closing_hold_minor: period === "undated" ? null : 0,
      possible_undated_purchases: 0,
    },
    entries: rows,
  };
}
export function demoCSV(q: URLSearchParams) {
  const bill = demoBill(q);
  const columns = [
    "entry_id",
    "booked_at_utc",
    "kind",
    "intent_id",
    "order_ref",
    "app_id",
    "app_name",
    "user_ref",
    "account_id",
    "payee",
    "currency",
    "purchase_minor",
    "fee_minor",
    "refund_minor",
    "net_minor",
    "hold_delta_minor",
    "receipt",
    "source",
  ];
  const rows = bill.entries.map((e) => {
    const data: Record<string, string | number> = {
      ...e,
      booked_at_utc: e.booked_at,
      currency: "USD",
    };
    return columns.map((col) => data[col]).join(",");
  });
  return new Response([columns.join(","), ...rows, ""].join("\n"), {
    headers: { "X-Bill-Snapshot": "2", "Content-Type": "text/csv" },
  });
}
