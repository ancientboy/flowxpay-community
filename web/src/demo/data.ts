import { demoBill, sampleBillOrder } from "./agentBilling";
import { ApiError } from "../api";
import type { OrderTrace } from "../OrderTimeline";
import fixtures from "./fixtures.json";

const snapshots: Record<string, unknown> = fixtures;
const ops = "/sandbox/ops";
const workspace = "/sandbox/workspace";
const readOnly = "The online demo is read-only. Start the local sandbox to make changes.";

type Order = { id: string; merchant_reference?: string; reference?: string };
function filterOrders<T extends Order>(rows: T[], search: string | null) {
  return search ? rows.filter(row => row.id === search || row.reference === search || row.merchant_reference === search) : rows;
}

export function readDemo<T>(path: string, init: RequestInit): T {
  init.signal?.throwIfAborted();
  const origin = "https://community-demo.invalid";
  const url = new URL(path, origin);
  if (url.origin !== origin) throw new ApiError(404, "This data is unavailable in the online demo.");

  const method = init.method ?? "GET";
  const endpoint = url.pathname;
  if (method !== "GET") {
    if (method === "POST" && (endpoint === ops + "/logout" || endpoint === workspace + "/auth/logout")) return undefined as T;
    throw new ApiError(403, readOnly);
  }

  const query = url.searchParams;
  if(endpoint===workspace+"/api-keys")return [{id:"key_demo_checkout", label:"Checkout · USD", legacy:false,platform:false,grant_id:"demo_card_read",grant_active:true,product_account:"default_M10028_mock_card",direction:"collection",allow_write:true,created_at:"2026-11-27T08:00:00Z",last_used_at:"2026-11-28T09:45:00Z"},...fixtures["/sandbox/workspace/api-keys"]] as T;
  if(endpoint===workspace+"/api-keys/products" || endpoint===ops+"/merchants/M10028/key-grants")return [{id:"demo_card_read",account_id:"default_M10028_mock_card",direction:"collection",provider:"mock_card",active:true,allow_write:true}] as T;
  if(endpoint.startsWith(ops+"/merchants/") && endpoint.endsWith("/key-grants"))return [] as T;
  if(endpoint===workspace+"/agent-pay/billing") return demoBill(query) as T;
  if(endpoint===workspace+"/agent-pay/billing/orders/"+sampleBillOrder.id) return sampleBillOrder as T;
  if(endpoint===workspace+"/agent-pay") return {
    accounts:[
      {id:"demo_fund_card",provider:"sandbox_card_a",enabled:true,behavior:"normal",available_minor:98795},
      {id:"demo_fund_wallet",provider:"sandbox_wallet",enabled:true,behavior:"normal",available_minor:100000}],
    grants:[{id:"demo_grant",label:"Reports API",can_pay:true,accounts:["demo_fund_card","demo_fund_wallet"],payees:["reports.example"],
      per_order:2000,monthly:4000,approval_above:1500,expires_at:"2027-01-01T00:00:00Z",revoked_at:null,approver:""}],
    intents:[{id:"demo_purchase_01",order_ref:"DEMO-REPORT-01",grant_id:"demo_grant",payee:"reports.example",rail:"card",state:"succeeded",
      account_id:"demo_fund_card",total_usd_minor:1205,amount_usd_minor:1200,fee_usd_minor:5,selection_policy:"priority",
      settlement_evidence:{asset:"USD",network:"sandbox-card",atomic_amount:1200,verified:true},
      receipt:"sim_card_demo_01",refund_receipt:null,reason:"",attempts:[{id:"demo_attempt_01",account_id:"demo_fund_card",outcome:"confirmed",reason:""}]}]
      .filter(item=>!query.get("order_ref")||item.order_ref===query.get("order_ref")),
    providers:[], offers:[
      {id:"report",payee:"reports.example",amount_usd_minor:1200,card_merchant:"sandbox-mid-reports",wallet_destination:"sandbox:usdc:reports"},
      {id:"tool-call",payee:"tools.example",amount_usd_minor:50,wallet_destination:"sandbox:usdc:tools"}],
  } as T;
  const reference = query.get("reference");
  if (endpoint === workspace + "/api-keys/insights") return [] as T;
  const evidence = endpoint.match(/^\/sandbox\/ops\/merchants\/([^/]+)\/(recovery|balance-journal)$/);
  if (evidence) {
    const merchant = evidence[1];
    if (evidence[2] === "recovery") {
      const records = fixtures["/sandbox/ops/dashboard?direction=payout"].payments.filter(p => p.merchant===merchant && p.status==="pending_confirmation")
        .map(p=>({direction:"payout",subject_id:p.id,order_id:p.id,status:p.status,mode:"manual",reason:"checks_exhausted",owner:null,
          check_attempts:8,last_check_at:p.created_at,next_check_at:null,history:[]}));
      return {items:records.filter(r=>(!query.get("mode")||query.get("mode")===r.mode)&&(!query.get("id")||query.get("id")===r.order_id)),next_cursor:null} as T;
    }
    const account="demo_"+merchant+"_usd";
    if(!query.get("account")) return [{account_id:account,currency:"USD"}] as T;
    const start="2026-11-28T00:00:00Z",day=query.get("day");
    const before=!!day && day<"2026-11-28", onDay=!day||day==="2026-11-28", future=!!day&&day>new Date().toISOString().slice(0,10);
    const rows=[{cursor:"1",kind:"pool_opening",reference:account,recorded_at:start,available_delta:"10000",reserved_delta:"0",settlement_held_delta:"0"}];
    return {account_id:account,currency:"USD",coverage_start:start,coverage:future?"future":before?"before_coverage":onDay?"from_opening":"full_day",
      opening:before||future?null:["10000","0","0"],movement:before||future?null:["0","0","0"],closing:before||future?null:["10000","0","0"],
      live:["10000","0","0"],matches_live:true,has_payout_pool:true,entries:onDay?rows.filter(e=>!query.get("reference")||query.get("reference")===e.reference):[],next_cursor:null} as T;
  }
  if (endpoint === ops + "/order-exceptions") {
    const rows = fixtures["/sandbox/ops/dashboard?direction=payout"].payments.filter(order => order.status === "pending_confirmation"
      && (!query.get("merchant") || order.merchant === query.get("merchant")));
    return rows.map(order => ({kind:"pending", merchant_id:order.merchant, direction:"payout", reference:order.id, order_id:order.id,
      currency:order.currency, amount:String(order.amount_minor), at:order.created_at, detail:order.status})).sort((a,b)=>Date.parse(a.at)-Date.parse(b.at)) as T;
  }
  if (endpoint.startsWith(ops + "/order-timeline/")) {
    const [, , , , direction, id] = endpoint.split("/");
    const payout = direction === "payout";
    const dashboard = fixtures[payout ? "/sandbox/ops/dashboard?direction=payout" : "/sandbox/ops/dashboard"];
    const order = dashboard.payments.find(row => row.id === id);
    if (!order || (!payout && direction !== "collection")) throw new ApiError(404, "Order not found.");
    const payment = fixtures["/sandbox/workspace/payments"].find(row => row.id === id);
    const transfer = fixtures["/v1/payouts"].find(row => row.id === id);
    const trace: OrderTrace = {
      created_at: order.created_at, status: order.status, account_id: transfer?.account_id ?? payment?.route_snapshot?.account_id,
      channel_id: payment?.route_snapshot?.platform_channel_id, submitted_at: "dispatched_at" in order ? order.dispatched_at : undefined,
      reviewed_at: transfer?.reviewed_at, paid_at: payment?.paid_at, callbacks: [], notifications: [],
    };
    // A fixed sample illustrates the difference between upstream callbacks and merchant delivery.
    if (id === "pout_demo_86024") {
      trace.callbacks = [{ id: "demo-cb-86024", received_at: "2026-11-28T09:50:00Z", outcome: "applied" }];
      trace.notifications = [{ id: "demo-notice-86024", created_at: "2026-11-28T09:50:00Z",
        event_type: "payout.succeeded", state: "delivered", attempts: 2, delivered_at: "2026-11-28T09:50:08Z",
        recent_attempts: [{attempt: 2, finished_at: "2026-11-28T09:50:08Z", outcome: "acknowledged", http_status: 204},
          {attempt: 1, finished_at: "2026-11-28T09:50:04Z", outcome: "http_error", http_status: 503}] }];
    }
    return trace as T;
  }
  if (endpoint === ops + "/dashboard") {
    const filters = new URLSearchParams();
    for (const key of ["direction", "tasks", "merchant"]) {
      const value = query.get(key);
      if (value) filters.set(key, value);
    }
    const dashboard = snapshots[endpoint + (filters.size ? "?" + filters : "")] as
      { payments: Order[] } | undefined;
    if (dashboard) return { ...dashboard, payments: filterOrders(dashboard.payments, reference) } as T;
  }
  if (endpoint === ops + "/operations" && query.get("merchant")) {
    const key = endpoint + "?" + new URLSearchParams({ merchant: query.get("merchant")! });
    if (Object.hasOwn(snapshots, key)) return snapshots[key] as T;
  }
  if (endpoint === ops + "/merchants") {
    const q = (query.get("q") ?? "").toLowerCase();
    return { merchants: fixtures["/sandbox/ops/merchants"].merchants.filter(
      merchant => merchant.name.toLowerCase().includes(q) || merchant.id.toLowerCase().includes(q),
    ) } as T;
  }
  if (endpoint === "/v1/payouts") return filterOrders(fixtures["/v1/payouts"], reference) as T;
  if (endpoint.startsWith("/v1/payouts/")) {
    const order = fixtures["/v1/payouts"].find(row => endpoint === "/v1/payouts/" + row.id);
    if (order) return order as T;
    throw new ApiError(404, "Payout not found.");
  }
  if (endpoint === workspace + "/payments") {
    return filterOrders(fixtures["/sandbox/workspace/payments"], reference) as T;
  }
  if (endpoint === workspace + "/overview") {
    const key = endpoint + "?" + new URLSearchParams({ currency: query.get("currency") ?? "", days: query.get("days") ?? "" });
    if (Object.hasOwn(snapshots, key)) return snapshots[key] as T;
  }
  if (endpoint.startsWith(workspace + "/settlement/") && endpoint.endsWith("/totals")) {
    const key = Object.keys(snapshots).find(key => key.startsWith(endpoint + "?"));
    if (key) return snapshots[key] as T;
  }
  if (endpoint === ops + "/finance" && query.get("from") && query.get("to")) {
    const report = fixtures["/sandbox/ops/finance"];
    if (query.get("from")! > report.to || query.get("to")! < report.from) {
      return { ...report, from: query.get("from"), to: query.get("to"), summary: [], payouts: [], settlements: [] } as T;
    }
  }
  if (Object.hasOwn(snapshots, endpoint)) return snapshots[endpoint] as T;
  throw new ApiError(404, "This data is unavailable in the online demo.");
}
