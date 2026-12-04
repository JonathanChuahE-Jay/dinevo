// Package receipt renders receipts as plain text, ESC/POS bytes and HTML, and
// queues print jobs that a small local print bridge pulls and sends to
// network (port 9100) or USB printers.
package receipt

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
)

type Data struct {
	Merchant string
	Branch   string
	Address  string
	TaxLabel string
	Order    *order.Order
	Payments []payment.Payment
	Cashier  string
	Width    int // characters per line (48 for 80mm, 32 for 58mm)
}

func money(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

func pad(l, r string, w int) string {
	gap := w - utf8.RuneCountInString(l) - utf8.RuneCountInString(r)
	if gap < 1 {
		// truncate the left part to make room
		max := w - utf8.RuneCountInString(r) - 1
		if max < 1 {
			max = 1
		}
		rs := []rune(l)
		if len(rs) > max {
			l = string(rs[:max])
		}
		gap = 1
	}
	return l + strings.Repeat(" ", gap) + r
}

func center(s string, w int) string {
	n := utf8.RuneCountInString(s)
	if n >= w {
		return s
	}
	return strings.Repeat(" ", (w-n)/2) + s
}

// Text renders a monospaced receipt.
func Text(d Data) string {
	w := d.Width
	if w == 0 {
		w = 48
	}
	o := d.Order
	var b strings.Builder
	line := strings.Repeat("-", w)
	b.WriteString(center(d.Merchant, w) + "\n")
	if d.Branch != "" {
		b.WriteString(center(d.Branch, w) + "\n")
	}
	if d.Address != "" {
		b.WriteString(center(d.Address, w) + "\n")
	}
	b.WriteString(line + "\n")
	no := o.LocalRef
	if o.OrderNo != nil {
		no = fmt.Sprintf("#%d", *o.OrderNo)
	}
	b.WriteString(pad("Order "+no, strings.ReplaceAll(o.Type, "_", " "), w) + "\n")
	if o.TableName != nil {
		b.WriteString("Table: " + *o.TableName + "\n")
	}
	b.WriteString(pad(o.CreatedAt.Format("02 Jan 2006 15:04"), d.Cashier, w) + "\n")
	b.WriteString(line + "\n")
	for _, l := range o.Lines {
		if l.Status == "cancelled" {
			continue
		}
		name := l.Name
		if l.VariantName != "" {
			name += " (" + l.VariantName + ")"
		}
		b.WriteString(pad(fmt.Sprintf("%dx %s", l.Qty, name), money(l.LineTotalCents), w) + "\n")
		var mods []struct {
			Name string `json:"name"`
		}
		_ = jsonUnmarshal(l.Modifiers, &mods)
		for _, m := range mods {
			b.WriteString("   + " + m.Name + "\n")
		}
		if l.Note != "" {
			b.WriteString("   * " + l.Note + "\n")
		}
	}
	b.WriteString(line + "\n")
	b.WriteString(pad("Subtotal", money(o.SubtotalCents), w) + "\n")
	if o.DiscountCents > 0 {
		b.WriteString(pad("Discount", "-"+money(o.DiscountCents), w) + "\n")
	}
	if o.ServiceChargeCents > 0 {
		b.WriteString(pad(fmt.Sprintf("Service charge %.0f%%", float64(o.ServiceChargeBps)/100), money(o.ServiceChargeCents), w) + "\n")
	}
	if o.TaxCents > 0 || o.TaxRateBps > 0 {
		label := d.TaxLabel
		if o.TaxInclusive {
			label += " (incl.)"
		}
		b.WriteString(pad(fmt.Sprintf("%s %.0f%%", label, float64(o.TaxRateBps)/100), money(o.TaxCents), w) + "\n")
	}
	if o.RoundingCents != 0 {
		b.WriteString(pad("Rounding", money(o.RoundingCents), w) + "\n")
	}
	b.WriteString(pad("TOTAL", money(o.TotalCents), w) + "\n")
	b.WriteString(line + "\n")
	for _, p := range d.Payments {
		if p.Status != "captured" {
			continue
		}
		b.WriteString(pad(strings.ToUpper(strings.ReplaceAll(p.Method, "_", " ")), money(p.AmountCents), w) + "\n")
		if p.TenderedCents != nil {
			b.WriteString(pad("  Tendered", money(*p.TenderedCents), w) + "\n")
			b.WriteString(pad("  Change", money(p.ChangeCents), w) + "\n")
		}
		if p.RefundedCents > 0 {
			b.WriteString(pad("  Refunded", "-"+money(p.RefundedCents), w) + "\n")
		}
	}
	b.WriteString("\n" + center("Thank you!", w) + "\n")
	return b.String()
}

// ESCPOS wraps the text receipt with printer init, a feed and a partial cut.
// Text is sent as CP437-safe ASCII; non-ASCII characters are replaced by '?'.
func ESCPOS(d Data) []byte {
	var b bytes.Buffer
	b.Write([]byte{0x1b, 0x40}) // initialise
	for _, r := range Text(d) {
		if r == '\n' || (r >= 32 && r < 127) {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	b.Write([]byte{0x1b, 0x64, 0x04}) // feed 4 lines
	b.Write([]byte{0x1d, 0x56, 0x42, 0x00})
	return b.Bytes()
}

// KitchenESCPOS prints a kitchen chit without prices.
func KitchenESCPOS(branch string, o *order.Order, width int) []byte {
	if width == 0 {
		width = 48
	}
	var b bytes.Buffer
	b.Write([]byte{0x1b, 0x40, 0x1d, 0x21, 0x11}) // double size
	no := o.LocalRef
	if o.OrderNo != nil {
		no = fmt.Sprintf("#%d", *o.OrderNo)
	}
	t := "KITCHEN " + no
	if o.TableName != nil {
		t += "  T:" + *o.TableName
	}
	b.WriteString(asciiOnly(t) + "\n")
	b.Write([]byte{0x1d, 0x21, 0x00})
	b.WriteString(asciiOnly(strings.ReplaceAll(o.Type, "_", " ")+"  "+time.Now().Format("15:04")) + "\n" + strings.Repeat("-", width) + "\n")
	for _, l := range o.Lines {
		if l.Status == "cancelled" {
			continue
		}
		name := l.Name
		if l.VariantName != "" {
			name += " (" + l.VariantName + ")"
		}
		b.WriteString(asciiOnly(fmt.Sprintf("%dx %s", l.Qty, name)) + "\n")
		var mods []struct {
			Name string `json:"name"`
		}
		_ = jsonUnmarshal(l.Modifiers, &mods)
		for _, m := range mods {
			b.WriteString("   + " + asciiOnly(m.Name) + "\n")
		}
		if l.Note != "" {
			b.WriteString("   * " + asciiOnly(l.Note) + "\n")
		}
	}
	b.Write([]byte{0x1b, 0x64, 0x04, 0x1d, 0x56, 0x42, 0x00})
	return b.Bytes()
}

func asciiOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 32 && r < 127 {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

// HTML renders a printable receipt page (digital receipt).
func HTML(d Data) string {
	return `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Receipt</title>` +
		`<style>body{font-family:ui-monospace,Menlo,monospace;max-width:420px;margin:16px auto;padding:0 12px}pre{white-space:pre-wrap}</style>` +
		`<pre>` + html.EscapeString(Text(d)) + `</pre>`
}

// ---- HTTP + print queue ----

type Module struct {
	DB       *db.DB
	Orders   *order.Service
	Payments *payment.Service
}

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/orders/{id}/receipt", h(m.get))
	r.Method("POST", "/orders/{id}/print", h(m.enqueue))
	r.Method("GET", "/branches/{id}/print-jobs/pending", h(m.pending))
	r.Method("POST", "/print-jobs/{id}/result", h(m.result))
}

func (m *Module) load(r *http.Request, tx pgx.Tx, id *httpx.Identity, oid uuid.UUID, width int) (Data, error) {
	o, err := m.Orders.Get(r.Context(), tx, oid, false)
	if err != nil {
		return Data{}, err
	}
	if !id.CanBranch(o.BranchID) {
		return Data{}, httpx.Forbidden("no access to this branch")
	}
	ps, err := m.Payments.ListForOrder(r.Context(), tx, oid)
	if err != nil {
		return Data{}, err
	}
	d := Data{Order: o, Payments: ps, Width: width}
	if err := tx.QueryRow(r.Context(), `SELECT m.name,b.name,b.address,b.tax_label FROM branches b JOIN merchants m ON m.id=b.merchant_id WHERE b.id=$1`, o.BranchID).
		Scan(&d.Merchant, &d.Branch, &d.Address, &d.TaxLabel); err != nil {
		return d, err
	}
	var by *string
	_ = tx.QueryRow(r.Context(), `SELECT created_by::text FROM orders WHERE id=$1`, oid).Scan(&by)
	return d, nil
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermOrderView)
	if err != nil {
		return err
	}
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	var d Data
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
		d, e = m.load(r, tx, id, oid, 0)
		return
	})
	if err != nil {
		return err
	}
	switch r.URL.Query().Get("format") {
	case "html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(HTML(d)))
	case "escpos":
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(ESCPOS(d))
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(Text(d)))
	}
	return nil
}

// enqueue queues a receipt (or kitchen chit) for the branch's printer.
func (m *Module) enqueue(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermOrderView)
	if err != nil {
		return err
	}
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		kind = "receipt"
	}
	if kind != "receipt" && kind != "kitchen" {
		return httpx.BadRequest("kind must be receipt or kitchen")
	}
	var jobID uuid.UUID
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var pid *uuid.UUID
		var width int
		o, err := m.Orders.Get(r.Context(), tx, oid, false)
		if err != nil {
			return err
		}
		if !id.CanBranch(o.BranchID) {
			return httpx.Forbidden("no access to this branch")
		}
		_ = tx.QueryRow(r.Context(), `SELECT id,paper_width FROM printers WHERE branch_id=$1 AND kind=$2 AND active ORDER BY name LIMIT 1`, o.BranchID, kind).Scan(&pid, &width)
		if pid == nil {
			return httpx.Conflict("no_printer", "no active "+kind+" printer is configured for this branch")
		}
		d, err := m.load(r, tx, id, oid, width)
		if err != nil {
			return err
		}
		var payload []byte
		if kind == "kitchen" {
			payload = KitchenESCPOS(d.Branch, d.Order, width)
		} else {
			payload = ESCPOS(d)
		}
		return tx.QueryRow(r.Context(), `INSERT INTO print_jobs(merchant_id,branch_id,printer_id,kind,order_id,payload) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`,
			id.MerchantID, o.BranchID, pid, kind, oid, payload).Scan(&jobID)
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 202, map[string]any{"job_id": jobID})
	return nil
}

// pending is polled by the local print bridge; it returns raw bytes (base64) plus printer address.
func (m *Module) pending(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermPrinters)
	if err != nil {
		return err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	if !id.CanBranch(bid) {
		return httpx.Forbidden("no access to this branch")
	}
	type job struct {
		ID      uuid.UUID `json:"id"`
		Kind    string    `json:"kind"`
		Host    string    `json:"host"`
		Port    int       `json:"port"`
		Payload []byte    `json:"payload_base64"`
	}
	out := []job{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT j.id,j.kind,coalesce(p.host,''),coalesce(p.port,9100),j.payload FROM print_jobs j LEFT JOIN printers p ON p.id=j.printer_id
			WHERE j.branch_id=$1 AND j.status='pending' AND j.attempts<5 ORDER BY j.created_at LIMIT 20 FOR UPDATE OF j SKIP LOCKED`, bid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var j job
			if err := rows.Scan(&j.ID, &j.Kind, &j.Host, &j.Port, &j.Payload); err != nil {
				return err
			}
			out = append(out, j)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) result(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermPrinters)
	if err != nil {
		return err
	}
	jid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "job id")
	if err != nil {
		return err
	}
	var in struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var tag int64
		if in.OK {
			ct, err := tx.Exec(r.Context(), `UPDATE print_jobs SET status='printed',printed_at=now(),attempts=attempts+1 WHERE id=$1`, jid)
			if err != nil {
				return err
			}
			tag = ct.RowsAffected()
		} else {
			ct, err := tx.Exec(r.Context(), `UPDATE print_jobs SET attempts=attempts+1,last_error=$2,status=CASE WHEN attempts+1>=5 THEN 'failed' ELSE status END WHERE id=$1`, jid, in.Error)
			if err != nil {
				return err
			}
			tag = ct.RowsAffected()
		}
		if tag == 0 {
			return httpx.NotFound("print job")
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}
