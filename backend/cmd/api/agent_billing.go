package main

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"net/http"
	"strconv"
	"time"
)

// seq is serialized per merchant at posting time; a fixed watermark covers all
// committed postings through that sequence across summary, pages and export.
type billFilter struct {
	period           string
	start, end       time.Time
	snapshot, before int64
	limit            int
}
type billEntry struct {
	ID        string     `json:"entry_id"`
	At        *time.Time `json:"booked_at"`
	Kind      string     `json:"kind"`
	Intent    string     `json:"intent_id"`
	Reference string     `json:"order_ref"`
	App       string     `json:"app_id"`
	AppName   string     `json:"app_name"`
	User      string     `json:"user_ref"`
	Account   string     `json:"account_id"`
	Payee     string     `json:"payee"`
	Purchase  int64      `json:"purchase_minor"`
	Fee       int64      `json:"fee_minor"`
	Refund    int64      `json:"refund_minor"`
	Net       int64      `json:"net_minor"`
	Hold      int64      `json:"hold_delta_minor"`
	Receipt   string     `json:"receipt"`
	Source    string     `json:"source"`
}
type billSummary struct {
	Purchases int64  `json:"purchase_count"`
	Refunds   int64  `json:"refund_count"`
	Principal int64  `json:"purchase_minor"`
	Fee       int64  `json:"fee_minor"`
	Refund    int64  `json:"refund_minor"`
	Net       int64  `json:"net_minor"`
	Hold      *int64 `json:"closing_hold_minor"`
	Undated   int64  `json:"possible_undated_purchases"`
}
type billApp struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type billPage struct {
	Apps     []billApp   `json:"applications,omitempty"`
	Period   string      `json:"period"`
	Currency string      `json:"currency"`
	Snapshot string      `json:"snapshot"`
	Next     string      `json:"next_before,omitempty"`
	Summary  billSummary `json:"summary"`
	Entries  []billEntry `json:"entries"`
}

func registerAgentBilling(s *server, m *http.ServeMux) {
	m.HandleFunc("GET /sandbox/workspace/agent-pay/billing", s.authorizeMember(readInventory, merchantBill))
	m.HandleFunc("GET /sandbox/workspace/agent-pay/billing/orders/{id}", s.authorizeMember(readInventory, merchantBillOrder))
	m.HandleFunc("GET /v1/agent-pay/billing", s.productAccess("app", productBill))
	m.HandleFunc("GET /v1/agent-pay/billing/orders/{id}", s.productAccess("app", productBillOrder))
}
func merchantBill(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	status, body, err := readBill(w, r, tx, m.MerchantID, r.URL.Query().Get("app_id"), r.URL.Query().Get("user_ref"))
	page, ok := body.(billPage)
	if err != nil || !ok {
		return status, body, err
	}
	rows, err := tx.QueryContext(r.Context(), "SELECT id,name FROM spend_apps WHERE merchant_id=$1 ORDER BY name,id", m.MerchantID)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a billApp
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return 0, nil, err
		}
		page.Apps = append(page.Apps, a)
	}
	return status, page, rows.Err()
}
func productBill(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	user := r.URL.Query().Get("user_ref")
	if !clientID.MatchString(user) || r.URL.Query().Has("app_id") {
		return spendError(w, 400, "invalid_scope", "Supply the signed-in user's reference. The key determines the product.")
	}
	return readBill(w, r, tx, p.merchant, p.app, user)
}
func merchantBillOrder(w http.ResponseWriter, r *http.Request, tx *sql.Tx, m member) (int, any, error) {
	return billOrder(r, tx, m.MerchantID, "", "")
}
func productBillOrder(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p productIdentity) (int, any, error) {
	user := r.URL.Query().Get("user_ref")
	if !clientID.MatchString(user) || r.URL.Query().Has("app_id") {
		return spendError(w, 400, "invalid_scope", "Supply the signed-in user's reference. The key determines the product.")
	}
	return billOrder(r, tx, p.merchant, p.app, user)
}
func billOrder(r *http.Request, tx *sql.Tx, merchant, app, user string) (int, any, error) {
	data, err := spendJSON(r.Context(), tx, `SELECT to_jsonb(v) FROM (
 SELECT i.id,i.order_ref,c.app_id,c.user_ref,a.name AS app_name,i.state,q.payee,q.rail,i.account_id,
 q.amount AS purchase_minor,i.total-q.amount AS fee_minor,i.total AS total_minor,i.receipt,i.refund_receipt,i.reason,i.created_at,i.updated_at
 FROM spend_intents i JOIN spend_quotes q ON q.id=i.quote_id LEFT JOIN spend_consents c ON c.grant_id=i.grant_id LEFT JOIN spend_apps a ON a.id=c.app_id
 WHERE i.merchant_id=$1 AND i.id=$2 AND ($3='' OR c.app_id=$3) AND ($4='' OR c.user_ref=$4)) v`, merchant, r.PathValue("id"), app, user)
	return 200, data, err
}

const billScope = `merchant_id=$1 AND ($2='' OR app_id=$2) AND ($3='' OR user_ref=$3)`
const billPeriod = `((booked_at >= $4 AND booked_at < $5) OR ($6 AND booked_at IS NULL))`

func readBill(w http.ResponseWriter, r *http.Request, tx *sql.Tx, merchant, app, user string) (int, any, error) {
	q := r.URL.Query()
	f := billFilter{period: q.Get("period"), limit: 50}
	for name, values := range q {
		if len(values) != 1 {
			return spendError(w, 400, "invalid_filter", "Supply each filter once.")
		}
		switch name {
		case "period", "app_id", "user_ref", "limit", "snapshot", "before", "format":
		default:
			return spendError(w, 400, "invalid_filter", "Unknown statement filter.")
		}
	}
	if app != "" && !clientID.MatchString(app) || user != "" && !clientID.MatchString(user) {
		return spendError(w, 400, "invalid_filter", "Invalid product or user reference.")
	}
	if f.period == "" {
		f.period = time.Now().UTC().Format("2006-01")
	}
	var err error
	if f.period != "undated" {
		f.start, err = time.Parse("2006-01", f.period)
		if err != nil || f.start.Year() < 1 || f.start.Year() > 9998 || f.period > time.Now().UTC().Format("2006-01") {
			return spendError(w, 400, "invalid_period", "Use a UTC month YYYY-MM or undated.")
		}
		f.end = f.start.AddDate(0, 1, 0)
	} else {
		f.start = time.Unix(0, 0).UTC()
		f.end = f.start
	}
	if q.Has("limit") {
		f.limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || f.limit < 1 || f.limit > 500 {
			return spendError(w, 400, "invalid_limit", "Limit must be between 1 and 500.")
		}
	}
	if format := q.Get("format"); format != "" && format != "json" && format != "csv" {
		return spendError(w, 400, "invalid_format", "Choose json or csv.")
	}
	err = tx.QueryRowContext(r.Context(), "SELECT COALESCE(max(seq),0) FROM spend_bill_entries WHERE "+billScope, merchant, app, user).Scan(&f.snapshot)
	if err != nil {
		return 0, nil, err
	}
	if q.Has("snapshot") {
		n, e := strconv.ParseInt(q.Get("snapshot"), 10, 64)
		if e != nil || n < 0 || n > f.snapshot {
			return spendError(w, 400, "invalid_snapshot", "Use the original snapshot.")
		}
		f.snapshot = n
	}
	if q.Has("before") {
		f.before, err = strconv.ParseInt(q.Get("before"), 10, 64)
		if !q.Has("snapshot") || err != nil || f.before <= 0 || f.before > f.snapshot {
			return spendError(w, 400, "invalid_cursor", "Use the cursor and snapshot from the previous page.")
		}
	}
	page := billPage{Period: f.period, Currency: "USD", Snapshot: strconv.FormatInt(f.snapshot, 10), Entries: []billEntry{}}
	args := []any{merchant, app, user, f.start, f.end, f.period == "undated", f.snapshot}
	if q.Get("format") != "csv" {
		err = loadBillSummary(r, tx, args, &page.Summary)
		if err != nil {
			return 0, nil, err
		}
	}
	rows, err := tx.QueryContext(r.Context(), `SELECT seq,booked_at,kind,intent_id,order_ref,COALESCE(app_id,''),COALESCE(app_name,''),COALESCE(user_ref,''),
 account_id,payee,purchase,fee,refund,purchase+fee-refund,hold_delta,COALESCE(receipt,''),source FROM spend_bill_entries
 WHERE `+billScope+" AND "+billPeriod+` AND seq <= $7 AND ($8::bigint=0 OR seq<$8) ORDER BY seq DESC LIMIT $9`, append(args, f.before, f.limit+1)...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Entries) == f.limit {
			page.Next = page.Entries[f.limit-1].ID
			break
		}
		var e billEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Intent, &e.Reference, &e.App, &e.AppName, &e.User, &e.Account, &e.Payee, &e.Purchase, &e.Fee, &e.Refund, &e.Net, &e.Hold, &e.Receipt, &e.Source); err != nil {
			return 0, nil, err
		}
		page.Entries = append(page.Entries, e)
	}
	if err = rows.Err(); err != nil {
		return 0, nil, err
	}
	if q.Get("format") == "csv" {
		w.Header().Set("X-Bill-Snapshot", page.Snapshot)
		return billCSV(page)
	}
	return 200, page, nil
}
func loadBillSummary(r *http.Request, tx *sql.Tx, args []any, s *billSummary) error {
	// Historical refunds can overwrite the original confirmation timestamp. Show
	// uncertainty only in months intersecting the possible purchase time interval.
	err := tx.QueryRowContext(r.Context(), `WITH scoped AS (
 SELECT e.*,(`+billPeriod+`) AS in_period FROM spend_bill_entries e WHERE `+billScope+` AND seq<=$7)
 SELECT count(*) FILTER(WHERE in_period AND kind='purchase'),count(*) FILTER(WHERE in_period AND kind='refund'),
 COALESCE(sum(purchase) FILTER(WHERE in_period),0),COALESCE(sum(fee) FILTER(WHERE in_period),0),COALESCE(sum(refund) FILTER(WHERE in_period),0),
 CASE WHEN $6 OR ($5<=(SELECT started_at FROM spend_bill_migration WHERE id) AND EXISTS (
 SELECT 1 FROM spend_intents i LEFT JOIN spend_consents c ON c.grant_id=i.grant_id
 WHERE i.merchant_id=$1 AND ($2='' OR c.app_id=$2) AND ($3='' OR c.user_ref=$3) AND i.created_at<$5))
 THEN NULL ELSE COALESCE(sum(hold_delta) FILTER(WHERE booked_at<$5),0) END,
 count(*) FILTER(WHERE NOT $6 AND booked_at IS NULL AND possible_from<$5 AND possible_until>=$4)
 FROM scoped`, args...).Scan(&s.Purchases, &s.Refunds, &s.Principal, &s.Fee, &s.Refund, &s.Hold, &s.Undated)
	s.Net = s.Principal + s.Fee - s.Refund
	return err
}
func billCSV(page billPage) (int, any, error) {
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	header := []string{"entry_id", "booked_at_utc", "kind", "intent_id", "order_ref", "app_id", "app_name", "user_ref", "account_id", "payee", "currency", "purchase_minor", "fee_minor", "refund_minor", "net_minor", "hold_delta_minor", "receipt", "source"}
	if err := writer.Write(header); err != nil {
		return 0, nil, err
	}
	number := func(n int64) string { return strconv.FormatInt(n, 10) }
	for _, e := range page.Entries {
		at := ""
		if e.At != nil {
			at = e.At.UTC().Format(time.RFC3339Nano)
		}
		row := []string{e.ID, at, e.Kind, e.Intent, e.Reference, e.App, e.AppName, e.User, e.Account, e.Payee}
		for i := range row {
			row[i] = safeCSVText(row[i])
		}
		row = append(row, page.Currency, number(e.Purchase), number(e.Fee), number(e.Refund), number(e.Net), number(e.Hold), safeCSVText(e.Receipt), e.Source)
		if err := writer.Write(row); err != nil {
			return 0, nil, err
		}
	}
	writer.Flush()
	return 200, settlementCSV{data: buffer.Bytes(), name: "agent-bill-" + page.Period + ".csv", nextAfter: page.Next}, writer.Error()
}
