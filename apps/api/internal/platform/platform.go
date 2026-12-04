// Package platform holds Super Admin operations beyond merchants: webhooks & API keys
// (merchant integrations), support cases/disputes/moderation, and system health.
package platform

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB     *db.DB
	Client *http.Client
	// AllowPrivate lets tests deliver to loopback servers. Never set in production.
	AllowPrivate bool
}

func New(d *db.DB) *Module { return &Module{DB: d} }

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	rt.Tenant("GET", "/integrations/api-keys", auth.PermIntegrations, 200, m.listKeys)
	rt.Tenant("POST", "/integrations/api-keys", auth.PermIntegrations, 201, m.createKey)
	rt.Tenant("DELETE", "/integrations/api-keys/{id}", auth.PermIntegrations, 200, m.revokeKey)
	rt.Tenant("GET", "/integrations/webhooks", auth.PermIntegrations, 200, m.listHooks)
	rt.Tenant("POST", "/integrations/webhooks", auth.PermIntegrations, 201, m.createHook)
	rt.Tenant("DELETE", "/integrations/webhooks/{id}", auth.PermIntegrations, 200, m.deleteHook)
	rt.Tenant("GET", "/integrations/webhooks/{id}/deliveries", auth.PermIntegrations, 200, m.deliveries)
	rt.Tenant("POST", "/support/cases", auth.PermSupport, 201, m.merchantCase)
	rt.Customer("POST", "/customer/support/cases", 201, m.customerCase)
	rt.Admin("GET", "/admin/support/cases", 200, m.adminCases)
	rt.Admin("POST", "/admin/support/cases/{id}/resolve", 200, m.adminResolve)
	rt.Admin("POST", "/admin/reviews/{id}/moderate", 200, m.adminModerateReview)
	rt.Admin("GET", "/admin/flagged-reviews", 200, m.adminFlagged)
	rt.Admin("GET", "/admin/health", 200, m.health)
	rt.Admin("POST", "/admin/customers/{id}/status", 200, m.adminCustomerStatus)
	m.brandingRoutes(rt)
}

// ---- API keys ----

var validScopes = map[string]bool{"read": true, "orders:read": true, "menu:read": true}

func (m *Module) createKey(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 80 {
		return nil, httpx.BadRequest("name required")
	}
	if len(in.Scopes) == 0 {
		in.Scopes = []string{"read"}
	}
	for _, s := range in.Scopes {
		if !validScopes[s] {
			return nil, httpx.BadRequest("unknown scope " + s)
		}
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	key := "ros_" + hex.EncodeToString(b)
	h := sha256.Sum256([]byte(key))
	var kid uuid.UUID
	if err := tx.QueryRow(r.Context(), `INSERT INTO api_keys(merchant_id,name,prefix,key_hash,scopes) VALUES($1,$2,$3,$4,$5) RETURNING id`, id.MerchantID, in.Name, key[:10], hex.EncodeToString(h[:]), in.Scopes).Scan(&kid); err != nil {
		return nil, err
	}
	// The secret is shown exactly once; only its hash is stored.
	return map[string]any{"id": kid, "key": key, "note": "Copy this key now; it cannot be shown again."}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "apikey.create", EntityType: "api_key", EntityID: kid.String()})
}

func (m *Module) listKeys(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,name,prefix,scopes,active,last_used_at,created_at FROM api_keys ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID       uuid.UUID  `json:"id"`
		Name     string     `json:"name"`
		Prefix   string     `json:"prefix"`
		Scopes   []string   `json:"scopes"`
		Active   bool       `json:"active"`
		LastUsed *time.Time `json:"last_used_at"`
		At       time.Time  `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Name, &x.Prefix, &x.Scopes, &x.Active, &x.LastUsed, &x.At)
		return x, err
	})
}

func (m *Module) revokeKey(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	kid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(r.Context(), `UPDATE api_keys SET active=false WHERE id=$1`, kid)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("api key")
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "apikey.revoke", EntityType: "api_key", EntityID: kid.String()})
}

// AuthenticateKey resolves a bearer API key to a read-only tenant identity (used by /v1/api/* routes).
func (m *Module) AuthenticateKey(ctx context.Context, key string) (*httpx.Identity, []string, error) {
	h := sha256.Sum256([]byte(key))
	var merchant uuid.UUID
	var scopes []string
	var kid uuid.UUID
	err := m.DB.Platform.QueryRow(ctx, `SELECT k.id,k.merchant_id,k.scopes FROM api_keys k JOIN merchants m ON m.id=k.merchant_id WHERE k.key_hash=$1 AND k.active AND m.status='active'`, hex.EncodeToString(h[:])).Scan(&kid, &merchant, &scopes)
	if err != nil {
		return nil, nil, httpx.Unauthorized("invalid api key")
	}
	_, _ = m.DB.Platform.Exec(ctx, `UPDATE api_keys SET last_used_at=now() WHERE id=$1`, kid)
	return httpx.SystemIdentity(merchant, auth.PermOrderView, auth.PermMenuView), scopes, nil
}

// ---- webhooks ----

var webhookEvents = map[string]bool{"order.paid": true, "order.placed": true, "order.status": true}

// safeURL rejects non-https and private/loopback/link-local targets (SSRF protection).
func (m *Module) safeURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return httpx.BadRequest("webhook url must be https")
	}
	if m.AllowPrivate {
		return nil
	}
	ips, err := net.LookupIP(u.Hostname())
	if err != nil || len(ips) == 0 {
		return httpx.BadRequest("webhook host does not resolve")
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return httpx.BadRequest("webhook url must not point to a private address")
		}
	}
	return nil
}

func (m *Module) createHook(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if err := m.safeURL(in.URL); err != nil {
		return nil, err
	}
	if len(in.Events) == 0 {
		return nil, httpx.BadRequest("choose at least one event")
	}
	for _, e := range in.Events {
		if !webhookEvents[e] {
			return nil, httpx.BadRequest("unknown event " + e)
		}
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	secret := "whsec_" + hex.EncodeToString(b)
	var hid uuid.UUID
	if err := tx.QueryRow(r.Context(), `INSERT INTO webhook_endpoints(merchant_id,url,secret,events) VALUES($1,$2,$3,$4) RETURNING id`, id.MerchantID, in.URL, secret, in.Events).Scan(&hid); err != nil {
		return nil, err
	}
	return map[string]any{"id": hid, "secret": secret, "note": "Use this secret to verify the X-ROS-Signature header (HMAC-SHA256 of the raw body)."}, nil
}

func (m *Module) listHooks(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,url,events,active,created_at FROM webhook_endpoints ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID     uuid.UUID `json:"id"`
		URL    string    `json:"url"`
		Events []string  `json:"events"`
		Active bool      `json:"active"`
		At     time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.URL, &x.Events, &x.Active, &x.At)
		return x, err
	})
}

func (m *Module) deleteHook(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	hid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `DELETE FROM webhook_endpoints WHERE id=$1`, hid)
	return map[string]any{"ok": true}, err
}

func (m *Module) deliveries(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	hid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT id,event,status,attempts,response_code,last_error,created_at FROM webhook_deliveries WHERE endpoint_id=$1 ORDER BY id DESC LIMIT 100`, hid)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID      int64     `json:"id"`
		Event   string    `json:"event"`
		Status  string    `json:"status"`
		Tries   int       `json:"attempts"`
		Code    *int      `json:"response_code"`
		Err     string    `json:"last_error"`
		Created time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Event, &x.Status, &x.Tries, &x.Code, &x.Err, &x.Created)
		return x, err
	})
}

// Enqueue queues a delivery for every active endpoint subscribed to the event (same transaction as the change).
func Enqueue(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, event, eventID string, payload any) error {
	b, _ := json.Marshal(payload)
	_, err := tx.Exec(ctx, `INSERT INTO webhook_deliveries(merchant_id,endpoint_id,event,event_id,payload)
		SELECT $1,id,$2,$3,$4 FROM webhook_endpoints WHERE active AND $2=ANY(events) ON CONFLICT (endpoint_id,event_id) DO NOTHING`, merchant, event, eventID, b)
	return err
}

// Sign returns the hex HMAC-SHA256 signature receivers use to verify a delivery.
func Sign(secret string, body []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// DeliverOnce sends due deliveries with exponential back-off; 5 failures => failed (visible to the merchant).
func (m *Module) DeliverOnce(ctx context.Context, limit int) (int, error) {
	type job struct {
		id       int64
		url      string
		secret   string
		event    string
		eventID  string
		payload  []byte
		attempts int
	}
	var jobs []job
	err := m.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT d.id,e.url,e.secret,d.event,d.event_id,d.payload,d.attempts FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id=d.endpoint_id
			WHERE d.status='pending' AND d.available_at<=now() AND e.active ORDER BY d.id LIMIT $1 FOR UPDATE OF d SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var j job
			if err := rows.Scan(&j.id, &j.url, &j.secret, &j.event, &j.eventID, &j.payload, &j.attempts); err != nil {
				return err
			}
			jobs = append(jobs, j)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	c := m.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	for _, j := range jobs {
		body, _ := json.Marshal(map[string]any{"id": j.eventID, "event": j.event, "data": json.RawMessage(j.payload)})
		var code int
		var derr error
		if derr = m.safeURL(j.url); derr == nil {
			req, _ := http.NewRequestWithContext(ctx, "POST", j.url, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-ROS-Event", j.event)
			req.Header.Set("X-ROS-Signature", Sign(j.secret, body))
			res, err := c.Do(req)
			if err != nil {
				derr = err
			} else {
				code = res.StatusCode
				_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
				res.Body.Close()
				if code < 200 || code >= 300 {
					derr = fmt.Errorf("receiver returned %d", code)
				}
			}
		}
		switch {
		case derr == nil:
			_, _ = m.DB.Platform.Exec(ctx, `UPDATE webhook_deliveries SET status='delivered',delivered_at=now(),attempts=attempts+1,response_code=$2 WHERE id=$1`, j.id, code)
		case j.attempts+1 >= 5:
			_, _ = m.DB.Platform.Exec(ctx, `UPDATE webhook_deliveries SET status='failed',attempts=attempts+1,last_error=$2,response_code=NULLIF($3,0) WHERE id=$1`, j.id, derr.Error(), code)
		default:
			back := time.Duration(1<<uint(j.attempts)) * 30 * time.Second
			_, _ = m.DB.Platform.Exec(ctx, `UPDATE webhook_deliveries SET attempts=attempts+1,last_error=$2,response_code=NULLIF($3,0),available_at=$4 WHERE id=$1`, j.id, derr.Error(), code, time.Now().Add(back))
		}
	}
	return len(jobs), nil
}

func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := m.DeliverOnce(ctx, 50); err != nil {
				slog.Error("webhook delivery", "err", err)
			}
		}
	}
}

// ---- support / disputes / moderation ----

func (m *Module) merchantCase(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Kind    string     `json:"kind"`
		Subject string     `json:"subject"`
		Body    string     `json:"body"`
		OrderID *uuid.UUID `json:"order_id"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Kind != "support" && in.Kind != "dispute" && in.Kind != "abuse" {
		return nil, httpx.BadRequest("kind must be support, dispute or abuse")
	}
	if strings.TrimSpace(in.Subject) == "" || len(in.Subject) > 200 || len(in.Body) > 4000 {
		return nil, httpx.BadRequest("subject required")
	}
	var cid uuid.UUID
	err := tx.QueryRow(r.Context(), `INSERT INTO support_cases(merchant_id,kind,subject,body,order_id) VALUES($1,$2,$3,$4,$5) RETURNING id`, id.MerchantID, in.Kind, in.Subject, in.Body, in.OrderID).Scan(&cid)
	return map[string]any{"id": cid}, err
}

// customerCase files a case from a customer (platform tx; merchant_id taken from the order they own).
func (m *Module) customerCase(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Kind    string     `json:"kind"`
		Subject string     `json:"subject"`
		Body    string     `json:"body"`
		OrderID *uuid.UUID `json:"order_id"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Kind != "support" && in.Kind != "dispute" && in.Kind != "abuse" {
		return nil, httpx.BadRequest("kind must be support, dispute or abuse")
	}
	if strings.TrimSpace(in.Subject) == "" || len(in.Subject) > 200 || len(in.Body) > 4000 {
		return nil, httpx.BadRequest("subject required")
	}
	var merchant *uuid.UUID
	if in.OrderID != nil {
		var mid uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT merchant_id FROM orders WHERE id=$1 AND customer_id=$2`, *in.OrderID, id.CustomerID).Scan(&mid); err != nil {
			return nil, httpx.Forbidden("you can only raise a case about your own orders")
		}
		merchant = &mid
	}
	var cid uuid.UUID
	err := tx.QueryRow(r.Context(), `INSERT INTO support_cases(merchant_id,customer_id,kind,subject,body,order_id) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, merchant, id.CustomerID, in.Kind, in.Subject, in.Body, in.OrderID).Scan(&cid)
	return map[string]any{"id": cid}, err
}

func (m *Module) adminCases(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,merchant_id,kind,subject,body,order_id,status,resolution,created_at FROM support_cases WHERE ($1='' OR status=$1) ORDER BY created_at DESC LIMIT 200`, r.URL.Query().Get("status"))
	if err != nil {
		return nil, err
	}
	type row struct {
		ID         uuid.UUID  `json:"id"`
		MerchantID *uuid.UUID `json:"merchant_id"`
		Kind       string     `json:"kind"`
		Subject    string     `json:"subject"`
		Body       string     `json:"body"`
		OrderID    *uuid.UUID `json:"order_id"`
		Status     string     `json:"status"`
		Resolution string     `json:"resolution"`
		At         time.Time  `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.MerchantID, &x.Kind, &x.Subject, &x.Body, &x.OrderID, &x.Status, &x.Resolution, &x.At)
		return x, err
	})
}

func (m *Module) adminResolve(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status     string `json:"status"`
		Resolution string `json:"resolution"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Status != "in_progress" && in.Status != "resolved" && in.Status != "rejected" {
		return nil, httpx.BadRequest("status must be in_progress, resolved or rejected")
	}
	if (in.Status == "resolved" || in.Status == "rejected") && strings.TrimSpace(in.Resolution) == "" {
		return nil, httpx.BadRequest("a resolution note is required")
	}
	var merchant *uuid.UUID
	if err := tx.QueryRow(r.Context(), `UPDATE support_cases SET status=$2,resolution=$3,resolved_at=CASE WHEN $2 IN ('resolved','rejected') THEN now() END WHERE id=$1 RETURNING merchant_id`, cid, in.Status, in.Resolution).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("case")
	}
	mid := uuid.Nil
	if merchant != nil {
		mid = *merchant
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.case." + in.Status, EntityType: "support_case", EntityID: cid.String(), Meta: map[string]any{"resolution": in.Resolution}})
}

func (m *Module) adminFlagged(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,merchant_id,rating,body,status,created_at FROM reviews WHERE flagged ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID       uuid.UUID `json:"id"`
		Merchant uuid.UUID `json:"merchant_id"`
		Rating   int       `json:"rating"`
		Body     string    `json:"body"`
		Status   string    `json:"status"`
		At       time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Merchant, &x.Rating, &x.Body, &x.Status, &x.At)
		return x, err
	})
}

func (m *Module) adminModerateReview(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Action string `json:"action"` // hide | publish | dismiss_flag
		Reason string `json:"reason"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Reason) == "" {
		return nil, httpx.BadRequest("a reason is required")
	}
	set := map[string]string{"hide": "status='hidden'", "publish": "status='published'", "dismiss_flag": "flagged=false"}[in.Action]
	if set == "" {
		return nil, httpx.BadRequest("action must be hide, publish or dismiss_flag")
	}
	var merchant uuid.UUID
	if err := tx.QueryRow(r.Context(), `UPDATE reviews SET `+set+` WHERE id=$1 RETURNING merchant_id`, rid).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("review")
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, merchant, audit.Entry{Action: "admin.review." + in.Action, EntityType: "review", EntityID: rid.String(), Meta: map[string]any{"reason": in.Reason}})
}

func (m *Module) adminCustomerStatus(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if (in.Status != "active" && in.Status != "disabled") || strings.TrimSpace(in.Reason) == "" {
		return nil, httpx.BadRequest("status active|disabled and a reason are required")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE customers SET status=$2 WHERE id=$1 AND status<>'deleted'`, cid, in.Status)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("customer")
	}
	if in.Status == "disabled" {
		_, _ = tx.Exec(r.Context(), `UPDATE customer_refresh_tokens SET revoked_at=now() WHERE customer_id=$1 AND revoked_at IS NULL`, cid)
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, uuid.Nil, audit.Entry{Action: "admin.customer.status", EntityType: "customer", EntityID: cid.String(), Meta: map[string]any{"status": in.Status, "reason": in.Reason}})
}

// ---- health ----

func (m *Module) health(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	out := map[string]any{"time": time.Now().UTC()}
	var pendingNotif, failedNotif, pendingHooks, failedHooks, pendingEinv, openCases int
	q := func(dst *int, sql string) { _ = tx.QueryRow(r.Context(), sql).Scan(dst) }
	q(&pendingNotif, `SELECT count(*) FROM notifications WHERE status='pending'`)
	q(&failedNotif, `SELECT count(*) FROM notifications WHERE status='failed' AND created_at > now() - interval '24 hours'`)
	q(&pendingHooks, `SELECT count(*) FROM webhook_deliveries WHERE status='pending'`)
	q(&failedHooks, `SELECT count(*) FROM webhook_deliveries WHERE status='failed' AND created_at > now() - interval '24 hours'`)
	q(&pendingEinv, `SELECT count(*) FROM einvoices WHERE status IN ('pending','invalid')`)
	q(&openCases, `SELECT count(*) FROM support_cases WHERE status IN ('open','in_progress')`)
	var oldestNotif *time.Time
	_ = tx.QueryRow(r.Context(), `SELECT min(created_at) FROM notifications WHERE status='pending'`).Scan(&oldestNotif)
	var merchants, active, orders24 int
	q(&merchants, `SELECT count(*) FROM merchants`)
	q(&active, `SELECT count(*) FROM merchants WHERE status='active'`)
	q(&orders24, `SELECT count(*) FROM orders WHERE created_at > now() - interval '24 hours'`)
	var dbSize string
	_ = tx.QueryRow(r.Context(), `SELECT pg_size_pretty(pg_database_size(current_database()))`).Scan(&dbSize)
	status := "ok"
	if failedNotif > 0 || failedHooks > 0 || (oldestNotif != nil && time.Since(*oldestNotif) > 15*time.Minute) {
		status = "degraded"
	}
	out["status"] = status
	out["queues"] = map[string]any{"notifications_pending": pendingNotif, "notifications_failed_24h": failedNotif, "oldest_pending_notification": oldestNotif,
		"webhooks_pending": pendingHooks, "webhooks_failed_24h": failedHooks, "einvoices_awaiting_submission": pendingEinv}
	out["platform"] = map[string]any{"merchants": merchants, "active_merchants": active, "orders_24h": orders24, "open_support_cases": openCases, "database_size": dbSize}
	return out, nil
}
