// Package booking handles table reservations (with optional deposits), the live
// waitlist/queue and booking settings.
//
// Capacity rule: for any time slot, the sum of party sizes of active reservations
// overlapping that slot must not exceed max_covers_per_slot. The check and the insert
// happen under a per-branch advisory lock so concurrent bookings can never oversell.
package booking

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/dinevo/restaurant-os/api/internal/events"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/notify"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB        *db.DB
	Providers *payment.Registry
}

type Settings struct {
	Enabled             bool   `json:"enabled"`
	SlotMinutes         int    `json:"slot_minutes"`
	DefaultDurationMin  int    `json:"default_duration_min"`
	MaxCoversPerSlot    int    `json:"max_covers_per_slot"`
	MaxPartySize        int    `json:"max_party_size"`
	MinNoticeMinutes    int    `json:"min_notice_minutes"`
	HorizonDays         int    `json:"horizon_days"`
	DepositPerHeadCents int64  `json:"deposit_per_head_cents"`
	OpenTime            string `json:"open_time"`
	CloseTime           string `json:"close_time"`
	AvgTurnMinutes      int    `json:"avg_turn_minutes"`
}

const setCols = `enabled,slot_minutes,default_duration_min,max_covers_per_slot,max_party_size,min_notice_minutes,horizon_days,deposit_per_head_cents,to_char(open_time,'HH24:MI'),to_char(close_time,'HH24:MI'),avg_turn_minutes`

func scanSettings(row pgx.Row) (Settings, error) {
	var s Settings
	err := row.Scan(&s.Enabled, &s.SlotMinutes, &s.DefaultDurationMin, &s.MaxCoversPerSlot, &s.MaxPartySize, &s.MinNoticeMinutes, &s.HorizonDays, &s.DepositPerHeadCents, &s.OpenTime, &s.CloseTime, &s.AvgTurnMinutes)
	return s, err
}

func defaultSettings() Settings {
	return Settings{SlotMinutes: 30, DefaultDurationMin: 90, MaxCoversPerSlot: 20, MaxPartySize: 10, MinNoticeMinutes: 60, HorizonDays: 30, OpenTime: "11:00", CloseTime: "22:00", AvgTurnMinutes: 10}
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	// staff
	rt.Tenant("GET", "/branches/{id}/booking-settings", auth.PermReservation, 200, m.getSettings)
	rt.Tenant("PUT", "/branches/{id}/booking-settings", auth.PermBranchManage, 200, m.putSettings)
	rt.Tenant("GET", "/branches/{id}/reservations", auth.PermReservation, 200, m.listReservations)
	rt.Tenant("POST", "/branches/{id}/reservations", auth.PermReservation, 201, m.staffCreate)
	rt.Tenant("POST", "/reservations/{id}/status", auth.PermReservation, 200, m.setStatus)
	rt.Tenant("GET", "/branches/{id}/waitlist", auth.PermReservation, 200, m.listWaitlist)
	rt.Tenant("POST", "/branches/{id}/waitlist", auth.PermReservation, 201, m.staffJoin)
	rt.Tenant("POST", "/waitlist/{id}/status", auth.PermReservation, 200, m.setWaitStatus)
	// public + customer
	rt.Public("GET", "/public/branches/{id}/availability", 200, m.availability)
	rt.Public("POST", "/public/branches/{id}/reservations", 201, m.publicBook)
	rt.Public("GET", "/public/reservations/{token}", 200, m.publicGet)
	rt.Public("POST", "/public/reservations/{token}/cancel", 200, m.publicCancel)
	rt.Public("POST", "/public/branches/{id}/waitlist", 201, m.publicJoin)
	rt.Public("GET", "/public/waitlist/{token}", 200, m.publicWait)
	rt.Public("POST", "/public/waitlist/{token}/leave", 200, m.publicLeave)
	rt.Customer("GET", "/customer/reservations", 200, m.myReservations)
}

func (m *Module) loadSettings(ctx context.Context, tx pgx.Tx, branch uuid.UUID) (Settings, error) {
	s, err := scanSettings(tx.QueryRow(ctx, `SELECT `+setCols+` FROM booking_settings WHERE branch_id=$1`, branch))
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultSettings(), nil
	}
	return s, err
}

func (m *Module) getSettings(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	return m.loadSettings(r.Context(), tx, bid)
}

func validHM(s string) bool { _, err := time.Parse("15:04", s); return err == nil }

func (m *Module) putSettings(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	var in Settings
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.SlotMinutes < 10 || in.SlotMinutes > 240 || in.DefaultDurationMin < 15 || in.MaxCoversPerSlot < 1 || in.MaxPartySize < 1 ||
		in.DepositPerHeadCents < 0 || in.HorizonDays < 1 || in.HorizonDays > 365 || !validHM(in.OpenTime) || !validHM(in.CloseTime) || in.OpenTime >= in.CloseTime {
		return nil, httpx.BadRequest("invalid booking settings")
	}
	if in.Enabled {
		var ok bool
		if err := tx.QueryRow(r.Context(), `SELECT merchant_has_module($1,'reservations')`, id.MerchantID).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, httpx.Err(402, "module_not_included", "reservations are not included in your plan").With("module", "reservations")
		}
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO booking_settings(branch_id,merchant_id,enabled,slot_minutes,default_duration_min,max_covers_per_slot,max_party_size,min_notice_minutes,horizon_days,deposit_per_head_cents,open_time,close_time,avg_turn_minutes)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::time,$12::time,$13)
		ON CONFLICT (branch_id) DO UPDATE SET enabled=$3,slot_minutes=$4,default_duration_min=$5,max_covers_per_slot=$6,max_party_size=$7,min_notice_minutes=$8,horizon_days=$9,deposit_per_head_cents=$10,open_time=$11::time,close_time=$12::time,avg_turn_minutes=$13`,
		bid, id.MerchantID, in.Enabled, in.SlotMinutes, in.DefaultDurationMin, in.MaxCoversPerSlot, in.MaxPartySize, in.MinNoticeMinutes, in.HorizonDays, in.DepositPerHeadCents, in.OpenTime, in.CloseTime, in.AvgTurnMinutes)
	if db.IsFK(err) {
		return nil, httpx.NotFound("branch")
	}
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "booking.settings", EntityType: "branch", EntityID: bid.String(), After: in})
}

// ---- capacity ----

type Reservation struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	GuestName     string     `json:"guest_name"`
	GuestPhone    string     `json:"guest_phone"`
	PartySize     int        `json:"party_size"`
	StartsAt      time.Time  `json:"starts_at"`
	DurationMin   int        `json:"duration_min"`
	Status        string     `json:"status"`
	TableID       *uuid.UUID `json:"table_id,omitempty"`
	DepositCents  int64      `json:"deposit_cents"`
	DepositStatus string     `json:"deposit_status"`
	Notes         string     `json:"notes"`
	ManageToken   string     `json:"manage_token,omitempty"`
}

const resCols = `id,branch_id,guest_name,guest_phone,party_size,starts_at,duration_min,status,table_id,deposit_cents,deposit_status,notes,manage_token`

func scanRes(row pgx.Row) (Reservation, error) {
	var x Reservation
	err := row.Scan(&x.ID, &x.BranchID, &x.GuestName, &x.GuestPhone, &x.PartySize, &x.StartsAt, &x.DurationMin, &x.Status, &x.TableID, &x.DepositCents, &x.DepositStatus, &x.Notes, &x.ManageToken)
	return x, err
}

// activeStatuses hold capacity.
const activeStatuses = `('pending_deposit','confirmed','seated')`

// coversAt returns covers already booked that overlap [start, start+dur).
func coversOverlapping(ctx context.Context, tx pgx.Tx, branch uuid.UUID, start time.Time, dur int, exclude *uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT coalesce(sum(party_size),0)::int FROM reservations
		WHERE branch_id=$1 AND status IN `+activeStatuses+` AND ($4::uuid IS NULL OR id<>$4)
		AND starts_at < $2::timestamptz + make_interval(mins => $3) AND starts_at + make_interval(mins => duration_min) > $2::timestamptz`, branch, start, dur, exclude).Scan(&n)
	return n, err
}

// checkCapacity verifies every slot boundary inside the stay.
func checkCapacity(ctx context.Context, tx pgx.Tx, branch uuid.UUID, s Settings, start time.Time, dur, party int, exclude *uuid.UUID) error {
	for t := start; t.Before(start.Add(time.Duration(dur) * time.Minute)); t = t.Add(time.Duration(s.SlotMinutes) * time.Minute) {
		n, err := coversOverlapping(ctx, tx, branch, t, s.SlotMinutes, exclude)
		if err != nil {
			return err
		}
		if n+party > s.MaxCoversPerSlot {
			return httpx.Conflict("no_availability", "that time is fully booked")
		}
	}
	return nil
}

func lockBranch(ctx context.Context, tx pgx.Tx, branch uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 42))`, branch.String())
	return err
}

type branchInfo struct {
	Merchant uuid.UUID
	TZ       *time.Location
	Active   bool
}

func loadBranch(ctx context.Context, tx pgx.Tx, branch uuid.UUID) (*branchInfo, error) {
	var tz string
	var b branchInfo
	err := tx.QueryRow(ctx, `SELECT b.merchant_id,b.timezone,(b.active AND m.status='active') FROM branches b JOIN merchants m ON m.id=b.merchant_id WHERE b.id=$1`, branch).Scan(&b.Merchant, &tz, &b.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("restaurant")
	}
	if err != nil {
		return nil, err
	}
	b.TZ, err = time.LoadLocation(tz)
	if err != nil {
		b.TZ = time.UTC
	}
	return &b, nil
}

// withinHours checks the stay is inside opening time in the branch's local time.
func withinHours(s Settings, tz *time.Location, start time.Time, dur int) bool {
	l := start.In(tz)
	open, _ := time.Parse("15:04", s.OpenTime)
	closeT, _ := time.Parse("15:04", s.CloseTime)
	mins := l.Hour()*60 + l.Minute()
	return mins >= open.Hour()*60+open.Minute() && mins+dur <= closeT.Hour()*60+closeT.Minute()
}

type BookIn struct {
	GuestName  string    `json:"guest_name"`
	GuestPhone string    `json:"guest_phone"`
	PartySize  int       `json:"party_size"`
	StartsAt   time.Time `json:"starts_at"`
	Notes      string    `json:"notes"`
	// Online deposit payment (gateway method + reference) when a deposit is required.
	DepositMethod string `json:"deposit_method"`
	DepositRef    string `json:"deposit_reference"`
}

// create validates, enforces capacity under lock and stores the reservation.
func (m *Module) create(ctx context.Context, tx pgx.Tx, branch uuid.UUID, in BookIn, customer *uuid.UUID, staff bool, id *httpx.Identity) (*Reservation, error) {
	bi, err := loadBranch(ctx, tx, branch)
	if err != nil {
		return nil, err
	}
	if !bi.Active {
		return nil, httpx.NotFound("restaurant")
	}
	in.GuestName = strings.TrimSpace(in.GuestName)
	if in.GuestName == "" || len(in.GuestName) > 100 || len(in.Notes) > 500 {
		return nil, httpx.BadRequest("guest name required (notes max 500 chars)")
	}
	if strings.TrimSpace(in.GuestPhone) == "" && customer == nil {
		return nil, httpx.BadRequest("a phone number is required so the restaurant can reach you")
	}
	// All access below needs tenant scope; caller used the right tx type for its context.
	if err := lockBranch(ctx, tx, branch); err != nil {
		return nil, err
	}
	s, err := m.loadSettings(ctx, tx, branch)
	if err != nil {
		return nil, err
	}
	if !s.Enabled && !staff {
		return nil, httpx.Conflict("bookings_closed", "this restaurant is not taking online bookings")
	}
	if in.PartySize < 1 || in.PartySize > s.MaxPartySize {
		return nil, httpx.BadRequest(fmt.Sprintf("party size must be 1-%d", s.MaxPartySize))
	}
	now := time.Now()
	if !staff {
		if in.StartsAt.Before(now.Add(time.Duration(s.MinNoticeMinutes) * time.Minute)) {
			return nil, httpx.Conflict("too_soon", fmt.Sprintf("bookings need at least %d minutes notice", s.MinNoticeMinutes))
		}
		if in.StartsAt.After(now.AddDate(0, 0, s.HorizonDays)) {
			return nil, httpx.Conflict("too_far", "that date is too far ahead")
		}
	}
	if in.StartsAt.Minute()%s.SlotMinutes != 0 && s.SlotMinutes <= 60 && 60%s.SlotMinutes == 0 && in.StartsAt.Minute()%s.SlotMinutes != 0 {
		return nil, httpx.BadRequest("pick one of the offered time slots")
	}
	if !withinHours(s, bi.TZ, in.StartsAt, s.DefaultDurationMin) {
		return nil, httpx.Conflict("outside_hours", "the restaurant is not open at that time")
	}
	if err := checkCapacity(ctx, tx, branch, s, in.StartsAt, s.DefaultDurationMin, in.PartySize, nil); err != nil {
		return nil, err
	}
	deposit := s.DepositPerHeadCents * int64(in.PartySize)
	status, depStatus := "confirmed", "none"
	ref := ""
	if deposit > 0 && !staff {
		// Online bookings must pay the deposit through a real gateway method first.
		if !payment.OnlineMethods[in.DepositMethod] || !m.Providers.IsGateway(in.DepositMethod) {
			return nil, httpx.Err(402, "deposit_required", "a deposit is required to book").With("deposit_cents", deposit)
		}
		res, perr := m.Providers.For(in.DepositMethod).Charge(ctx, payment.ChargeRequest{PaymentID: uuid.NewString(), Method: in.DepositMethod, AmountCents: deposit, Reference: in.DepositRef})
		if perr != nil {
			return nil, httpx.Err(502, "provider_unavailable", "payment provider is unavailable; nothing was charged")
		}
		if !res.Captured {
			return nil, httpx.Err(402, "deposit_failed", "the deposit payment was declined: "+res.Failure)
		}
		depStatus, ref = "held", res.ProviderRef
	} else if deposit > 0 && staff {
		deposit = 0 // staff-created bookings waive the deposit
	}
	var out Reservation
	err = tx.QueryRow(ctx, `INSERT INTO reservations(merchant_id,branch_id,customer_id,guest_name,guest_phone,party_size,starts_at,duration_min,status,deposit_cents,deposit_status,deposit_payment_ref,notes)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING `+resCols, bi.Merchant, branch, customer, in.GuestName, strings.TrimSpace(in.GuestPhone), in.PartySize, in.StartsAt, s.DefaultDurationMin, status, deposit, depStatus, ref, in.Notes).
		Scan(&out.ID, &out.BranchID, &out.GuestName, &out.GuestPhone, &out.PartySize, &out.StartsAt, &out.DurationMin, &out.Status, &out.TableID, &out.DepositCents, &out.DepositStatus, &out.Notes, &out.ManageToken)
	if err != nil {
		return nil, err
	}
	if deposit > 0 && depStatus == "held" {
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(merchant_id,branch_id,entry_type,method,amount_cents,memo) VALUES($1,$2,'deposit',$3,$4,$5)`, bi.Merchant, branch, in.DepositMethod, deposit, "reservation "+out.ID.String()); err != nil {
			return nil, err
		}
	}
	if customer != nil {
		mid := bi.Merchant
		if err := notify.EnqueueBest(ctx, tx, &mid, *customer, "service", "reservation.confirmed", map[string]any{"reservation_id": out.ID, "starts_at": out.StartsAt, "party_size": out.PartySize}, "res-confirm-"+out.ID.String()); err != nil {
			return nil, err
		}
	}
	return &out, events.Notify(ctx, tx, events.Event{MerchantID: bi.Merchant, BranchID: branch, Kind: "reservation.created"})
}

// ---- availability ----

type Slot struct {
	Start     time.Time `json:"starts_at"`
	Remaining int       `json:"remaining_covers"`
}

func (m *Module) availability(r *http.Request, tx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	bi, err := loadBranch(r.Context(), tx, bid)
	if err != nil {
		return nil, err
	}
	if !bi.Active {
		return nil, httpx.NotFound("restaurant")
	}
	s, err := m.loadSettings(r.Context(), tx, bid)
	if err != nil {
		return nil, err
	}
	if !s.Enabled {
		return map[string]any{"enabled": false, "slots": []Slot{}}, nil
	}
	day, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), bi.TZ)
	if err != nil {
		return nil, httpx.BadRequest("date must be YYYY-MM-DD")
	}
	party := 2
	fmt.Sscanf(r.URL.Query().Get("party"), "%d", &party)
	if party < 1 || party > s.MaxPartySize {
		return nil, httpx.BadRequest(fmt.Sprintf("party size must be 1-%d", s.MaxPartySize))
	}
	open, _ := time.Parse("15:04", s.OpenTime)
	closeT, _ := time.Parse("15:04", s.CloseTime)
	out := []Slot{}
	now := time.Now()
	for t := day.Add(time.Duration(open.Hour()*60+open.Minute()) * time.Minute); ; t = t.Add(time.Duration(s.SlotMinutes) * time.Minute) {
		if !withinHours(s, bi.TZ, t, s.DefaultDurationMin) {
			break
		}
		_ = closeT
		if t.After(now.Add(time.Duration(s.MinNoticeMinutes)*time.Minute)) && t.Before(now.AddDate(0, 0, s.HorizonDays)) {
			ok := true
			remaining := s.MaxCoversPerSlot
			for x := t; x.Before(t.Add(time.Duration(s.DefaultDurationMin) * time.Minute)); x = x.Add(time.Duration(s.SlotMinutes) * time.Minute) {
				n, err := coversOverlapping(r.Context(), tx, bid, x, s.SlotMinutes, nil)
				if err != nil {
					return nil, err
				}
				if s.MaxCoversPerSlot-n < remaining {
					remaining = s.MaxCoversPerSlot - n
				}
				if n+party > s.MaxCoversPerSlot {
					ok = false
				}
			}
			if ok {
				out = append(out, Slot{Start: t, Remaining: remaining})
			}
		}
	}
	return map[string]any{"enabled": true, "slots": out, "deposit_per_head_cents": s.DepositPerHeadCents, "duration_min": s.DefaultDurationMin}, nil
}

// ---- public/customer endpoints (platform tx; they only touch one branch's rows by explicit id) ----

func (m *Module) scopedTenantTx(ctx context.Context, merchant uuid.UUID, fn func(tx pgx.Tx) error) error {
	return m.DB.Tenant(ctx, merchant, fn)
}

func (m *Module) publicBook(r *http.Request, ptx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in BookIn
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	bi, err := loadBranch(r.Context(), ptx, bid)
	if err != nil {
		return nil, err
	}
	var customer *uuid.UUID
	if cid := httpx.IdentityFrom(r.Context()); cid != nil && cid.CustomerID != uuid.Nil {
		c := cid.CustomerID
		customer = &c
	}
	var out *Reservation
	// Run in the tenant scope so RLS applies to every write.
	err = m.scopedTenantTx(r.Context(), bi.Merchant, func(tx pgx.Tx) (e error) {
		out, e = m.create(r.Context(), tx, bid, in, customer, false, nil)
		return
	})
	return out, err
}

func (m *Module) byToken(ctx context.Context, tx pgx.Tx, token string) (*Reservation, uuid.UUID, error) {
	var merchant uuid.UUID
	x, err := scanRes(tx.QueryRow(ctx, `SELECT `+resCols+` FROM reservations WHERE manage_token=$1`, token))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, merchant, httpx.NotFound("reservation")
	}
	if err != nil {
		return nil, merchant, err
	}
	err = tx.QueryRow(ctx, `SELECT merchant_id FROM reservations WHERE id=$1`, x.ID).Scan(&merchant)
	return &x, merchant, err
}

func (m *Module) publicGet(r *http.Request, tx pgx.Tx) (any, error) {
	x, _, err := m.byToken(r.Context(), tx, web.Param(r, "token"))
	if err != nil {
		return nil, err
	}
	x.ManageToken = ""
	return x, nil
}

// cancellation refunds the deposit when cancelled at least 24h ahead, otherwise it is forfeited.
func (m *Module) publicCancel(r *http.Request, ptx pgx.Tx) (any, error) {
	x, merchant, err := m.byToken(r.Context(), ptx, web.Param(r, "token"))
	if err != nil {
		return nil, err
	}
	var out *Reservation
	err = m.scopedTenantTx(r.Context(), merchant, func(tx pgx.Tx) error {
		out, err = m.cancel(r.Context(), tx, x.ID, nil, "cancelled by guest")
		return err
	})
	return out, err
}

func (m *Module) cancel(ctx context.Context, tx pgx.Tx, id uuid.UUID, actor *httpx.Identity, reason string) (*Reservation, error) {
	x, err := scanRes(tx.QueryRow(ctx, `SELECT `+resCols+` FROM reservations WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("reservation")
	}
	if err != nil {
		return nil, err
	}
	if x.Status == "cancelled" {
		return &x, nil
	}
	if x.Status != "confirmed" && x.Status != "pending_deposit" {
		return nil, httpx.Conflict("not_cancellable", "this reservation can no longer be cancelled")
	}
	newDep := x.DepositStatus
	if x.DepositStatus == "held" {
		if time.Until(x.StartsAt) >= 24*time.Hour || actor != nil { // staff cancellations always refund
			newDep = "refunded"
			var merchant uuid.UUID
			_ = tx.QueryRow(ctx, `SELECT merchant_id FROM reservations WHERE id=$1`, id).Scan(&merchant)
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(merchant_id,branch_id,entry_type,method,amount_cents,memo) VALUES($1,$2,'deposit_refund','',$3,$4)`, merchant, x.BranchID, -x.DepositCents, "reservation "+id.String()); err != nil {
				return nil, err
			}
		} else {
			newDep = "forfeited"
		}
	}
	if err := tx.QueryRow(ctx, `UPDATE reservations SET status='cancelled',cancelled_at=now(),deposit_status=$2,notes=CASE WHEN $3='' THEN notes ELSE notes || ' [' || $3 || ']' END WHERE id=$1 RETURNING `+resCols, id, newDep, reason).
		Scan(&x.ID, &x.BranchID, &x.GuestName, &x.GuestPhone, &x.PartySize, &x.StartsAt, &x.DurationMin, &x.Status, &x.TableID, &x.DepositCents, &x.DepositStatus, &x.Notes, &x.ManageToken); err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	_ = tx.QueryRow(ctx, `SELECT merchant_id FROM reservations WHERE id=$1`, id).Scan(&merchant)
	if actor != nil {
		if err := audit.Log(ctx, tx, actor, merchant, audit.Entry{Action: "reservation.cancel", EntityType: "reservation", EntityID: id.String(), Meta: map[string]any{"reason": reason, "deposit": newDep}}); err != nil {
			return nil, err
		}
	}
	x.ManageToken = ""
	return &x, events.Notify(ctx, tx, events.Event{MerchantID: merchant, BranchID: x.BranchID, Kind: "reservation.updated"})
}

func (m *Module) myReservations(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT `+resCols+`,(SELECT name FROM merchants WHERE id=reservations.merchant_id) FROM reservations WHERE customer_id=$1 ORDER BY starts_at DESC LIMIT 100`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type row struct {
		Reservation
		Restaurant string `json:"restaurant"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.BranchID, &x.GuestName, &x.GuestPhone, &x.PartySize, &x.StartsAt, &x.DurationMin, &x.Status, &x.TableID, &x.DepositCents, &x.DepositStatus, &x.Notes, &x.ManageToken, &x.Restaurant); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- staff ----

func (m *Module) listReservations(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	var tz string
	if err := tx.QueryRow(r.Context(), `SELECT timezone FROM branches WHERE id=$1`, bid).Scan(&tz); err != nil {
		return nil, httpx.NotFound("branch")
	}
	day := r.URL.Query().Get("date")
	if day == "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = clock.Loc
		}
		day = time.Now().In(loc).Format("2006-01-02")
	}
	rows, err := tx.Query(r.Context(), `SELECT `+resCols+` FROM reservations WHERE branch_id=$1 AND (starts_at AT TIME ZONE $3)::date=$2::date ORDER BY starts_at`, bid, day, tz)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Reservation, error) {
		var x Reservation
		err := rs.Scan(&x.ID, &x.BranchID, &x.GuestName, &x.GuestPhone, &x.PartySize, &x.StartsAt, &x.DurationMin, &x.Status, &x.TableID, &x.DepositCents, &x.DepositStatus, &x.Notes, &x.ManageToken)
		x.ManageToken = ""
		return x, err
	})
}

func (m *Module) staffCreate(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	var in BookIn
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	x, err := m.create(r.Context(), tx, bid, in, nil, true, id)
	if err != nil {
		return nil, err
	}
	x.ManageToken = ""
	return x, nil
}

func (m *Module) setStatus(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status  string     `json:"status"`
		TableID *uuid.UUID `json:"table_id"`
		Reason  string     `json:"reason"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var branch uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT branch_id FROM reservations WHERE id=$1`, rid).Scan(&branch); err != nil {
		return nil, httpx.NotFound("reservation")
	}
	if !id.CanBranch(branch) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	if in.Status == "cancelled" {
		return m.cancel(r.Context(), tx, rid, id, in.Reason)
	}
	x, err := scanRes(tx.QueryRow(r.Context(), `SELECT `+resCols+` FROM reservations WHERE id=$1 FOR UPDATE`, rid))
	if err != nil {
		return nil, err
	}
	allowed := map[string][]string{"confirmed": {"seated", "no_show"}, "pending_deposit": {"confirmed"}, "seated": {"completed"}}
	ok := false
	for _, s := range allowed[x.Status] {
		if s == in.Status {
			ok = true
		}
	}
	if !ok {
		return nil, httpx.Conflict("invalid_transition", fmt.Sprintf("cannot move reservation from %s to %s", x.Status, in.Status))
	}
	dep := x.DepositStatus
	if in.Status == "no_show" && dep == "held" {
		dep = "forfeited"
	}
	if (in.Status == "seated" || in.Status == "completed") && dep == "held" {
		// Deposit is credited to the guest: record as refunded-to-bill (the cashier applies it as a tender manually).
		dep = "refunded"
		if _, err := tx.Exec(r.Context(), `INSERT INTO ledger_entries(merchant_id,branch_id,entry_type,method,amount_cents,memo) VALUES($1,$2,'deposit_refund','',$3,$4)`, id.MerchantID, branch, -x.DepositCents, "deposit applied: reservation "+rid.String()); err != nil {
			return nil, err
		}
	}
	err = tx.QueryRow(r.Context(), `UPDATE reservations SET status=$2,table_id=coalesce($3,table_id),deposit_status=$4 WHERE id=$1 RETURNING `+resCols, rid, in.Status, in.TableID, dep).
		Scan(&x.ID, &x.BranchID, &x.GuestName, &x.GuestPhone, &x.PartySize, &x.StartsAt, &x.DurationMin, &x.Status, &x.TableID, &x.DepositCents, &x.DepositStatus, &x.Notes, &x.ManageToken)
	if db.IsFK(err) {
		return nil, httpx.BadRequest("unknown table")
	}
	x.ManageToken = ""
	if err != nil {
		return nil, err
	}
	return x, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "reservation.status", EntityType: "reservation", EntityID: rid.String(), After: map[string]any{"status": in.Status, "deposit": dep}})
}

// ---- waitlist / queue ----

type WaitEntry struct {
	ID         uuid.UUID `json:"id"`
	TicketNo   int       `json:"ticket_no"`
	GuestName  string    `json:"guest_name"`
	GuestPhone string    `json:"guest_phone"`
	PartySize  int       `json:"party_size"`
	Status     string    `json:"status"`
	Position   int       `json:"position"`
	EtaMinutes int       `json:"eta_minutes"`
	Token      string    `json:"token,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

const waitCols = `id,ticket_no,guest_name,guest_phone,party_size,status,token,created_at`

func (m *Module) join(ctx context.Context, tx pgx.Tx, branch uuid.UUID, name, phone string, party int, customer *uuid.UUID, staff bool) (*WaitEntry, error) {
	bi, err := loadBranch(ctx, tx, branch)
	if err != nil {
		return nil, err
	}
	if !bi.Active {
		return nil, httpx.NotFound("restaurant")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 || party < 1 || party > 30 {
		return nil, httpx.BadRequest("name and party size (1-30) required")
	}
	if err := lockBranch(ctx, tx, branch); err != nil {
		return nil, err
	}
	s, err := m.loadSettings(ctx, tx, branch)
	if err != nil {
		return nil, err
	}
	if !s.Enabled && !staff {
		return nil, httpx.Conflict("queue_closed", "this restaurant is not taking queue tickets online")
	}
	day := time.Now().In(bi.TZ).Format("2006-01-02")
	// One active ticket per phone per branch (prevents queue spam).
	if phone = strings.TrimSpace(phone); phone != "" {
		var dup int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM waitlist_entries WHERE branch_id=$1 AND guest_phone=$2 AND status IN ('waiting','called')`, branch, phone).Scan(&dup); err != nil {
			return nil, err
		}
		if dup > 0 {
			return nil, httpx.Conflict("already_queued", "you already have a place in the queue")
		}
	}
	var next int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(ticket_no),0)+1 FROM waitlist_entries WHERE branch_id=$1 AND business_day=$2::date`, branch, day).Scan(&next); err != nil {
		return nil, err
	}
	var w WaitEntry
	err = tx.QueryRow(ctx, `INSERT INTO waitlist_entries(merchant_id,branch_id,customer_id,guest_name,guest_phone,party_size,business_day,ticket_no)
		VALUES($1,$2,$3,$4,$5,$6,$7::date,$8) RETURNING `+waitCols, bi.Merchant, branch, customer, name, phone, party, day, next).
		Scan(&w.ID, &w.TicketNo, &w.GuestName, &w.GuestPhone, &w.PartySize, &w.Status, &w.Token, &w.CreatedAt)
	if err != nil {
		return nil, err
	}
	w.Position, w.EtaMinutes, err = m.position(ctx, tx, branch, w.ID, s)
	if err != nil {
		return nil, err
	}
	return &w, events.Notify(ctx, tx, events.Event{MerchantID: bi.Merchant, BranchID: branch, Kind: "waitlist.updated"})
}

// position = number of waiting parties ahead + 1; ETA = ahead * avg turn minutes.
func (m *Module) position(ctx context.Context, tx pgx.Tx, branch, entry uuid.UUID, s Settings) (int, int, error) {
	var ahead int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM waitlist_entries w WHERE w.branch_id=$1 AND w.status IN ('waiting','called')
		AND w.created_at < (SELECT created_at FROM waitlist_entries WHERE id=$2)`, branch, entry).Scan(&ahead)
	return ahead + 1, ahead * s.AvgTurnMinutes, err
}

func (m *Module) publicJoin(r *http.Request, ptx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Name  string `json:"guest_name"`
		Phone string `json:"guest_phone"`
		Party int    `json:"party_size"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	bi, err := loadBranch(r.Context(), ptx, bid)
	if err != nil {
		return nil, err
	}
	var customer *uuid.UUID
	if cid := httpx.IdentityFrom(r.Context()); cid != nil && cid.CustomerID != uuid.Nil {
		c := cid.CustomerID
		customer = &c
	}
	var out *WaitEntry
	err = m.scopedTenantTx(r.Context(), bi.Merchant, func(tx pgx.Tx) (e error) {
		out, e = m.join(r.Context(), tx, bid, in.Name, in.Phone, in.Party, customer, false)
		return
	})
	return out, err
}

func (m *Module) publicWait(r *http.Request, ptx pgx.Tx) (any, error) {
	var id, branch, merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT id,branch_id,merchant_id FROM waitlist_entries WHERE token=$1`, web.Param(r, "token")).Scan(&id, &branch, &merchant); err != nil {
		return nil, httpx.NotFound("queue ticket")
	}
	var out WaitEntry
	err := m.scopedTenantTx(r.Context(), merchant, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT `+waitCols+` FROM waitlist_entries WHERE id=$1`, id).Scan(&out.ID, &out.TicketNo, &out.GuestName, &out.GuestPhone, &out.PartySize, &out.Status, &out.Token, &out.CreatedAt); err != nil {
			return err
		}
		s, err := m.loadSettings(r.Context(), tx, branch)
		if err != nil {
			return err
		}
		if out.Status == "waiting" || out.Status == "called" {
			out.Position, out.EtaMinutes, err = m.position(r.Context(), tx, branch, id, s)
		}
		out.Token, out.GuestPhone = "", ""
		return err
	})
	return out, err
}

func (m *Module) publicLeave(r *http.Request, ptx pgx.Tx) (any, error) {
	var id, branch, merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT id,branch_id,merchant_id FROM waitlist_entries WHERE token=$1`, web.Param(r, "token")).Scan(&id, &branch, &merchant); err != nil {
		return nil, httpx.NotFound("queue ticket")
	}
	err := m.scopedTenantTx(r.Context(), merchant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE waitlist_entries SET status='left' WHERE id=$1 AND status IN ('waiting','called')`, id); err != nil {
			return err
		}
		return events.Notify(r.Context(), tx, events.Event{MerchantID: merchant, BranchID: branch, Kind: "waitlist.updated"})
	})
	return map[string]any{"ok": true}, err
}

func (m *Module) listWaitlist(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	s, err := m.loadSettings(r.Context(), tx, bid)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT `+waitCols+` FROM waitlist_entries WHERE branch_id=$1 AND status IN ('waiting','called') ORDER BY created_at`, bid)
	if err != nil {
		return nil, err
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (WaitEntry, error) {
		var w WaitEntry
		err := rs.Scan(&w.ID, &w.TicketNo, &w.GuestName, &w.GuestPhone, &w.PartySize, &w.Status, &w.Token, &w.CreatedAt)
		w.Token = ""
		return w, err
	})
	for i := range list {
		list[i].Position, list[i].EtaMinutes = i+1, i*s.AvgTurnMinutes
	}
	return list, err
}

func (m *Module) staffJoin(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	var in struct {
		Name  string `json:"guest_name"`
		Phone string `json:"guest_phone"`
		Party int    `json:"party_size"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	w, err := m.join(r.Context(), tx, bid, in.Name, in.Phone, in.Party, nil, true)
	if w != nil {
		w.Token = ""
	}
	return w, err
}

func (m *Module) setWaitStatus(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	wid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	switch in.Status {
	case "called", "seated", "left", "no_show":
	default:
		return nil, httpx.BadRequest("status must be called, seated, left or no_show")
	}
	var branch uuid.UUID
	var cust *uuid.UUID
	var cur string
	if err := tx.QueryRow(r.Context(), `SELECT branch_id,customer_id,status FROM waitlist_entries WHERE id=$1 FOR UPDATE`, wid).Scan(&branch, &cust, &cur); err != nil {
		return nil, httpx.NotFound("queue ticket")
	}
	if !id.CanBranch(branch) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	if cur != "waiting" && cur != "called" {
		return nil, httpx.Conflict("closed", "this ticket is already closed")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE waitlist_entries SET status=$2, called_at=CASE WHEN $2='called' THEN now() ELSE called_at END WHERE id=$1`, wid, in.Status); err != nil {
		return nil, err
	}
	if in.Status == "called" && cust != nil {
		mid := id.MerchantID
		if err := notify.EnqueueBest(r.Context(), tx, &mid, *cust, "service", "queue.called", map[string]any{"ticket": wid}, "queue-called-"+wid.String()); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true}, events.Notify(r.Context(), tx, events.Event{MerchantID: id.MerchantID, BranchID: branch, Kind: "waitlist.updated"})
}
