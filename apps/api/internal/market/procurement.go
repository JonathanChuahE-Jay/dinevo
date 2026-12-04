package market

import (
	"net/http"
	"strconv"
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

// Procurement marketplace. Vendors (suppliers / equipment sellers) are approved by the platform, publish
// listings and fulfil purchase orders raised by restaurants. Prices are snapshotted onto the order lines at
// request time, stock is reserved under a lock, and delivery can be received straight into inventory.
// A vendor is a staff USER (users table) who owns a vendor record: it never sees restaurant data, and
// restaurants never see other restaurants' orders.

func (m *Module) procurementRoutes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	p := rt.With("procurement")
	p.Tenant("GET", "/procurement/listings", auth.PermProcurement, 200, m.browse)
	p.Tenant("POST", "/procurement/orders", auth.PermProcurement, 201, m.placePO)
	p.Tenant("GET", "/procurement/orders", auth.PermProcurement, 200, m.myPOs)
	p.Tenant("POST", "/procurement/orders/{id}/receive", auth.PermProcurement, 200, m.receive)
	p.Tenant("POST", "/procurement/orders/{id}/cancel", auth.PermProcurement, 200, m.cancelPO)
	// vendor portal (any logged-in user may register as a vendor; platform approves)
	vend := func(method, path string, status int, fn func(r *http.Request, tx pgx.Tx, id *httpx.Identity, vendor uuid.UUID) (any, error)) {
		rt.R.Method(method, path, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
			id, err := httpx.Require(r)
			if err != nil {
				return err
			}
			var out any
			err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
				var vid uuid.UUID
				if err := tx.QueryRow(r.Context(), `SELECT id FROM vendors WHERE owner_user_id=$1 AND status='approved'`, id.UserID).Scan(&vid); err != nil {
					return httpx.Forbidden("an approved vendor account is required")
				}
				var e error
				out, e = fn(r, tx, id, vid)
				return e
			})
			if err != nil {
				return err
			}
			httpx.JSON(w, status, out)
			return nil
		}))
	}
	vend("GET", "/vendor/listings", 200, m.vendorListings)
	vend("POST", "/vendor/listings", 201, m.vendorCreateListing)
	vend("PATCH", "/vendor/listings/{id}", 200, m.vendorPatchListing)
	vend("GET", "/vendor/orders", 200, m.vendorOrders)
	vend("POST", "/vendor/orders/{id}/status", 200, m.vendorSetStatus)
	rt.R.Method("POST", "/vendor/register", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		id, err := httpx.Require(r)
		if err != nil {
			return err
		}
		var in struct {
			Name  string `json:"name"`
			Kind  string `json:"kind"`
			Email string `json:"contact_email"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		if strings.TrimSpace(in.Name) == "" || (in.Kind != "supplier" && in.Kind != "equipment") || !strings.Contains(in.Email, "@") {
			return httpx.BadRequest("name, kind (supplier|equipment) and contact email are required")
		}
		var vid uuid.UUID
		err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `INSERT INTO vendors(name,kind,owner_user_id,contact_email) VALUES($1,$2,$3,$4) RETURNING id`, in.Name, in.Kind, id.UserID, in.Email).Scan(&vid)
		})
		if err != nil {
			return err
		}
		httpx.JSON(w, 201, map[string]any{"id": vid, "status": "pending"})
		return nil
	}))
	rt.Admin("GET", "/admin/vendors", 200, m.adminVendors)
	rt.Admin("POST", "/admin/vendors/{id}/status", 200, m.adminVendorStatus)
}

type Listing struct {
	ID       uuid.UUID `json:"id"`
	VendorID uuid.UUID `json:"vendor_id,omitempty"`
	Vendor   string    `json:"vendor,omitempty"`
	Title    string    `json:"title"`
	Desc     string    `json:"description"`
	Category string    `json:"category"`
	Unit     string    `json:"unit"`
	Price    int64     `json:"price_cents"`
	MinQty   int       `json:"min_qty"`
	Stock    *int      `json:"stock_qty"`
	Active   bool      `json:"active"`
}

// browse lists approved vendors' active listings. Reads the global vendors tables via the platform role
// (the tenant role has no access to them), so it filters explicitly.
func (m *Module) browse(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	q := r.URL.Query()
	rows, err := m.DB.Platform.Query(r.Context(), `SELECT l.id,v.id,v.name,l.title,l.description,l.category,l.unit,l.price_cents,l.min_qty,l.stock_qty,l.active FROM vendor_listings l JOIN vendors v ON v.id=l.vendor_id
		WHERE v.status='approved' AND l.active AND (l.stock_qty IS NULL OR l.stock_qty>0) AND ($1='' OR l.category=$1) AND ($2='' OR v.kind=$2) AND ($3='' OR lower(l.title) LIKE '%'||lower($3)||'%') ORDER BY l.price_cents LIMIT 200`, q.Get("category"), q.Get("kind"), q.Get("q"))
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Listing, error) {
		var l Listing
		err := rs.Scan(&l.ID, &l.VendorID, &l.Vendor, &l.Title, &l.Desc, &l.Category, &l.Unit, &l.Price, &l.MinQty, &l.Stock, &l.Active)
		return l, err
	})
}

type poLineIn struct {
	ListingID uuid.UUID `json:"listing_id"`
	Qty       int       `json:"qty"`
}

// placePO raises a purchase order. The order lives in the restaurant's tenant tables, while listings and
// stock are global. To keep both consistent without a cross-pool transaction, the order is written FIRST
// (status 'requested', no stock held), and stock is reserved by the vendor when they ACCEPT the order
// (see vendorSetStatus, which runs entirely in the platform transaction under row locks). Prices are
// snapshotted onto the order lines now, so later price changes never alter an order.
func (m *Module) placePO(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		ID    uuid.UUID  `json:"id"` // client-generated idempotency id
		Note  string     `json:"note"`
		Lines []poLineIn `json:"lines"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil || len(in.Lines) == 0 || len(in.Lines) > 50 || len(in.Note) > 1000 {
		return nil, httpx.BadRequest("order id (client generated uuid) and 1-50 lines are required")
	}
	var existing uuid.UUID
	var existingTotal int64
	if err := tx.QueryRow(r.Context(), `SELECT id,total_cents FROM purchase_orders WHERE id=$1`, in.ID).Scan(&existing, &existingTotal); err == nil {
		return map[string]any{"id": existing, "total_cents": existingTotal, "replayed": true}, nil
	}
	ids := make([]uuid.UUID, 0, len(in.Lines))
	qtys := map[uuid.UUID]int{}
	for _, l := range in.Lines {
		if l.Qty <= 0 || l.Qty > 100000 {
			return nil, httpx.BadRequest("quantities must be positive")
		}
		if _, dup := qtys[l.ListingID]; dup {
			return nil, httpx.BadRequest("each listing may appear once")
		}
		qtys[l.ListingID] = l.Qty
		ids = append(ids, l.ListingID)
	}
	type priced struct {
		listing, vendor uuid.UUID
		title, unit     string
		qty             int
		price           int64
	}
	var lines []priced
	rows, err := m.DB.Platform.Query(r.Context(), `SELECT l.id,l.vendor_id,l.title,l.unit,l.price_cents,l.min_qty,l.stock_qty FROM vendor_listings l JOIN vendors v ON v.id=l.vendor_id
		WHERE l.id=ANY($1) AND l.active AND v.status='approved'`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p priced
		var minQty int
		var stock *int
		if err := rows.Scan(&p.listing, &p.vendor, &p.title, &p.unit, &p.price, &minQty, &stock); err != nil {
			rows.Close()
			return nil, err
		}
		p.qty = qtys[p.listing]
		if p.qty < minQty {
			rows.Close()
			return nil, httpx.BadRequest(p.title + ": minimum order quantity is " + strconv.Itoa(minQty))
		}
		if stock != nil && *stock < p.qty {
			rows.Close()
			return nil, httpx.Conflict("out_of_stock", p.title+" does not have enough stock").With("available", *stock)
		}
		lines = append(lines, p)
	}
	rows.Close()
	if len(lines) != len(ids) {
		return nil, httpx.NotFound("listing")
	}
	vendor := lines[0].vendor
	var total int64
	for _, l := range lines {
		if l.vendor != vendor {
			return nil, httpx.BadRequest("one purchase order can only contain items from one vendor")
		}
		total += l.price * int64(l.qty)
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO purchase_orders(id,merchant_id,vendor_id,total_cents,note,created_by) VALUES($1,$2,$3,$4,$5,$6)`, in.ID, id.MerchantID, vendor, total, in.Note, httpx.MemberOrNil(id)); err != nil {
		return nil, err
	}
	for _, l := range lines {
		if _, err := tx.Exec(r.Context(), `INSERT INTO purchase_order_lines(merchant_id,po_id,listing_id,title,unit,qty,unit_price_cents) VALUES($1,$2,$3,$4,$5,$6,$7)`, id.MerchantID, in.ID, l.listing, l.title, l.unit, l.qty, l.price); err != nil {
			return nil, err
		}
	}
	return map[string]any{"id": in.ID, "total_cents": total, "status": "requested"}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "po.create", EntityType: "purchase_order", EntityID: in.ID.String(), Meta: map[string]any{"total_cents": total}})
}

type PO struct {
	ID         uuid.UUID `json:"id"`
	MerchantID uuid.UUID `json:"merchant_id,omitempty"`
	Vendor     string    `json:"vendor,omitempty"`
	Status     string    `json:"status"`
	Total      int64     `json:"total_cents"`
	Note       string    `json:"note"`
	Received   bool      `json:"received"`
	CreatedAt  time.Time `json:"created_at"`
	Lines      []POLine  `json:"lines"`
}

type POLine struct {
	Title string `json:"title"`
	Unit  string `json:"unit"`
	Qty   int    `json:"qty"`
	Price int64  `json:"unit_price_cents"`
}

func (m *Module) myPOs(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,vendor_id,status,total_cents,note,received,created_at FROM purchase_orders ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	type h struct {
		PO
		vendorID uuid.UUID
	}
	var hs []h
	for rows.Next() {
		var x h
		if err := rows.Scan(&x.ID, &x.vendorID, &x.Status, &x.Total, &x.Note, &x.Received, &x.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		x.Lines = []POLine{}
		hs = append(hs, x)
	}
	rows.Close()
	out := make([]PO, 0, len(hs))
	for _, x := range hs {
		_ = m.DB.Platform.QueryRow(r.Context(), `SELECT name FROM vendors WHERE id=$1`, x.vendorID).Scan(&x.Vendor)
		lr, err := tx.Query(r.Context(), `SELECT title,unit,qty,unit_price_cents FROM purchase_order_lines WHERE po_id=$1 ORDER BY title`, x.ID)
		if err != nil {
			return nil, err
		}
		x.Lines, err = web.Collect(lr, func(rs pgx.Rows) (POLine, error) {
			var l POLine
			err := rs.Scan(&l.Title, &l.Unit, &l.Qty, &l.Price)
			return l, err
		})
		if err != nil {
			return nil, err
		}
		out = append(out, x.PO)
	}
	return out, nil
}

func (m *Module) cancelPO(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	pid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT status FROM purchase_orders WHERE id=$1 FOR UPDATE`, pid).Scan(&status); err != nil {
		return nil, httpx.NotFound("purchase order")
	}
	if status == "cancelled" {
		return map[string]any{"ok": true}, nil
	}
	if status != "requested" {
		return nil, httpx.Conflict("not_cancellable", "this order has already been accepted by the vendor; contact them to change it")
	}
	_, err = tx.Exec(r.Context(), `UPDATE purchase_orders SET status='cancelled' WHERE id=$1`, pid)
	return map[string]any{"ok": true}, err
}

// receive marks a delivered order received and (optionally) books purchased quantities into stock.
func (m *Module) receive(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	pid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		BranchID uuid.UUID `json:"branch_id"`
		Stock    []struct {
			Title        string    `json:"title"`
			IngredientID uuid.UUID `json:"ingredient_id"`
			Qty          float64   `json:"qty"`
		} `json:"stock"`
	}
	_ = web.Decode(r, &in)
	var status string
	var received bool
	if err := tx.QueryRow(r.Context(), `SELECT status,received FROM purchase_orders WHERE id=$1 FOR UPDATE`, pid).Scan(&status, &received); err != nil {
		return nil, httpx.NotFound("purchase order")
	}
	if received {
		return map[string]any{"ok": true, "replayed": true}, nil
	}
	if status != "delivered" && status != "shipped" {
		return nil, httpx.Conflict("not_delivered", "the vendor has not shipped this order yet")
	}
	if len(in.Stock) > 0 {
		if !id.CanBranch(in.BranchID) {
			return nil, httpx.Forbidden("no access to this branch")
		}
		for _, s := range in.Stock {
			if s.Qty <= 0 {
				return nil, httpx.BadRequest("stock quantities must be positive")
			}
			if _, err := tx.Exec(r.Context(), `INSERT INTO stock_movements(merchant_id,branch_id,ingredient_id,movement_type,qty_delta,note,created_by) VALUES($1,$2,$3,'purchase',$4,$5,$6)`, id.MerchantID, in.BranchID, s.IngredientID, s.Qty, "PO "+pid.String()[:8], httpx.MemberOrNil(id)); err != nil {
				if db.IsFK(err) {
					return nil, httpx.BadRequest("unknown branch or ingredient")
				}
				return nil, err
			}
			if _, err := tx.Exec(r.Context(), `INSERT INTO stock_levels(merchant_id,branch_id,ingredient_id,qty) VALUES($1,$2,$3,$4) ON CONFLICT (branch_id,ingredient_id) DO UPDATE SET qty=stock_levels.qty+$4`, id.MerchantID, in.BranchID, s.IngredientID, s.Qty); err != nil {
				return nil, err
			}
		}
	}
	_, err = tx.Exec(r.Context(), `UPDATE purchase_orders SET received=true,status='delivered',delivered_at=coalesce(delivered_at,now()) WHERE id=$1`, pid)
	return map[string]any{"ok": true}, err
}

// ---- vendor side ----

func (m *Module) vendorListings(r *http.Request, tx pgx.Tx, id *httpx.Identity, vendor uuid.UUID) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,title,description,category,unit,price_cents,min_qty,stock_qty,active FROM vendor_listings WHERE vendor_id=$1 ORDER BY created_at DESC`, vendor)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Listing, error) {
		var l Listing
		err := rs.Scan(&l.ID, &l.Title, &l.Desc, &l.Category, &l.Unit, &l.Price, &l.MinQty, &l.Stock, &l.Active)
		return l, err
	})
}

func (m *Module) vendorCreateListing(r *http.Request, tx pgx.Tx, id *httpx.Identity, vendor uuid.UUID) (any, error) {
	var in Listing
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.MinQty == 0 {
		in.MinQty = 1
	}
	if in.Unit == "" {
		in.Unit = "unit"
	}
	if in.Category == "" {
		in.Category = "general"
	}
	if strings.TrimSpace(in.Title) == "" || in.Price < 0 || in.MinQty < 1 || (in.Stock != nil && *in.Stock < 0) {
		return nil, httpx.BadRequest("title, non-negative price and a valid minimum quantity are required")
	}
	err := tx.QueryRow(r.Context(), `INSERT INTO vendor_listings(vendor_id,title,description,category,unit,price_cents,min_qty,stock_qty) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id,active`,
		vendor, in.Title, in.Desc, in.Category, in.Unit, in.Price, in.MinQty, in.Stock).Scan(&in.ID, &in.Active)
	return in, err
}

func (m *Module) vendorPatchListing(r *http.Request, tx pgx.Tx, id *httpx.Identity, vendor uuid.UUID) (any, error) {
	lid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Price  *int64 `json:"price_cents"`
		Stock  *int   `json:"stock_qty"`
		Active *bool  `json:"active"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if (in.Price != nil && *in.Price < 0) || (in.Stock != nil && *in.Stock < 0) {
		return nil, httpx.BadRequest("price and stock must be non-negative")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE vendor_listings SET price_cents=coalesce($3,price_cents),stock_qty=coalesce($4,stock_qty),active=coalesce($5,active) WHERE id=$1 AND vendor_id=$2`, lid, vendor, in.Price, in.Stock, in.Active)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("listing")
	}
	return map[string]any{"ok": true}, nil
}

// vendorOrders reads purchase orders addressed to this vendor. purchase_orders is tenant-scoped (RLS), but the
// platform role bypasses it, so the query filters by vendor explicitly and returns only what a vendor needs.
func (m *Module) vendorOrders(r *http.Request, tx pgx.Tx, id *httpx.Identity, vendor uuid.UUID) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT p.id,mc.name,p.status,p.total_cents,p.note,p.created_at FROM purchase_orders p JOIN merchants mc ON mc.id=p.merchant_id WHERE p.vendor_id=$1 ORDER BY p.created_at DESC LIMIT 200`, vendor)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID     uuid.UUID `json:"id"`
		Buyer  string    `json:"restaurant"`
		Status string    `json:"status"`
		Total  int64     `json:"total_cents"`
		Note   string    `json:"note"`
		At     time.Time `json:"created_at"`
		Lines  []POLine  `json:"lines"`
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Buyer, &x.Status, &x.Total, &x.Note, &x.At)
		x.Lines = []POLine{}
		return x, err
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		lr, err := tx.Query(r.Context(), `SELECT title,unit,qty,unit_price_cents FROM purchase_order_lines WHERE po_id=$1 ORDER BY title`, list[i].ID)
		if err != nil {
			return nil, err
		}
		list[i].Lines, err = web.Collect(lr, func(rs pgx.Rows) (POLine, error) {
			var l POLine
			err := rs.Scan(&l.Title, &l.Unit, &l.Qty, &l.Price)
			return l, err
		})
		if err != nil {
			return nil, err
		}
	}
	return list, nil
}

var poFlow = map[string][]string{"requested": {"accepted", "rejected"}, "accepted": {"shipped"}, "shipped": {"delivered"}}

// vendorSetStatus moves an order along requested -> accepted -> shipped -> delivered. Accepting reserves stock
// (all-or-nothing, under row locks); rejecting never held any.
func (m *Module) vendorSetStatus(r *http.Request, tx pgx.Tx, id *httpx.Identity, vendor uuid.UUID) (any, error) {
	pid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT status FROM purchase_orders WHERE id=$1 AND vendor_id=$2 FOR UPDATE`, pid, vendor).Scan(&status); err != nil {
		return nil, httpx.NotFound("order")
	}
	if status == in.Status {
		return map[string]any{"ok": true}, nil
	}
	ok := false
	for _, n := range poFlow[status] {
		if n == in.Status {
			ok = true
		}
	}
	if !ok {
		return nil, httpx.Conflict("invalid_transition", "cannot move this order from "+status+" to "+in.Status)
	}
	if in.Status == "accepted" {
		lr, err := tx.Query(r.Context(), `SELECT l.listing_id,l.qty FROM purchase_order_lines l WHERE l.po_id=$1 ORDER BY l.listing_id`, pid)
		if err != nil {
			return nil, err
		}
		type need struct {
			listing uuid.UUID
			qty     int
		}
		var needs []need
		for lr.Next() {
			var n need
			if err := lr.Scan(&n.listing, &n.qty); err != nil {
				lr.Close()
				return nil, err
			}
			needs = append(needs, n)
		}
		lr.Close()
		for _, n := range needs {
			var stock *int
			if err := tx.QueryRow(r.Context(), `SELECT stock_qty FROM vendor_listings WHERE id=$1 AND vendor_id=$2 FOR UPDATE`, n.listing, vendor).Scan(&stock); err != nil {
				return nil, httpx.Conflict("listing_gone", "a listing on this order no longer exists")
			}
			if stock != nil && *stock < n.qty {
				return nil, httpx.Conflict("out_of_stock", "not enough stock to accept this order")
			}
		}
		for _, n := range needs {
			if _, err := tx.Exec(r.Context(), `UPDATE vendor_listings SET stock_qty=stock_qty-$2 WHERE id=$1 AND stock_qty IS NOT NULL`, n.listing, n.qty); err != nil {
				return nil, err
			}
		}
	}
	_, err = tx.Exec(r.Context(), `UPDATE purchase_orders SET status=$2,delivered_at=CASE WHEN $2='delivered' THEN now() ELSE delivered_at END WHERE id=$1`, pid, in.Status)
	return map[string]any{"ok": true}, err
}

// ---- platform approval ----

func (m *Module) adminVendors(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,name,kind,contact_email,status,created_at FROM vendors WHERE ($1='' OR status=$1) ORDER BY created_at DESC LIMIT 200`, r.URL.Query().Get("status"))
	if err != nil {
		return nil, err
	}
	type row struct {
		ID     uuid.UUID `json:"id"`
		Name   string    `json:"name"`
		Kind   string    `json:"kind"`
		Email  string    `json:"contact_email"`
		Status string    `json:"status"`
		At     time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Name, &x.Kind, &x.Email, &x.Status, &x.At)
		return x, err
	})
}

func (m *Module) adminVendorStatus(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	vid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Status != "approved" && in.Status != "suspended" {
		return nil, httpx.BadRequest("status must be approved or suspended")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE vendors SET status=$2 WHERE id=$1`, vid, in.Status)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("vendor")
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, uuid.Nil, audit.Entry{Action: "admin.vendor." + in.Status, EntityType: "vendor", EntityID: vid.String()})
}
