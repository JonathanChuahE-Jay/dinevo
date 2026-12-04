package order

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/events"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/inventory"
)

// Hooks let other modules react to order lifecycle changes inside the same
// transaction (loyalty, vouchers, notifications) without import cycles.
type Hooks struct {
	// OnPaid runs whenever an order is fully paid; implementations must be idempotent.
	OnPaid func(ctx context.Context, tx pgx.Tx, merchantID uuid.UUID, o *Order) error
	// OnRefund runs after a refund was booked.
	OnRefund func(ctx context.Context, tx pgx.Tx, merchantID uuid.UUID, o *Order, refundCents int64) error
	// OnClosed runs when an order is cancelled or voided.
	OnClosed func(ctx context.Context, tx pgx.Tx, merchantID uuid.UUID, o *Order) error
	// OnEvent runs for every order lifecycle event (placed, paid, status) - used for webhooks.
	OnEvent func(ctx context.Context, tx pgx.Tx, merchantID uuid.UUID, evType string, o *Order) error
	// OnStatus runs after every status change.
	OnStatus func(ctx context.Context, tx pgx.Tx, merchantID uuid.UUID, o *Order, from, to string) error
}

type Service struct {
	DB    *db.DB
	Hooks *Hooks
}

// Opts tweak behaviour for replayed offline operations.
type Opts struct {
	// Offline: the operation already happened at the till. Unavailable items
	// and price drift are accepted but flag the order for manager review.
	Offline bool
}

const orderCols = `o.id,o.branch_id,o.order_no,o.business_day::text,o.local_ref,o.type,o.table_id,t.name,o.status,o.currency,
	o.subtotal_cents,o.discount_cents,o.service_charge_cents,o.tax_cents,o.rounding_cents,o.total_cents,o.paid_cents,o.refunded_cents,
	o.tax_rate_bps,o.service_charge_bps,o.tax_inclusive,o.rounding_enabled,o.discount_percent_bps,o.discount_fixed_cents,o.discount_note,
	o.customer_name,o.note,o.needs_review,o.customer_id,o.source,o.version,o.created_at,o.placed_at,o.completed_at,o.cancel_reason`

const orderFrom = ` FROM orders o LEFT JOIN dining_tables t ON t.id=o.table_id `

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.BranchID, &o.OrderNo, &o.BusinessDay, &o.LocalRef, &o.Type, &o.TableID, &o.TableName, &o.Status, &o.Currency,
		&o.SubtotalCents, &o.DiscountCents, &o.ServiceChargeCents, &o.TaxCents, &o.RoundingCents, &o.TotalCents, &o.PaidCents, &o.RefundedCents,
		&o.TaxRateBps, &o.ServiceChargeBps, &o.TaxInclusive, &o.rounding, &o.DiscountPercentBps, &o.DiscountFixedCents, &o.DiscountNote,
		&o.CustomerName, &o.Note, &o.NeedsReview, &o.CustomerID, &o.Source, &o.Version, &o.CreatedAt, &o.PlacedAt, &o.CompletedAt, &o.CancelReason)
	o.BalanceCents = o.TotalCents - (o.PaidCents - o.RefundedCents)
	o.Lines = []Line{}
	return &o, err
}

// Get loads an order with its lines (optionally locking the order row).
func (s *Service) Get(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (*Order, error) {
	q := `SELECT ` + orderCols + orderFrom + ` WHERE o.id=$1`
	if lock {
		q += ` FOR UPDATE OF o`
	}
	o, err := scanOrder(tx.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("order")
	}
	if err != nil {
		return nil, err
	}
	if err := s.loadLines(ctx, tx, []*Order{o}); err != nil {
		return nil, err
	}
	return o, nil
}

func (s *Service) loadLines(ctx context.Context, tx pgx.Tx, os []*Order) error {
	if len(os) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(os))
	idx := map[uuid.UUID]*Order{}
	for i, o := range os {
		ids[i] = o.ID
		idx[o.ID] = o
	}
	rows, err := tx.Query(ctx, `SELECT order_id,id,item_id,variant_id,name,variant_name,modifiers,unit_price_cents,qty,line_total_cents,note,station_id,status,fired_at,ready_at
		FROM order_lines WHERE order_id=ANY($1) ORDER BY created_at,id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var oid uuid.UUID
		var l Line
		if err := rows.Scan(&oid, &l.ID, &l.ItemID, &l.VariantID, &l.Name, &l.VariantName, &l.Modifiers, &l.UnitPriceCents, &l.Qty, &l.LineTotalCents, &l.Note, &l.StationID, &l.Status, &l.FiredAt, &l.ReadyAt); err != nil {
			return err
		}
		idx[oid].Lines = append(idx[oid].Lines, l)
	}
	return rows.Err()
}

type ListFilter struct {
	BranchID uuid.UUID
	Statuses []string
	Active   bool // non-terminal only
	Day      string
	Limit    int
}

func (s *Service) List(ctx context.Context, tx pgx.Tx, f ListFilter) ([]*Order, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 200
	}
	// A nil slice is sent as SQL NULL, and cardinality(NULL)=0 is NULL (not true), which
	// would hide every order. Always pass a non-nil array.
	if f.Statuses == nil {
		f.Statuses = []string{}
	}
	rows, err := tx.Query(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.branch_id=$1
		AND (cardinality($2::text[])=0 OR o.status=ANY($2))
		AND (NOT $3 OR o.status NOT IN ('completed','cancelled','void'))
		AND ($4='' OR o.business_day=$4::date)
		ORDER BY o.created_at DESC LIMIT $5`, f.BranchID, f.Statuses, f.Active, f.Day, f.Limit)
	if err != nil {
		return nil, err
	}
	var out []*Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.loadLines(ctx, tx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- pricing of lines from the live menu ----

type priced struct {
	LineInput
	name, variantName string
	mods              []ModifierSnap
	unit, total       int64
	station           *uuid.UUID
}

type itemRow struct {
	name      string
	base      int64
	station   *uuid.UUID
	active    bool
	branchPx  *int64
	available bool
}

// priceLines validates lines against the menu and prices them with server prices.
// In offline mode problems become review flags instead of errors. Returns
// whether review is needed.
func priceLines(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, in []LineInput, opts Opts) ([]priced, bool, error) {
	if len(in) == 0 {
		return nil, false, nil
	}
	itemIDs := make([]uuid.UUID, 0, len(in))
	for _, l := range in {
		if l.Qty <= 0 || l.Qty > 999 {
			return nil, false, httpx.BadRequest("line qty must be 1..999")
		}
		if l.ID == uuid.Nil || l.ItemID == uuid.Nil {
			return nil, false, httpx.BadRequest("line id and item_id are required")
		}
		itemIDs = append(itemIDs, l.ItemID)
	}
	items := map[uuid.UUID]itemRow{}
	rows, err := tx.Query(ctx, `SELECT i.id,i.name,i.base_price_cents,i.station_id,i.active,bi.price_cents,coalesce(bi.available,true)
		FROM menu_items i LEFT JOIN branch_items bi ON bi.item_id=i.id AND bi.branch_id=$2 WHERE i.id=ANY($1)`, itemIDs, branchID)
	if err != nil {
		return nil, false, err
	}
	for rows.Next() {
		var id uuid.UUID
		var r itemRow
		if err := rows.Scan(&id, &r.name, &r.base, &r.station, &r.active, &r.branchPx, &r.available); err != nil {
			rows.Close()
			return nil, false, err
		}
		items[id] = r
	}
	rows.Close()
	type vr struct {
		item   uuid.UUID
		name   string
		delta  int64
		active bool
	}
	variants := map[uuid.UUID]vr{}
	vrows, err := tx.Query(ctx, `SELECT id,item_id,name,price_delta_cents,active FROM menu_variants WHERE item_id=ANY($1)`, itemIDs)
	if err != nil {
		return nil, false, err
	}
	for vrows.Next() {
		var id uuid.UUID
		var v vr
		if err := vrows.Scan(&id, &v.item, &v.name, &v.delta, &v.active); err != nil {
			vrows.Close()
			return nil, false, err
		}
		variants[id] = v
	}
	vrows.Close()
	type mr struct {
		item   uuid.UUID
		group  uuid.UUID
		name   string
		delta  int64
		active bool
	}
	type gr struct{ min, max int }
	mods := map[uuid.UUID]map[uuid.UUID]mr{}   // item -> modifier -> row
	groups := map[uuid.UUID]map[uuid.UUID]gr{} // item -> group -> rule
	mrows, err := tx.Query(ctx, `SELECT img.item_id,g.id,g.min_select,g.max_select,m.id,m.name,m.price_delta_cents,m.active
		FROM item_modifier_groups img JOIN modifier_groups g ON g.id=img.group_id LEFT JOIN modifiers m ON m.group_id=g.id WHERE img.item_id=ANY($1)`, itemIDs)
	if err != nil {
		return nil, false, err
	}
	for mrows.Next() {
		var item, gid uuid.UUID
		var g gr
		var mid *uuid.UUID
		var name *string
		var delta *int64
		var active *bool
		if err := mrows.Scan(&item, &gid, &g.min, &g.max, &mid, &name, &delta, &active); err != nil {
			mrows.Close()
			return nil, false, err
		}
		if groups[item] == nil {
			groups[item], mods[item] = map[uuid.UUID]gr{}, map[uuid.UUID]mr{}
		}
		groups[item][gid] = g
		if mid != nil {
			mods[item][*mid] = mr{item: item, group: gid, name: *name, delta: *delta, active: *active}
		}
	}
	mrows.Close()

	review := false
	out := make([]priced, 0, len(in))
	for _, l := range in {
		it, ok := items[l.ItemID]
		if !ok {
			return nil, false, httpx.BadRequest("unknown menu item").With("item_id", l.ItemID)
		}
		if !it.active || !it.available {
			if !opts.Offline {
				return nil, false, httpx.Conflict("item_unavailable", it.name+" is not available").With("item_id", l.ItemID)
			}
			review = true
		}
		unit := it.base
		if it.branchPx != nil {
			unit = *it.branchPx
		}
		p := priced{LineInput: l, name: it.name, station: it.station, mods: []ModifierSnap{}}
		if l.VariantID != nil {
			v, ok := variants[*l.VariantID]
			if !ok || v.item != l.ItemID {
				return nil, false, httpx.BadRequest("variant does not belong to item")
			}
			if !v.active {
				if !opts.Offline {
					return nil, false, httpx.Conflict("variant_unavailable", v.name+" is not available")
				}
				review = true
			}
			unit += v.delta
			p.variantName = v.name
		} else {
			for _, v := range variants {
				if v.item == l.ItemID && v.active {
					return nil, false, httpx.BadRequest(it.name + ": a variant must be chosen")
				}
			}
		}
		count := map[uuid.UUID]int{}
		seen := map[uuid.UUID]bool{}
		for _, mid := range l.ModifierIDs {
			if seen[mid] {
				return nil, false, httpx.BadRequest("duplicate modifier")
			}
			seen[mid] = true
			m, ok := mods[l.ItemID][mid]
			if !ok {
				return nil, false, httpx.BadRequest("modifier does not belong to item")
			}
			if !m.active {
				if !opts.Offline {
					return nil, false, httpx.Conflict("modifier_unavailable", m.name+" is not available")
				}
				review = true
			}
			count[m.group]++
			unit += m.delta
			p.mods = append(p.mods, ModifierSnap{ID: mid, Name: m.name, PriceDeltaCents: m.delta})
		}
		for gid, g := range groups[l.ItemID] {
			if count[gid] < g.min || count[gid] > g.max {
				return nil, false, httpx.BadRequest(fmt.Sprintf("%s: choose %d-%d options in each modifier group", it.name, g.min, g.max))
			}
		}
		if unit < 0 {
			unit = 0
		}
		if l.ExpectedUnitPriceCents != nil && *l.ExpectedUnitPriceCents != unit {
			if !opts.Offline {
				return nil, false, httpx.Conflict("price_changed", it.name+" price has changed").With("item_id", l.ItemID).With("unit_price_cents", unit)
			}
			review = true
		}
		p.unit, p.total = unit, unit*int64(l.Qty)
		out = append(out, p)
	}
	return out, review, nil
}

func insertLines(ctx context.Context, tx pgx.Tx, merchantID, orderID uuid.UUID, ls []priced, fired bool) error {
	for _, p := range ls {
		mj, _ := json.Marshal(p.mods)
		var fireAt any
		if fired {
			fireAt = time.Now()
		}
		_, err := tx.Exec(ctx, `INSERT INTO order_lines(id,merchant_id,order_id,item_id,variant_id,name,variant_name,modifiers,unit_price_cents,qty,line_total_cents,note,station_id,fired_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			p.ID, merchantID, orderID, p.ItemID, p.VariantID, p.name, p.variantName, mj, p.unit, p.Qty, p.total, strings.TrimSpace(p.Note), p.station, fireAt)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate_line", "line id already used")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// recompute re-prices the order from its non-cancelled lines.
func (s *Service) recompute(ctx context.Context, tx pgx.Tx, o *Order) error {
	var sub int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(line_total_cents),0) FROM order_lines WHERE order_id=$1 AND status<>'cancelled'`, o.ID).Scan(&sub); err != nil {
		return err
	}
	t := Price(sub, DiscountSpec{FixedCents: o.DiscountFixedCents, PercentBps: o.DiscountPercentBps},
		PriceConfig{TaxRateBps: o.TaxRateBps, ServiceChargeBps: o.ServiceChargeBps, TaxInclusive: o.TaxInclusive, Rounding: o.rounding})
	_, err := tx.Exec(ctx, `UPDATE orders SET subtotal_cents=$2,discount_cents=$3,service_charge_cents=$4,tax_cents=$5,rounding_cents=$6,total_cents=$7,version=version+1 WHERE id=$1`,
		o.ID, t.SubtotalCents, t.DiscountCents, t.ServiceChargeCents, t.TaxCents, t.RoundingCents, t.TotalCents)
	return err
}

func (s *Service) event(ctx context.Context, tx pgx.Tx, id *httpx.Identity, o *Order, evType, from, to string, data map[string]any) error {
	dj, _ := json.Marshal(data)
	var actor any
	if id != nil && id.MembershipID != uuid.Nil {
		actor = id.MembershipID
	}
	var f, t any
	if from != "" {
		f = from
	}
	if to != "" {
		t = to
	}
	if _, err := tx.Exec(ctx, `INSERT INTO order_events(merchant_id,order_id,type,from_status,to_status,actor,data) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id.MerchantID, o.ID, evType, f, t, actor, dj); err != nil {
		return err
	}
	if err := events.Notify(ctx, tx, events.Event{MerchantID: id.MerchantID, BranchID: o.BranchID, Kind: evType, OrderID: o.ID}); err != nil {
		return err
	}
	if s.Hooks != nil && s.Hooks.OnEvent != nil && (evType == "order.placed" || evType == "order.paid" || evType == "order.status") {
		if cur, err := s.Get(ctx, tx, o.ID, false); err == nil {
			if err := s.Hooks.OnEvent(ctx, tx, id.MerchantID, evType, cur); err != nil {
				return err
			}
		}
	}
	if evType == "order.status" && s.Hooks != nil {
		if s.Hooks.OnStatus != nil {
			if err := s.Hooks.OnStatus(ctx, tx, id.MerchantID, o, from, to); err != nil {
				return err
			}
		}
		if (to == StCancelled || to == StVoid) && s.Hooks.OnClosed != nil {
			if err := s.Hooks.OnClosed(ctx, tx, id.MerchantID, o); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkBranch(id *httpx.Identity, branch uuid.UUID) error {
	if !id.CanBranch(branch) {
		return httpx.Forbidden("no access to this branch")
	}
	return nil
}

// Create makes an order idempotently (client-generated id). A repeated call with
// the same id returns the existing order unchanged.
func (s *Service) Create(ctx context.Context, tx pgx.Tx, id *httpx.Identity, in CreateInput, opts Opts) (*Order, bool, error) {
	if !id.Can(auth.PermOrderCreate) {
		return nil, false, httpx.Forbidden("missing permission order.create")
	}
	if in.ID == uuid.Nil {
		return nil, false, httpx.BadRequest("order id (client generated uuid) is required")
	}
	if err := checkBranch(id, in.BranchID); err != nil {
		return nil, false, err
	}
	switch in.Type {
	case "dine_in", "takeaway", "pickup":
	default:
		return nil, false, httpx.BadRequest("type must be dine_in, takeaway or pickup")
	}
	if (in.DiscountFixedCents != 0 || in.DiscountPercentBps != 0) && !id.Can(auth.PermDiscount) {
		return nil, false, httpx.Forbidden("missing permission discount.apply")
	}
	if in.DiscountFixedCents < 0 || in.DiscountPercentBps < 0 || in.DiscountPercentBps > 10000 || (in.DiscountFixedCents > 0 && in.DiscountPercentBps > 0) {
		return nil, false, httpx.BadRequest("discount must be either fixed or percent, non-negative")
	}
	// Idempotent replay.
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE id=$1)`, in.ID).Scan(&exists); err != nil {
		return nil, false, err
	}
	if exists {
		o, err := s.Get(ctx, tx, in.ID, false)
		return o, false, err
	}
	var tz, currency string
	var taxBps, svcBps int
	var incl, rounding, active bool
	err := tx.QueryRow(ctx, `SELECT timezone,currency,tax_rate_bps,service_charge_bps,tax_inclusive,rounding_enabled,active FROM branches WHERE id=$1`, in.BranchID).
		Scan(&tz, &currency, &taxBps, &svcBps, &incl, &rounding, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, httpx.BadRequest("unknown branch")
	}
	if err != nil {
		return nil, false, err
	}
	if !active {
		return nil, false, httpx.Conflict("branch_inactive", "branch is not active")
	}
	if in.TableID != nil {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dining_tables WHERE id=$1 AND branch_id=$2 AND active)`, *in.TableID, in.BranchID).Scan(&ok); err != nil || !ok {
			return nil, false, httpx.BadRequest("unknown table for this branch")
		}
	}
	lines, review, err := priceLines(ctx, tx, in.BranchID, in.Lines, opts)
	if err != nil {
		return nil, false, err
	}
	if opts.Offline && in.LocalRef == "" {
		in.LocalRef = in.ID.String()[:8]
	}
	// Business day follows the branch clock; trust a client timestamp only within a sane window.
	createdAt := time.Now()
	if in.ClientCreatedAt != nil && in.ClientCreatedAt.After(createdAt.Add(-7*24*time.Hour)) && in.ClientCreatedAt.Before(createdAt.Add(5*time.Minute)) {
		createdAt = *in.ClientCreatedAt
	}
	var shift *uuid.UUID
	var sid uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM shifts WHERE branch_id=$1 AND opened_by=$2 AND status='open'`, in.BranchID, id.MembershipID).Scan(&sid); err == nil {
		shift = &sid
	}
	src := in.Source
	if src == "" {
		src = "pos"
	}
	_, err = tx.Exec(ctx, `INSERT INTO orders(id,merchant_id,branch_id,business_day,local_ref,type,table_id,currency,tax_rate_bps,service_charge_bps,tax_inclusive,rounding_enabled,
			discount_percent_bps,discount_fixed_cents,discount_note,customer_name,note,shift_id,created_by,client_created_at,created_at,needs_review,customer_id,source)
		VALUES($1,$2,$3,($21::timestamptz AT TIME ZONE $4)::date,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
		in.ID, id.MerchantID, in.BranchID, tz, in.LocalRef, in.Type, in.TableID, currency, taxBps, svcBps, incl, rounding,
		in.DiscountPercentBps, in.DiscountFixedCents, in.DiscountNote, in.CustomerName, in.Note, shift, httpx.MemberOrNil(id), in.ClientCreatedAt, createdAt, review, in.CustomerID, src)
	if db.IsUnique(err) {
		return nil, false, httpx.Conflict("duplicate_order", "order id already exists")
	}
	if err != nil {
		return nil, false, err
	}
	if err := insertLines(ctx, tx, id.MerchantID, in.ID, lines, false); err != nil {
		return nil, false, err
	}
	o, err := s.Get(ctx, tx, in.ID, true)
	if err != nil {
		return nil, false, err
	}
	if err := s.recompute(ctx, tx, o); err != nil {
		return nil, false, err
	}
	if err := s.event(ctx, tx, id, o, "order.created", "", StDraft, map[string]any{"offline": opts.Offline, "review": review}); err != nil {
		return nil, false, err
	}
	if in.Place {
		if _, err := s.Place(ctx, tx, id, in.ID); err != nil {
			return nil, false, err
		}
	}
	o, err = s.Get(ctx, tx, in.ID, false)
	return o, true, err
}

// AddLines appends lines to a non-terminal order. Lines on a placed order are fired immediately.
func (s *Service) AddLines(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID, in []LineInput, opts Opts) (*Order, error) {
	if !id.Can(auth.PermOrderCreate) {
		return nil, httpx.Forbidden("missing permission order.create")
	}
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if err := checkBranch(id, o.BranchID); err != nil {
		return nil, err
	}
	if Terminal(o.Status) {
		return nil, httpx.Conflict("order_closed", "order is "+o.Status)
	}
	if len(in) == 0 {
		return nil, httpx.BadRequest("no lines")
	}
	// Idempotent: lines that already exist on this order are skipped.
	existing := map[uuid.UUID]bool{}
	for _, l := range o.Lines {
		existing[l.ID] = true
	}
	var fresh []LineInput
	for _, l := range in {
		if !existing[l.ID] {
			fresh = append(fresh, l)
		}
	}
	if len(fresh) == 0 {
		return o, nil
	}
	lines, review, err := priceLines(ctx, tx, o.BranchID, fresh, opts)
	if err != nil {
		return nil, err
	}
	fired := o.Status != StDraft
	if err := insertLines(ctx, tx, id.MerchantID, o.ID, lines, fired); err != nil {
		return nil, err
	}
	if fired {
		for _, p := range lines {
			if err := inventory.DeductForLine(ctx, tx, id.MerchantID, o.BranchID, p.ID, p.ItemID, p.Qty, memberPtr(id)); err != nil {
				return nil, err
			}
		}
		// New work reopens a finished kitchen cycle.
		if o.Status == StReady || o.Status == StServed {
			if _, err := tx.Exec(ctx, `UPDATE orders SET status='preparing' WHERE id=$1`, o.ID); err != nil {
				return nil, err
			}
		}
	}
	if review {
		if _, err := tx.Exec(ctx, `UPDATE orders SET needs_review=true WHERE id=$1`, o.ID); err != nil {
			return nil, err
		}
	}
	if err := s.recompute(ctx, tx, o); err != nil {
		return nil, err
	}
	if err := s.event(ctx, tx, id, o, "order.updated", "", "", map[string]any{"added_lines": len(lines)}); err != nil {
		return nil, err
	}
	return s.Get(ctx, tx, orderID, false)
}

// Place moves a draft to placed: assigns the order number, fires lines to the
// kitchen and deducts stock. Calling it on an already placed order is a no-op.
func (s *Service) Place(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID) (*Order, error) {
	if !id.Can(auth.PermOrderCreate) {
		return nil, httpx.Forbidden("missing permission order.create")
	}
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if err := checkBranch(id, o.BranchID); err != nil {
		return nil, err
	}
	if o.Status != StDraft {
		return o, nil
	}
	active := 0
	for _, l := range o.Lines {
		if l.Status != "cancelled" {
			active++
		}
	}
	if active == 0 {
		return nil, httpx.BadRequest("cannot place an empty order")
	}
	var no int
	if err := tx.QueryRow(ctx, `INSERT INTO order_counters(merchant_id,branch_id,day,last_no) VALUES($1,$2,$3::date,1)
		ON CONFLICT (branch_id,day) DO UPDATE SET last_no=order_counters.last_no+1 RETURNING last_no`, id.MerchantID, o.BranchID, o.BusinessDay).Scan(&no); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status='placed',order_no=$2,placed_at=now() WHERE id=$1`, o.ID, no); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE order_lines SET fired_at=now() WHERE order_id=$1 AND fired_at IS NULL AND status<>'cancelled'`, o.ID); err != nil {
		return nil, err
	}
	for _, l := range o.Lines {
		if l.Status == "cancelled" {
			continue
		}
		if err := inventory.DeductForLine(ctx, tx, id.MerchantID, o.BranchID, l.ID, l.ItemID, l.Qty, memberPtr(id)); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET version=version+1 WHERE id=$1`, o.ID); err != nil {
		return nil, err
	}
	if err := s.event(ctx, tx, id, o, "order.placed", StDraft, StPlaced, map[string]any{"order_no": no}); err != nil {
		return nil, err
	}
	return s.Get(ctx, tx, orderID, false)
}

// SetDiscount changes the order discount (permission discount.apply).
func (s *Service) SetDiscount(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID, percentBps int, fixed int64, note string) (*Order, error) {
	if !id.Can(auth.PermDiscount) {
		return nil, httpx.Forbidden("missing permission discount.apply")
	}
	if percentBps < 0 || percentBps > 10000 || fixed < 0 || (percentBps > 0 && fixed > 0) {
		return nil, httpx.BadRequest("discount must be either fixed or percent, non-negative")
	}
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if err := checkBranch(id, o.BranchID); err != nil {
		return nil, err
	}
	if Terminal(o.Status) {
		return nil, httpx.Conflict("order_closed", "order is "+o.Status)
	}
	before := map[string]any{"percent_bps": o.DiscountPercentBps, "fixed_cents": o.DiscountFixedCents}
	if _, err := tx.Exec(ctx, `UPDATE orders SET discount_percent_bps=$2,discount_fixed_cents=$3,discount_note=$4 WHERE id=$1`, o.ID, percentBps, fixed, note); err != nil {
		return nil, err
	}
	o.DiscountPercentBps, o.DiscountFixedCents = percentBps, fixed
	if err := s.recompute(ctx, tx, o); err != nil {
		return nil, err
	}
	n, err := s.Get(ctx, tx, orderID, false)
	if err != nil {
		return nil, err
	}
	if n.PaidCents-n.RefundedCents > n.TotalCents {
		return nil, httpx.Conflict("overpaid", "discount would exceed what the customer has already paid; refund first")
	}
	if err := audit.Log(ctx, tx, id, id.MerchantID, audit.Entry{Action: "order.discount", EntityType: "order", EntityID: o.ID.String(), Before: before,
		After: map[string]any{"percent_bps": percentBps, "fixed_cents": fixed, "note": note, "discount_cents": n.DiscountCents}}); err != nil {
		return nil, err
	}
	if err := s.event(ctx, tx, id, o, "order.updated", "", "", map[string]any{"discount": true}); err != nil {
		return nil, err
	}
	return n, nil
}

// Transition moves an order through the state machine.
func (s *Service) Transition(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID, to, reason string) (*Order, error) {
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if err := checkBranch(id, o.BranchID); err != nil {
		return nil, err
	}
	if o.Status == to {
		return o, nil // idempotent
	}
	if !CanTransition(o.Status, to) {
		return nil, httpx.Conflict("invalid_transition", fmt.Sprintf("cannot move order from %s to %s", o.Status, to))
	}
	reason = strings.TrimSpace(reason)
	switch to {
	case StPlaced:
		return s.Place(ctx, tx, id, orderID)
	case StAccepted, StPreparing, StReady, StServed:
		if !id.Can(auth.PermKDS) && !id.Can(auth.PermOrderCreate) {
			return nil, httpx.Forbidden("missing permission kds.use or order.create")
		}
	case StCompleted:
		if !id.Can(auth.PermOrderCreate) && !id.Can(auth.PermPaymentTake) {
			return nil, httpx.Forbidden("missing permission order.create")
		}
		if o.TotalCents > 0 && o.PaidCents-o.RefundedCents < o.TotalCents {
			return nil, httpx.Conflict("unpaid", "order is not fully paid")
		}
	case StCancelled, StVoid:
		needVoid := !(o.Status == StDraft && to == StCancelled)
		if needVoid && !id.Can(auth.PermOrderVoid) {
			return nil, httpx.Forbidden("missing permission order.void")
		}
		if !needVoid && !id.Can(auth.PermOrderCreate) {
			return nil, httpx.Forbidden("missing permission order.create")
		}
		if needVoid && reason == "" {
			return nil, httpx.BadRequest("a reason is required")
		}
		if o.PaidCents-o.RefundedCents != 0 {
			return nil, httpx.Conflict("has_payments", "refund the payments before cancelling or voiding this order")
		}
		if err := s.cancelLines(ctx, tx, id, o); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status=$2,version=version+1,
		completed_at=CASE WHEN $2='completed' THEN now() ELSE completed_at END,
		cancel_reason=CASE WHEN $2 IN ('cancelled','void') THEN $3 ELSE cancel_reason END WHERE id=$1`, o.ID, to, reason); err != nil {
		return nil, err
	}
	// Order-level progress is mirrored on open lines.
	switch to {
	case StReady:
		_, err = tx.Exec(ctx, `UPDATE order_lines SET status='ready',ready_at=coalesce(ready_at,now()) WHERE order_id=$1 AND status IN ('pending','preparing')`, o.ID)
	case StPreparing:
		_, err = tx.Exec(ctx, `UPDATE order_lines SET status='preparing' WHERE order_id=$1 AND status IN ('pending','ready')`, o.ID)
	case StServed, StCompleted:
		_, err = tx.Exec(ctx, `UPDATE order_lines SET status='served',ready_at=coalesce(ready_at,now()) WHERE order_id=$1 AND status IN ('pending','preparing','ready')`, o.ID)
	}
	if err != nil {
		return nil, err
	}
	if to == StCancelled || to == StVoid {
		if err := audit.Log(ctx, tx, id, id.MerchantID, audit.Entry{Action: "order." + to, EntityType: "order", EntityID: o.ID.String(), Meta: map[string]any{"reason": reason, "from": o.Status, "total_cents": o.TotalCents}}); err != nil {
			return nil, err
		}
	}
	if err := s.event(ctx, tx, id, o, "order.status", o.Status, to, map[string]any{"reason": reason}); err != nil {
		return nil, err
	}
	if to == StServed {
		if err := s.completeIfPaid(ctx, tx, id, o.ID); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, tx, orderID, false)
}

// cancelLines cancels remaining lines. Stock is returned only for food not yet made.
func (s *Service) cancelLines(ctx context.Context, tx pgx.Tx, id *httpx.Identity, o *Order) error {
	for _, l := range o.Lines {
		if l.Status == "cancelled" {
			continue
		}
		if l.Status == "pending" || l.Status == "preparing" {
			if err := inventory.ReverseForLine(ctx, tx, id.MerchantID, l.ID, memberPtr(id)); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(ctx, `UPDATE order_lines SET status='cancelled' WHERE order_id=$1 AND status<>'cancelled'`, o.ID)
	return err
}

// completeIfPaid finishes a served/ready order that is fully paid.
func (s *Service) completeIfPaid(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID) error {
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return err
	}
	if o.Status != StServed || o.TotalCents == 0 || o.PaidCents-o.RefundedCents < o.TotalCents {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status='completed',completed_at=now(),version=version+1 WHERE id=$1`, o.ID); err != nil {
		return err
	}
	return s.event(ctx, tx, id, o, "order.status", StServed, StCompleted, nil)
}

// AfterPayment is called by the payment module after paid/refunded totals changed.
func (s *Service) AfterPayment(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID) error {
	o, err := s.Get(ctx, tx, orderID, false)
	if err != nil {
		return err
	}
	if err := s.event(ctx, tx, id, o, "order.paid", "", "", map[string]any{"paid_cents": o.PaidCents, "refunded_cents": o.RefundedCents}); err != nil {
		return err
	}
	if s.Hooks != nil && s.Hooks.OnPaid != nil && o.TotalCents > 0 && o.PaidCents-o.RefundedCents >= o.TotalCents {
		if err := s.Hooks.OnPaid(ctx, tx, id.MerchantID, o); err != nil {
			return err
		}
	}
	return s.completeIfPaid(ctx, tx, id, orderID)
}

var lineTransitions = map[string][]string{
	"pending":   {"preparing", "ready"},
	"preparing": {"ready", "pending"},
	"ready":     {"served", "preparing"},
	"served":    {"ready"},
}

// SetLineStatus updates one line (KDS bump/recall) and derives the order status.
func (s *Service) SetLineStatus(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID, lineID uuid.UUID, to string) (*Order, error) {
	if !id.Can(auth.PermKDS) && !id.Can(auth.PermOrderCreate) {
		return nil, httpx.Forbidden("missing permission kds.use")
	}
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if err := checkBranch(id, o.BranchID); err != nil {
		return nil, err
	}
	if o.Status == StDraft || (Terminal(o.Status)) {
		return nil, httpx.Conflict("order_closed", "order is "+o.Status)
	}
	var line *Line
	for i := range o.Lines {
		if o.Lines[i].ID == lineID {
			line = &o.Lines[i]
		}
	}
	if line == nil {
		return nil, httpx.NotFound("line")
	}
	if line.Status == to {
		return o, nil
	}
	ok := false
	for _, t := range lineTransitions[line.Status] {
		if t == to {
			ok = true
		}
	}
	if !ok {
		return nil, httpx.Conflict("invalid_transition", fmt.Sprintf("cannot move line from %s to %s", line.Status, to))
	}
	if _, err := tx.Exec(ctx, `UPDATE order_lines SET status=$2, ready_at=CASE WHEN $2='ready' THEN now() WHEN $2 IN ('pending','preparing') THEN NULL ELSE ready_at END WHERE id=$1`, lineID, to); err != nil {
		return nil, err
	}
	line.Status = to
	// Derive the order status from active lines.
	derived := ""
	allServed, allDone, started := true, true, false
	active := 0
	for _, l := range o.Lines {
		if l.Status == "cancelled" {
			continue
		}
		active++
		if l.Status != "served" {
			allServed = false
		}
		if l.Status != "ready" && l.Status != "served" {
			allDone = false
		}
		if l.Status != "pending" {
			started = true
		}
	}
	switch {
	case active == 0:
	case allServed:
		derived = StServed
	case allDone:
		derived = StReady
	case started:
		derived = StPreparing
	}
	if derived != "" && derived != o.Status {
		if _, err := tx.Exec(ctx, `UPDATE orders SET status=$2,version=version+1 WHERE id=$1`, o.ID, derived); err != nil {
			return nil, err
		}
		if err := s.event(ctx, tx, id, o, "order.status", o.Status, derived, map[string]any{"line": lineID}); err != nil {
			return nil, err
		}
	} else if err := s.event(ctx, tx, id, o, "line.updated", "", "", map[string]any{"line": lineID, "status": to}); err != nil {
		return nil, err
	}
	if derived == StServed {
		if err := s.completeIfPaid(ctx, tx, id, o.ID); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, tx, orderID, false)
}

// CancelLine removes a line from a non-terminal order (requires order.void once fired).
func (s *Service) CancelLine(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID, lineID uuid.UUID, reason string) (*Order, error) {
	o, err := s.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if err := checkBranch(id, o.BranchID); err != nil {
		return nil, err
	}
	if Terminal(o.Status) {
		return nil, httpx.Conflict("order_closed", "order is "+o.Status)
	}
	var line *Line
	for i := range o.Lines {
		if o.Lines[i].ID == lineID {
			line = &o.Lines[i]
		}
	}
	if line == nil {
		return nil, httpx.NotFound("line")
	}
	if line.Status == "cancelled" {
		return o, nil
	}
	fired := o.Status != StDraft
	if fired {
		if !id.Can(auth.PermOrderVoid) {
			return nil, httpx.Forbidden("missing permission order.void")
		}
		if strings.TrimSpace(reason) == "" {
			return nil, httpx.BadRequest("a reason is required")
		}
	} else if !id.Can(auth.PermOrderCreate) {
		return nil, httpx.Forbidden("missing permission order.create")
	}
	if line.Status == "pending" || line.Status == "preparing" {
		if err := inventory.ReverseForLine(ctx, tx, id.MerchantID, lineID, memberPtr(id)); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE order_lines SET status='cancelled' WHERE id=$1`, lineID); err != nil {
		return nil, err
	}
	if err := s.recompute(ctx, tx, o); err != nil {
		return nil, err
	}
	n, err := s.Get(ctx, tx, orderID, false)
	if err != nil {
		return nil, err
	}
	if n.PaidCents-n.RefundedCents > n.TotalCents {
		return nil, httpx.Conflict("overpaid", "removing this line would leave the order overpaid; refund first")
	}
	if fired {
		if err := audit.Log(ctx, tx, id, id.MerchantID, audit.Entry{Action: "order.line_cancel", EntityType: "order", EntityID: o.ID.String(), Meta: map[string]any{"line": lineID, "name": line.Name, "reason": reason}}); err != nil {
			return nil, err
		}
	}
	if err := s.event(ctx, tx, id, o, "order.updated", "", "", map[string]any{"line_cancelled": lineID}); err != nil {
		return nil, err
	}
	return n, nil
}

func memberPtr(id *httpx.Identity) *uuid.UUID {
	if id == nil || id.MembershipID == uuid.Nil {
		return nil
	}
	return &id.MembershipID
}
