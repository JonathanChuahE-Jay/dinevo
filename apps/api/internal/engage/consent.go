package engage

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/notify"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

var channels = map[string]bool{"email": true, "whatsapp": true, "push": true, "sms": true}

func (m *Module) getConsents(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT DISTINCT ON (merchant_id, channel, purpose) merchant_id,channel,purpose,granted,created_at FROM consents WHERE customer_id=$1 ORDER BY merchant_id,channel,purpose,id DESC`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	type row struct {
		MerchantID *uuid.UUID `json:"merchant_id"`
		Channel    string     `json:"channel"`
		Purpose    string     `json:"purpose"`
		Granted    bool       `json:"granted"`
		At         time.Time  `json:"updated_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.MerchantID, &x.Channel, &x.Purpose, &x.Granted, &x.At)
		return x, err
	})
}

// setConsent appends a new consent decision (the history is never rewritten).
func (m *Module) setConsent(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		MerchantID *uuid.UUID `json:"merchant_id"`
		Channel    string     `json:"channel"`
		Purpose    string     `json:"purpose"`
		Granted    bool       `json:"granted"`
		Source     string     `json:"source"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if !channels[in.Channel] || (in.Purpose != "marketing" && in.Purpose != "service") {
		return nil, httpx.BadRequest("invalid channel or purpose")
	}
	if in.Source == "" {
		in.Source = "app"
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO consents(customer_id,merchant_id,channel,purpose,granted,source) VALUES($1,$2,$3,$4,$5,$6)`, id.CustomerID, in.MerchantID, in.Channel, in.Purpose, in.Granted, in.Source)
	return map[string]any{"ok": true}, err
}

func (m *Module) pushToken(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Token    string `json:"token"`
		Platform string `json:"platform"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.Token) < 8 || len(in.Token) > 300 {
		return nil, httpx.BadRequest("invalid token")
	}
	if in.Platform == "" {
		in.Platform = "expo"
	}
	// A device token belongs to whoever registered it last (device changes hands on login).
	_, err := tx.Exec(r.Context(), `INSERT INTO push_tokens(customer_id,token,platform) VALUES($1,$2,$3) ON CONFLICT (token) DO UPDATE SET customer_id=$1`, id.CustomerID, in.Token, in.Platform)
	return map[string]any{"ok": true}, err
}

// exportData returns everything held about the customer (data-access right).
func (m *Module) exportData(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	out := map[string]any{}
	q := func(key, sql string) error {
		rows, err := tx.Query(r.Context(), `SELECT coalesce(json_agg(t),'[]'::json) FROM (`+sql+`) t`, id.CustomerID)
		if err != nil {
			return err
		}
		defer rows.Close()
		var raw []byte
		if rows.Next() {
			if err := rows.Scan(&raw); err != nil {
				return err
			}
		}
		out[key] = jsonRaw(raw)
		return rows.Err()
	}
	for k, s := range map[string]string{
		"profile":       `SELECT id,email,phone,name,locale,birthday,created_at FROM customers WHERE id=$1`,
		"orders":        `SELECT id,merchant_id,total_cents,status,created_at FROM orders WHERE customer_id=$1`,
		"reservations":  `SELECT id,merchant_id,guest_name,party_size,starts_at,status FROM reservations WHERE customer_id=$1`,
		"loyalty":       `SELECT merchant_id,points,stamps,tier FROM loyalty_accounts WHERE customer_id=$1`,
		"reviews":       `SELECT id,merchant_id,rating,body,created_at FROM reviews WHERE customer_id=$1`,
		"consents":      `SELECT merchant_id,channel,purpose,granted,source,created_at FROM consents WHERE customer_id=$1 ORDER BY id`,
		"conversations": `SELECT id,merchant_id,subject,last_message_at FROM conversations WHERE customer_id=$1`,
	} {
		if err := q(k, s); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// unsubscribe is the one-click link in marketing emails: token = customer id + merchant id signed by lookup.
// To avoid a forgeable endpoint it requires an unguessable per-notification token (the notification's dedupe/payload id).
func (m *Module) unsubscribe(r *http.Request, tx pgx.Tx) (any, error) {
	token := strings.TrimSpace(web.Param(r, "token"))
	var cust uuid.UUID
	var merchant *uuid.UUID
	var channel string
	err := tx.QueryRow(r.Context(), `SELECT customer_id,merchant_id,channel FROM notifications WHERE payload->>'unsubscribe_token'=$1 LIMIT 1`, token).Scan(&cust, &merchant, &channel)
	if err != nil {
		return nil, httpx.NotFound("link")
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO consents(customer_id,merchant_id,channel,purpose,granted,source) VALUES($1,$2,$3,'marketing',false,'unsubscribe_link')`, cust, merchant, channel)
	return map[string]any{"ok": true}, err
}

// ---- campaigns ----

type Campaign struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	Channel      string     `json:"channel"`
	Subject      string     `json:"subject"`
	Body         string     `json:"body"`
	ReengageDays int        `json:"reengage_days"`
	VoucherCents int64      `json:"voucher_cents"`
	Enabled      bool       `json:"enabled"`
	LastRunAt    *time.Time `json:"last_run_at"`
}

func (m *Module) listCampaigns(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,name,kind,channel,subject,body,reengage_days,voucher_cents,enabled,last_run_at FROM campaigns ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Campaign, error) {
		var c Campaign
		err := rs.Scan(&c.ID, &c.Name, &c.Kind, &c.Channel, &c.Subject, &c.Body, &c.ReengageDays, &c.VoucherCents, &c.Enabled, &c.LastRunAt)
		return c, err
	})
}

func (m *Module) createCampaign(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Campaign
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Body) == "" || len(in.Body) > 1000 || !channels[in.Channel] ||
		(in.Kind != "birthday" && in.Kind != "reengage" && in.Kind != "manual") || in.VoucherCents < 0 {
		return nil, httpx.BadRequest("name, body, kind (birthday|reengage|manual) and channel are required")
	}
	if in.ReengageDays <= 0 {
		in.ReengageDays = 30
	}
	err := tx.QueryRow(r.Context(), `INSERT INTO campaigns(merchant_id,name,kind,channel,subject,body,reengage_days,voucher_cents) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id,enabled`,
		id.MerchantID, in.Name, in.Kind, in.Channel, in.Subject, in.Body, in.ReengageDays, in.VoucherCents).Scan(&in.ID, &in.Enabled)
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "campaign.create", EntityType: "campaign", EntityID: in.ID.String(), After: in})
}

// runCampaign queues marketing messages to eligible members. Consent is enforced inside notify.Enqueue:
// customers without an explicit marketing opt-in for this merchant+channel are skipped (and counted).
func (m *Module) runCampaign(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var c Campaign
	if err := tx.QueryRow(r.Context(), `SELECT id,name,kind,channel,subject,body,reengage_days,voucher_cents,enabled,last_run_at FROM campaigns WHERE id=$1 FOR UPDATE`, cid).
		Scan(&c.ID, &c.Name, &c.Kind, &c.Channel, &c.Subject, &c.Body, &c.ReengageDays, &c.VoucherCents, &c.Enabled, &c.LastRunAt); err != nil {
		return nil, httpx.NotFound("campaign")
	}
	if !c.Enabled {
		return nil, httpx.Conflict("disabled", "this campaign is disabled")
	}
	if c.LastRunAt != nil && time.Since(*c.LastRunAt) < 20*time.Hour {
		return nil, httpx.Conflict("ran_recently", "this campaign already ran in the last 20 hours")
	}
	// Audience: the merchant's loyalty members (customers who have transacted here).
	// Every audience query takes exactly one parameter ($1 = re-engage days) so the
	// argument list is always valid; there is deliberately no "fallback to everyone".
	var where string
	switch c.Kind {
	case "reengage":
		where = ` AND (a.last_order_at IS NULL OR a.last_order_at < now() - make_interval(days => $1))`
	case "birthday":
		where = ` AND a.customer_id IN (SELECT birthday_members(a.merchant_id)) AND $1::int > 0`
	default: // manual: all members
		where = ` AND $1::int > 0`
	}
	rows, err := tx.Query(r.Context(), `SELECT a.customer_id FROM loyalty_accounts a WHERE true`+where, c.ReengageDays)
	if err != nil {
		return nil, err
	}
	var audience []uuid.UUID
	for rows.Next() {
		var u uuid.UUID
		if err := rows.Scan(&u); err != nil {
			rows.Close()
			return nil, err
		}
		audience = append(audience, u)
	}
	rows.Close()
	merchant := id.MerchantID
	day := time.Now().Format("2006-01-02")
	queued, skipped := 0, 0
	for _, cust := range audience {
		ok, err := notify.Consented(r.Context(), tx, cust, &merchant, c.Channel, "marketing")
		if err != nil {
			return nil, err
		}
		if !ok {
			skipped++
			continue
		}
		if c.VoucherCents > 0 {
			// Personal single-use voucher attached to the message.
			if _, err := tx.Exec(r.Context(), `INSERT INTO vouchers(merchant_id,code,description,kind,value,max_uses,customer_id,expires_at) VALUES($1,$2,$3,'fixed',$4,1,$5,now()+interval '30 days')`,
				merchant, "C"+strings.ToUpper(strings.ReplaceAll(uuid.NewString()[:10], "-", "")), c.Name, c.VoucherCents, cust); err != nil {
				return nil, err
			}
		}
		payload := map[string]any{"subject": c.Subject, "body": c.Body, "campaign": c.Name, "unsubscribe_token": uuid.NewString()}
		if err := notify.Enqueue(r.Context(), tx, &merchant, cust, c.Channel, "marketing", "campaign", payload, "camp-"+c.ID.String()+"-"+cust.String()+"-"+day); err != nil {
			return nil, err
		}
		queued++
	}
	if _, err := tx.Exec(r.Context(), `UPDATE campaigns SET last_run_at=now() WHERE id=$1`, c.ID); err != nil {
		return nil, err
	}
	return map[string]any{"queued": queued, "skipped_no_consent": skipped}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "campaign.run", EntityType: "campaign", EntityID: c.ID.String(), Meta: map[string]any{"queued": queued, "skipped": skipped}})
}
