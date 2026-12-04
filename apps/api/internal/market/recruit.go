package market

import (
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/rate"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// Recruitment marketplace: restaurants post jobs; candidates browse and apply (logged in or as a guest with an
// email). Applicant personal data is visible only to the hiring restaurant, and candidates can withdraw.

func (m *Module) recruitRoutes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	j := rt.With("recruitment")
	j.Tenant("GET", "/jobs", auth.PermRecruitment, 200, m.listJobs)
	j.Tenant("POST", "/jobs", auth.PermRecruitment, 201, m.createJob)
	j.Tenant("POST", "/jobs/{id}/close", auth.PermRecruitment, 200, m.closeJob)
	j.Tenant("GET", "/jobs/{id}/applications", auth.PermRecruitment, 200, m.listApps)
	j.Tenant("POST", "/applications/{id}/status", auth.PermRecruitment, 200, m.setAppStatus)
	rt.Public("GET", "/public/jobs", 200, m.publicJobs)
	limiter := rate.New(5, time.Hour)
	r.With(limiter.Middleware).Method("POST", "/public/jobs/{id}/apply", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		var out any
		err := m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) (e error) { out, e = m.apply(r, tx); return })
		if err != nil {
			return err
		}
		httpx.JSON(w, 201, out)
		return nil
	}))
	rt.Public("POST", "/public/applications/{token}/withdraw", 200, m.withdraw)
}

type Job struct {
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Type        string     `json:"employment_type"`
	PayMin      *int64     `json:"pay_min_cents"`
	PayMax      *int64     `json:"pay_max_cents"`
	Status      string     `json:"status"`
	ClosesAt    *time.Time `json:"closes_at"`
	Restaurant  string     `json:"restaurant,omitempty"`
	Applicants  int        `json:"applicants,omitempty"`
}

func (m *Module) createJob(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		BranchID *uuid.UUID `json:"branch_id"`
		Job
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Type == "" {
		in.Type = "full_time"
	}
	if in.BranchID != nil && !id.CanBranch(*in.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	if strings.TrimSpace(in.Title) == "" || len(in.Title) > 120 || len(in.Description) > 5000 || (in.PayMin != nil && in.PayMax != nil && *in.PayMax < *in.PayMin) {
		return nil, httpx.BadRequest("title is required; pay range must be valid")
	}
	err := tx.QueryRow(r.Context(), `INSERT INTO job_posts(merchant_id,branch_id,title,description,employment_type,pay_min_cents,pay_max_cents,closes_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id,status`,
		id.MerchantID, in.BranchID, in.Title, in.Description, in.Type, in.PayMin, in.PayMax, in.ClosesAt).Scan(&in.ID, &in.Status)
	if db.IsCheck(err) {
		return nil, httpx.BadRequest("invalid employment type or pay range")
	}
	return in.Job, err
}

func (m *Module) listJobs(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT j.id,j.title,j.description,j.employment_type,j.pay_min_cents,j.pay_max_cents,j.status,j.closes_at,(SELECT count(*) FROM job_applications a WHERE a.job_id=j.id AND a.status<>'withdrawn') FROM job_posts j ORDER BY j.created_at DESC`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Job, error) {
		var j Job
		err := rs.Scan(&j.ID, &j.Title, &j.Description, &j.Type, &j.PayMin, &j.PayMax, &j.Status, &j.ClosesAt, &j.Applicants)
		return j, err
	})
}

func (m *Module) closeJob(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	jid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(r.Context(), `UPDATE job_posts SET status='closed' WHERE id=$1`, jid)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("job")
	}
	return map[string]any{"ok": true}, nil
}

func (m *Module) publicJobs(r *http.Request, ptx pgx.Tx) (any, error) {
	rows, err := ptx.Query(r.Context(), `SELECT j.id,j.title,j.description,j.employment_type,j.pay_min_cents,j.pay_max_cents,j.status,j.closes_at,mc.name
		FROM job_posts j JOIN merchants mc ON mc.id=j.merchant_id WHERE j.status='open' AND (j.closes_at IS NULL OR j.closes_at>now()) AND mc.status='active' AND merchant_has_module(mc.id,'recruitment')
		AND ($1='' OR lower(j.title) LIKE '%'||lower($1)||'%') ORDER BY j.created_at DESC LIMIT 100`, r.URL.Query().Get("q"))
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Job, error) {
		var j Job
		err := rs.Scan(&j.ID, &j.Title, &j.Description, &j.Type, &j.PayMin, &j.PayMax, &j.Status, &j.ClosesAt, &j.Restaurant)
		return j, err
	})
}

func (m *Module) apply(r *http.Request, ptx pgx.Tx) (any, error) {
	jid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Name    string `json:"name"`
		Email   string `json:"email"`
		Phone   string `json:"phone"`
		Message string `json:"message"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := mail.ParseAddress(in.Email); err != nil || strings.TrimSpace(in.Name) == "" || len(in.Name) > 100 || len(in.Message) > 4000 {
		return nil, httpx.BadRequest("name and a valid email are required")
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT j.merchant_id FROM job_posts j JOIN merchants mc ON mc.id=j.merchant_id WHERE j.id=$1 AND j.status='open' AND (j.closes_at IS NULL OR j.closes_at>now()) AND mc.status='active' AND merchant_has_module(mc.id,'recruitment')`, jid).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("job")
	}
	var cust *uuid.UUID
	if ident := httpx.IdentityFrom(r.Context()); ident != nil && ident.CustomerID != uuid.Nil {
		c := ident.CustomerID
		cust = &c
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		var token string
		err := tx.QueryRow(r.Context(), `INSERT INTO job_applications(merchant_id,job_id,customer_id,name,email,phone,message) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING manage_token`, merchant, jid, cust, in.Name, in.Email, in.Phone, in.Message).Scan(&token)
		if db.IsUnique(err) {
			return httpx.Conflict("already_applied", "you have already applied for this job")
		}
		out = map[string]any{"ok": true, "withdraw_token": token}
		return err
	})
	return out, err
}

func (m *Module) withdraw(r *http.Request, ptx pgx.Tx) (any, error) {
	var aid, merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT id,merchant_id FROM job_applications WHERE manage_token=$1`, web.Param(r, "token")).Scan(&aid, &merchant); err != nil {
		return nil, httpx.NotFound("application")
	}
	err := m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE job_applications SET status='withdrawn',message='',phone='' WHERE id=$1 AND status IN ('new','shortlisted')`, aid)
		return err
	})
	return map[string]any{"ok": true}, err
}

func (m *Module) listApps(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	jid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT id,name,email,phone,message,status,created_at FROM job_applications WHERE job_id=$1 AND status<>'withdrawn' ORDER BY created_at DESC`, jid)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID      uuid.UUID `json:"id"`
		Name    string    `json:"name"`
		Email   string    `json:"email"`
		Phone   string    `json:"phone"`
		Message string    `json:"message"`
		Status  string    `json:"status"`
		At      time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Name, &x.Email, &x.Phone, &x.Message, &x.Status, &x.At)
		return x, err
	})
}

func (m *Module) setAppStatus(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	aid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Status != "shortlisted" && in.Status != "rejected" && in.Status != "hired" {
		return nil, httpx.BadRequest("status must be shortlisted, rejected or hired")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE job_applications SET status=$2 WHERE id=$1 AND status<>'withdrawn'`, aid, in.Status)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("application")
	}
	return map[string]any{"ok": true}, nil
}
