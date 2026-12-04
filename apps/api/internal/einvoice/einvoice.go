// Package einvoice prepares LHDN MyInvois e-Invoice documents from completed orders
// and tracks their submission status.
//
// WHAT IS VERIFIED (from the public MyInvois SDK, sdk.myinvois.hasil.gov.my):
//   - submission is POST /api/v1.0/documentsubmissions/ with documents[] of
//     {format, document(base64), documentHash(SHA-256 hex), codeNumber};
//   - limits: 100 documents / 5 MB per submission, 300 KB per document, ~100 requests/minute;
//   - the response is 202 with submissionUID and accepted/rejected documents; final
//     validation is asynchronous;
//   - Invoice v1.1 requires supplier/buyer parties, line items, tax totals and an issuer
//     digital signature.
//
// WHAT IS NOT DONE HERE (needs the merchant's real credentials and certificate, and
// LHDN's current phase-in rules, which must be confirmed per merchant):
//   - OAuth login as taxpayer/intermediary and the digital signature (XAdES) over the document.
//     Those are behind the Submitter interface. The default Submitter refuses to submit and
//     marks documents 'pending' so nothing is silently dropped or falsely reported as valid.
package einvoice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/clock"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

const (
	MaxDocsPerSubmission = 100
	MaxSubmissionBytes   = 5 << 20
	MaxDocBytes          = 300 << 10
	GeneralPublicTIN     = "EI00000000010" // LHDN's placeholder TIN for general-public (B2C) buyers
)

// Settings are the merchant's legal identifiers.
type Settings struct {
	Enabled         bool   `json:"enabled"`
	TIN             string `json:"tin"`
	BRN             string `json:"brn"`
	MSIC            string `json:"msic_code"`
	SSTRegistration string `json:"sst_registration"`
	LegalName       string `json:"legal_name"`
	Address         string `json:"address"`
	ConsolidatedB2C bool   `json:"consolidated_b2c"`
}

// Doc is the neutral, structured form we store (and map to UBL JSON at submission).
type Doc struct {
	Version  string    `json:"e_invoice_version"`
	TypeCode string    `json:"type_code"` // 01 invoice, 02 credit note, 03 debit, 04 refund
	Number   string    `json:"code_number"`
	IssueAt  time.Time `json:"issue_at"`
	Currency string    `json:"currency"`
	Supplier Party     `json:"supplier"`
	Buyer    Party     `json:"buyer"`
	Lines    []Line    `json:"lines"`
	Totals   Totals    `json:"totals"`
	Note     string    `json:"note,omitempty"`
}

type Party struct {
	Name    string `json:"name"`
	TIN     string `json:"tin"`
	BRN     string `json:"brn,omitempty"`
	SST     string `json:"sst,omitempty"`
	MSIC    string `json:"msic,omitempty"`
	Address string `json:"address,omitempty"`
}

type Line struct {
	Description    string `json:"description"`
	Qty            int    `json:"qty"`
	UnitCents      int64  `json:"unit_price_cents"`
	TotalCents     int64  `json:"total_cents"`
	Classification string `json:"classification"` // 022 = Others (LHDN classification code)
}

type Totals struct {
	ExclTaxCents  int64 `json:"total_excluding_tax_cents"`
	TaxCents      int64 `json:"total_tax_cents"`
	InclTaxCents  int64 `json:"total_including_tax_cents"`
	DiscountCents int64 `json:"discount_cents"`
	ServiceCents  int64 `json:"service_charge_cents"`
	RoundingCents int64 `json:"rounding_cents"`
	PayableCents  int64 `json:"payable_cents"`
	TaxRateBps    int   `json:"tax_rate_bps"`
}

// Submitter sends documents to MyInvois. Implementations handle OAuth + signing.
type Submitter interface {
	Submit(ctx context.Context, docs []Package) (SubmitResult, error)
}

// Package is one document as it goes on the wire.
type Package struct {
	CodeNumber string
	Format     string // JSON
	Base64     string
	Hash       string
}

type SubmitResult struct {
	SubmissionUID string
	Accepted      map[string]string // codeNumber -> document uuid
	Rejected      map[string]string // codeNumber -> error
}

var ErrNotConfigured = errors.New("e-invoice submission is not configured for this platform (needs LHDN credentials and a signing certificate)")

type disabledSubmitter struct{}

func (disabledSubmitter) Submit(context.Context, []Package) (SubmitResult, error) {
	return SubmitResult{}, ErrNotConfigured
}

type Module struct {
	DB        *db.DB
	Submitter Submitter
}

func New(d *db.DB) *Module { return &Module{DB: d, Submitter: disabledSubmitter{}} }

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	rt.Tenant("GET", "/einvoice/settings", auth.PermEInvoice, 200, m.getSettings)
	rt.Tenant("PUT", "/einvoice/settings", auth.PermEInvoice, 200, m.putSettings)
	rt.Tenant("GET", "/einvoice/documents", auth.PermEInvoice, 200, m.list)
	rt.Tenant("POST", "/einvoice/orders/{id}", auth.PermEInvoice, 201, m.forOrder)
	rt.Tenant("POST", "/einvoice/consolidate", auth.PermEInvoice, 201, m.consolidate)
	rt.Tenant("POST", "/einvoice/submit", auth.PermEInvoice, 200, m.submit)
}

func (m *Module) loadSettings(ctx context.Context, tx pgx.Tx, merchant uuid.UUID) (Settings, error) {
	s := Settings{MSIC: "56101", ConsolidatedB2C: true}
	err := tx.QueryRow(ctx, `SELECT enabled,tin,brn,msic_code,sst_registration,legal_name,address,consolidated_b2c FROM einvoice_settings WHERE merchant_id=$1`, merchant).
		Scan(&s.Enabled, &s.TIN, &s.BRN, &s.MSIC, &s.SSTRegistration, &s.LegalName, &s.Address, &s.ConsolidatedB2C)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	return s, err
}

func (m *Module) getSettings(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	return m.loadSettings(r.Context(), tx, id.MerchantID)
}

func (m *Module) putSettings(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Settings
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.TIN, in.BRN = strings.TrimSpace(in.TIN), strings.TrimSpace(in.BRN)
	if in.Enabled && (in.TIN == "" || in.BRN == "" || strings.TrimSpace(in.LegalName) == "" || strings.TrimSpace(in.Address) == "") {
		return nil, httpx.BadRequest("TIN, BRN, legal name and address are required to enable e-invoicing")
	}
	if len(in.MSIC) != 5 {
		return nil, httpx.BadRequest("MSIC code must be 5 digits")
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO einvoice_settings(merchant_id,enabled,tin,brn,msic_code,sst_registration,legal_name,address,consolidated_b2c) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (merchant_id) DO UPDATE SET enabled=$2,tin=$3,brn=$4,msic_code=$5,sst_registration=$6,legal_name=$7,address=$8,consolidated_b2c=$9`,
		id.MerchantID, in.Enabled, in.TIN, in.BRN, in.MSIC, in.SSTRegistration, in.LegalName, in.Address, in.ConsolidatedB2C)
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "einvoice.settings", EntityType: "merchant", EntityID: id.MerchantID.String(), After: in})
}

// ---- building ----

func supplierParty(s Settings) Party {
	return Party{Name: s.LegalName, TIN: s.TIN, BRN: s.BRN, SST: s.SSTRegistration, MSIC: s.MSIC, Address: s.Address}
}

// BuildInvoice maps one paid order to a document. Amounts come straight from the order's stored totals.
func BuildInvoice(s Settings, number string, issue time.Time, o OrderData, buyer *Party) Doc {
	b := Party{Name: "General Public", TIN: GeneralPublicTIN}
	if buyer != nil {
		b = *buyer
	}
	d := Doc{Version: "1.1", TypeCode: "01", Number: number, IssueAt: issue.UTC(), Currency: o.Currency, Supplier: supplierParty(s), Buyer: b}
	for _, l := range o.Lines {
		d.Lines = append(d.Lines, Line{Description: l.Name, Qty: l.Qty, UnitCents: l.UnitCents, TotalCents: l.TotalCents, Classification: "022"})
	}
	excl := o.SubtotalCents - o.DiscountCents + o.ServiceCents
	if o.TaxInclusive {
		excl -= o.TaxCents
	}
	d.Totals = Totals{ExclTaxCents: excl, TaxCents: o.TaxCents, InclTaxCents: excl + o.TaxCents, DiscountCents: o.DiscountCents, ServiceCents: o.ServiceCents,
		RoundingCents: o.RoundingCents, PayableCents: o.TotalCents, TaxRateBps: o.TaxRateBps}
	return d
}

type OrderData struct {
	ID            uuid.UUID
	Currency      string
	SubtotalCents int64
	DiscountCents int64
	ServiceCents  int64
	TaxCents      int64
	RoundingCents int64
	TotalCents    int64
	TaxRateBps    int
	TaxInclusive  bool
	Lines         []struct {
		Name                  string
		Qty                   int
		UnitCents, TotalCents int64
	}
}

// Validate applies the checks LHDN would reject on, so merchants fix problems before submitting.
func Validate(d Doc) []string {
	var errs []string
	if d.Supplier.TIN == "" || d.Supplier.BRN == "" || d.Supplier.Name == "" {
		errs = append(errs, "supplier TIN, BRN and legal name are required")
	}
	if d.Buyer.TIN == "" || d.Buyer.Name == "" {
		errs = append(errs, "buyer TIN and name are required")
	}
	if len(d.Lines) == 0 {
		errs = append(errs, "at least one line is required")
	}
	var sum int64
	for _, l := range d.Lines {
		if l.Qty <= 0 || l.Description == "" {
			errs = append(errs, "every line needs a description and positive quantity")
			break
		}
		sum += l.TotalCents
	}
	if d.Totals.InclTaxCents != d.Totals.ExclTaxCents+d.Totals.TaxCents {
		errs = append(errs, "total including tax must equal total excluding tax plus tax")
	}
	if d.Totals.PayableCents != d.Totals.InclTaxCents+d.Totals.RoundingCents && d.Totals.PayableCents != d.Totals.InclTaxCents {
		errs = append(errs, "payable amount does not reconcile with tax-inclusive total and rounding")
	}
	if sum < d.Totals.DiscountCents {
		errs = append(errs, "discount exceeds line total")
	}
	return errs
}

// ToWire serialises a document (minified JSON) and computes its hash. Mapping to the full
// UBL JSON schema and signing happen in the Submitter, which owns the certificate.
func ToWire(d Doc) (Package, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return Package{}, err
	}
	if len(b) > MaxDocBytes {
		return Package{}, fmt.Errorf("document %s is %d bytes; the limit is %d", d.Number, len(b), MaxDocBytes)
	}
	h := sha256.Sum256(b)
	return Package{CodeNumber: d.Number, Format: "JSON", Base64: base64.StdEncoding.EncodeToString(b), Hash: hex.EncodeToString(h[:])}, nil
}

// Batches splits packages into submissions that respect the 100-document and 5 MB limits.
func Batches(pk []Package) [][]Package {
	var out [][]Package
	var cur []Package
	size := 0
	for _, p := range pk {
		n := len(p.Base64)
		if len(cur) > 0 && (len(cur) >= MaxDocsPerSubmission || size+n > MaxSubmissionBytes) {
			out = append(out, cur)
			cur, size = nil, 0
		}
		cur = append(cur, p)
		size += n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func (m *Module) nextNumber(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, prefix string) (string, error) {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*)+1 FROM einvoices WHERE merchant_id=$1`, merchant).Scan(&n); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%06d", prefix, n), nil
}

func (m *Module) loadOrder(ctx context.Context, tx pgx.Tx, oid uuid.UUID) (OrderData, string, error) {
	var o OrderData
	var status string
	err := tx.QueryRow(ctx, `SELECT id,currency,subtotal_cents,discount_cents,service_charge_cents,tax_cents,rounding_cents,total_cents,tax_rate_bps,tax_inclusive,status FROM orders WHERE id=$1`, oid).
		Scan(&o.ID, &o.Currency, &o.SubtotalCents, &o.DiscountCents, &o.ServiceCents, &o.TaxCents, &o.RoundingCents, &o.TotalCents, &o.TaxRateBps, &o.TaxInclusive, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, "", httpx.NotFound("order")
	}
	if err != nil {
		return o, "", err
	}
	rows, err := tx.Query(ctx, `SELECT name,qty,unit_price_cents,line_total_cents FROM order_lines WHERE order_id=$1 AND status<>'cancelled' ORDER BY created_at`, oid)
	if err != nil {
		return o, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var l struct {
			Name                  string
			Qty                   int
			UnitCents, TotalCents int64
		}
		if err := rows.Scan(&l.Name, &l.Qty, &l.UnitCents, &l.TotalCents); err != nil {
			return o, "", err
		}
		o.Lines = append(o.Lines, l)
	}
	return o, status, rows.Err()
}

func (m *Module) store(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, order *uuid.UUID, kind string, period *time.Time, d Doc) (uuid.UUID, error) {
	b, _ := json.Marshal(d)
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO einvoices(merchant_id,order_id,kind,period,buyer_tin,buyer_name,total_cents,tax_cents,document) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
		merchant, order, kind, period, d.Buyer.TIN, d.Buyer.Name, d.Totals.PayableCents, d.Totals.TaxCents, b).Scan(&id)
	return id, err
}

// forOrder issues a (B2B or named-buyer) e-invoice for one completed order. Idempotent per order.
func (m *Module) forOrder(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		BuyerName string `json:"buyer_name"`
		BuyerTIN  string `json:"buyer_tin"`
		BuyerBRN  string `json:"buyer_brn"`
		Address   string `json:"buyer_address"`
	}
	_ = web.Decode(r, &in)
	s, err := m.loadSettings(r.Context(), tx, id.MerchantID)
	if err != nil {
		return nil, err
	}
	if !s.Enabled {
		return nil, httpx.Conflict("einvoice_disabled", "e-invoicing is not enabled for this restaurant")
	}
	var existing uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT id FROM einvoices WHERE order_id=$1 AND kind='invoice'`, oid).Scan(&existing); err == nil {
		return map[string]any{"id": existing, "existing": true}, nil
	}
	o, status, err := m.loadOrder(r.Context(), tx, oid)
	if err != nil {
		return nil, err
	}
	if status != "completed" {
		return nil, httpx.Conflict("order_not_completed", "only completed, paid orders can be invoiced")
	}
	var buyer *Party
	if in.BuyerTIN != "" {
		if in.BuyerName == "" {
			return nil, httpx.BadRequest("buyer_name is required with a buyer TIN")
		}
		buyer = &Party{Name: in.BuyerName, TIN: strings.TrimSpace(in.BuyerTIN), BRN: in.BuyerBRN, Address: in.Address}
	}
	num, err := m.nextNumber(r.Context(), tx, id.MerchantID, "INV")
	if err != nil {
		return nil, err
	}
	doc := BuildInvoice(s, num, time.Now(), o, buyer)
	if errs := Validate(doc); len(errs) > 0 {
		return nil, httpx.BadRequest("document is not valid: " + strings.Join(errs, "; "))
	}
	did, err := m.store(r.Context(), tx, id.MerchantID, &oid, "invoice", nil, doc)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": did, "number": num, "status": "pending", "document": doc}, nil
}

// consolidate builds ONE consolidated B2C document for a day's receipts that were not individually invoiced
// (LHDN's allowance for general-public sales; confirm applicability for the merchant). Idempotent per day.
func (m *Module) consolidate(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Day string `json:"day"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	day, err := clock.ParseDate(in.Day)
	if err != nil || !day.Before(clock.StartOfToday()) {
		return nil, httpx.BadRequest("day must be a past date (YYYY-MM-DD)")
	}
	s, err := m.loadSettings(r.Context(), tx, id.MerchantID)
	if err != nil {
		return nil, err
	}
	if !s.Enabled || !s.ConsolidatedB2C {
		return nil, httpx.Conflict("consolidation_disabled", "consolidated B2C e-invoices are not enabled")
	}
	var existing uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT id FROM einvoices WHERE merchant_id=$1 AND period=$2 AND kind='consolidated'`, id.MerchantID, day).Scan(&existing); err == nil {
		return map[string]any{"id": existing, "existing": true}, nil
	}
	var cnt int
	var sub, disc, svc, tax, rnd, total int64
	err = tx.QueryRow(r.Context(), `SELECT count(*),coalesce(sum(subtotal_cents),0),coalesce(sum(discount_cents),0),coalesce(sum(service_charge_cents),0),coalesce(sum(tax_cents),0),coalesce(sum(rounding_cents),0),coalesce(sum(total_cents),0)
		FROM orders WHERE business_day=$1 AND status='completed' AND NOT EXISTS (SELECT 1 FROM einvoices e WHERE e.order_id=orders.id)`, day).Scan(&cnt, &sub, &disc, &svc, &tax, &rnd, &total)
	if err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, httpx.Conflict("nothing_to_consolidate", "no un-invoiced completed orders on that day")
	}
	num, err := m.nextNumber(r.Context(), tx, id.MerchantID, "CON")
	if err != nil {
		return nil, err
	}
	doc := Doc{Version: "1.1", TypeCode: "01", Number: num, IssueAt: time.Now().UTC(), Currency: "MYR", Supplier: supplierParty(s), Buyer: Party{Name: "General Public", TIN: GeneralPublicTIN},
		Lines:  []Line{{Description: fmt.Sprintf("Consolidated sales for %s (%d receipts)", in.Day, cnt), Qty: 1, UnitCents: sub, TotalCents: sub, Classification: "004"}},
		Totals: Totals{ExclTaxCents: sub - disc + svc, TaxCents: tax, InclTaxCents: sub - disc + svc + tax, DiscountCents: disc, ServiceCents: svc, RoundingCents: rnd, PayableCents: total},
		Note:   "Consolidated e-Invoice for general-public (B2C) transactions"}
	if errs := Validate(doc); len(errs) > 0 {
		return nil, httpx.BadRequest("document is not valid: " + strings.Join(errs, "; "))
	}
	did, err := m.store(r.Context(), tx, id.MerchantID, nil, "consolidated", &day, doc)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": did, "number": num, "receipts": cnt, "status": "pending", "total_cents": total}, nil
}

func (m *Module) list(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,kind,document->>'code_number',buyer_name,total_cents,tax_cents,status,submission_uid,validation_url,error,attempts,created_at FROM einvoices ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID       uuid.UUID `json:"id"`
		Kind     string    `json:"kind"`
		Number   string    `json:"number"`
		Buyer    string    `json:"buyer_name"`
		Total    int64     `json:"total_cents"`
		Tax      int64     `json:"tax_cents"`
		Status   string    `json:"status"`
		SubUID   string    `json:"submission_uid"`
		URL      string    `json:"validation_url"`
		Error    string    `json:"error"`
		Attempts int       `json:"attempts"`
		At       time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Kind, &x.Number, &x.Buyer, &x.Total, &x.Tax, &x.Status, &x.SubUID, &x.URL, &x.Error, &x.Attempts, &x.At)
		return x, err
	})
}

// submit sends pending documents in compliant batches. Failures are recorded per document; nothing is
// ever marked 'valid' unless the Submitter reports acceptance.
func (m *Module) submit(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,document FROM einvoices WHERE status IN ('pending','invalid') AND attempts < 5 ORDER BY created_at LIMIT 500 FOR UPDATE`)
	if err != nil {
		return nil, err
	}
	type pend struct {
		id  uuid.UUID
		doc Doc
	}
	var ps []pend
	for rows.Next() {
		var p pend
		var raw []byte
		if err := rows.Scan(&p.id, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &p.doc)
		ps = append(ps, p)
	}
	rows.Close()
	if len(ps) == 0 {
		return map[string]any{"submitted": 0, "message": "nothing to submit"}, nil
	}
	byNumber := map[string]uuid.UUID{}
	var pk []Package
	for _, p := range ps {
		w, err := ToWire(p.doc)
		if err != nil {
			_, _ = tx.Exec(r.Context(), `UPDATE einvoices SET status='invalid',error=$2 WHERE id=$1`, p.id, err.Error())
			continue
		}
		byNumber[w.CodeNumber] = p.id
		pk = append(pk, w)
	}
	accepted, rejected := 0, 0
	for _, batch := range Batches(pk) {
		res, err := m.Submitter.Submit(r.Context(), batch)
		if err != nil {
			for _, p := range batch {
				_, _ = tx.Exec(r.Context(), `UPDATE einvoices SET attempts=attempts+1,error=$2 WHERE id=$1`, byNumber[p.CodeNumber], err.Error())
			}
			if errors.Is(err, ErrNotConfigured) {
				return nil, httpx.Err(501, "einvoice_not_configured", err.Error())
			}
			continue
		}
		for num, uid := range res.Accepted {
			_, _ = tx.Exec(r.Context(), `UPDATE einvoices SET status='submitted',submission_uid=$2,validation_url=$3,submitted_at=now(),attempts=attempts+1,error='' WHERE id=$1`, byNumber[num], res.SubmissionUID, uid)
			accepted++
		}
		for num, msg := range res.Rejected {
			_, _ = tx.Exec(r.Context(), `UPDATE einvoices SET status='invalid',attempts=attempts+1,error=$2 WHERE id=$1`, byNumber[num], msg)
			rejected++
		}
	}
	return map[string]any{"accepted": accepted, "rejected": rejected}, nil
}

// HTTPSubmitter is the wire client for the MyInvois submission endpoint. It needs a bearer token
// (from the taxpayer login) and a Signer that produces the signed UBL document. Not exercised in
// tests against the live system.
type HTTPSubmitter struct {
	BaseURL string // e.g. https://preprod-api.myinvois.hasil.gov.my (sandbox) — confirm in the SDK
	Token   func(ctx context.Context) (string, error)
	Client  *http.Client
}

func (h *HTTPSubmitter) Submit(ctx context.Context, docs []Package) (SubmitResult, error) {
	tok, err := h.Token(ctx)
	if err != nil {
		return SubmitResult{}, err
	}
	type wire struct {
		Format       string `json:"format"`
		Document     string `json:"document"`
		DocumentHash string `json:"documentHash"`
		CodeNumber   string `json:"codeNumber"`
	}
	body := struct {
		Documents []wire `json:"documents"`
	}{}
	for _, d := range docs {
		body.Documents = append(body.Documents, wire{d.Format, d.Base64, d.Hash, d.CodeNumber})
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(h.BaseURL, "/")+"/api/v1.0/documentsubmissions/", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	c := h.Client
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := c.Do(req)
	if err != nil {
		return SubmitResult{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode == 429 || res.StatusCode == 422 {
		return SubmitResult{}, fmt.Errorf("rate limited or duplicate submission (status %d); retry after %s s", res.StatusCode, res.Header.Get("Retry-After"))
	}
	if res.StatusCode != 202 {
		return SubmitResult{}, fmt.Errorf("myinvois returned status %d: %s", res.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		SubmissionUID string `json:"submissionUid"`
		Accepted      []struct {
			UUID              string `json:"uuid"`
			InvoiceCodeNumber string `json:"invoiceCodeNumber"`
		} `json:"acceptedDocuments"`
		Rejected []struct {
			InvoiceCodeNumber string                   `json:"invoiceCodeNumber"`
			Error             struct{ Message string } `json:"error"`
		} `json:"rejectedDocuments"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return SubmitResult{}, err
	}
	r := SubmitResult{SubmissionUID: out.SubmissionUID, Accepted: map[string]string{}, Rejected: map[string]string{}}
	for _, a := range out.Accepted {
		r.Accepted[a.InvoiceCodeNumber] = a.UUID
	}
	for _, x := range out.Rejected {
		r.Rejected[x.InvoiceCodeNumber] = x.Error.Message
	}
	return r, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
