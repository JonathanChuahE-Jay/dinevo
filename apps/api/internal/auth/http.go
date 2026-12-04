package auth

import (
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

// Routes registers public auth endpoints (rate limited per client IP).
func (s *Service) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	lim := newLimiter(20, time.Minute)
	r.Group(func(r chi.Router) {
		r.Use(lim.middleware)
		r.Method("POST", "/auth/signup", h(s.hSignup))
		r.Method("POST", "/auth/login", h(s.hLogin))
		r.Method("POST", "/auth/pin-login", h(s.hPinLogin))
		r.Method("POST", "/auth/refresh", h(s.hRefresh))
	})
	r.Method("POST", "/auth/logout", h(s.hLogout))
	r.Method("POST", "/auth/switch", h(s.hSwitch))
	r.Method("GET", "/auth/me", h(s.hMe))
}

func (s *Service) hSignup(w http.ResponseWriter, r *http.Request) error {
	var in SignupInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	m, err := s.Signup(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, m)
	return nil
}

func (s *Service) hLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Email, Password string }
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	res, err := s.Login(r.Context(), in.Email, in.Password)
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, res)
	return nil
}

func (s *Service) hPinLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Merchant  string `json:"merchant"`
		StaffCode string `json:"staff_code"`
		PIN       string `json:"pin"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	res, err := s.PinLogin(r.Context(), in.Merchant, in.StaffCode, in.PIN)
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, res)
	return nil
}

func (s *Service) hRefresh(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	t, err := s.Refresh(r.Context(), in.RefreshToken)
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, t)
	return nil
}

func (s *Service) hLogout(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if err := s.Logout(r.Context(), in.RefreshToken); err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (s *Service) hSwitch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.Require(r)
	if err != nil {
		return err
	}
	var in struct {
		MembershipID string `json:"membership_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	mid, err := httpx.ParseUUID(in.MembershipID, "membership_id")
	if err != nil {
		return err
	}
	res, err := s.SwitchContext(r.Context(), id.UserID, mid)
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, res)
	return nil
}

func (s *Service) hMe(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.Require(r)
	if err != nil {
		return err
	}
	var u UserInfo
	var ms []Membership
	err = s.DB.PlatformTx(r.Context(), func(tx pgxTx) error {
		if err := tx.QueryRow(r.Context(), `SELECT id,name,email,is_platform_admin FROM users WHERE id=$1`, id.UserID).Scan(&u.ID, &u.Name, &u.Email, &u.PlatformAdmin); err != nil {
			return err
		}
		var e error
		ms, e = s.memberships(r.Context(), tx, id.UserID)
		return e
	})
	if err != nil {
		return err
	}
	perms := []string{}
	for p := range id.Perms {
		perms = append(perms, p)
	}
	httpx.JSON(w, 200, map[string]any{"user": u, "memberships": ms, "active_membership_id": nilIfZero(id), "role": id.Role, "branch_id": id.BranchID, "permissions": perms, "merchant_id": id.MerchantID})
	return nil
}

// ---- tiny in-memory fixed-window limiter (per IP) ----

type limiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	hits   map[string]*bucket
}

type bucket struct {
	count int
	reset time.Time
}

func newLimiter(n int, w time.Duration) *limiter {
	return &limiter{n: n, window: w, hits: map[string]*bucket{}}
}

func (l *limiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		now := time.Now()
		l.mu.Lock()
		b := l.hits[ip]
		if b == nil || now.After(b.reset) {
			b = &bucket{reset: now.Add(l.window)}
			l.hits[ip] = b
			if len(l.hits) > 10000 { // bound memory
				for k, v := range l.hits {
					if now.After(v.reset) {
						delete(l.hits, k)
					}
				}
			}
		}
		b.count++
		over := b.count > l.n
		l.mu.Unlock()
		if over {
			httpx.WriteError(w, r, httpx.Err(429, "rate_limited", "too many attempts, slow down"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
