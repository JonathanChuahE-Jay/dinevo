// Package customer implements end-customer identity (separate from staff users):
// signup/login, rotating refresh tokens, profile, data export and account deletion.
package customer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Service struct {
	DB         *db.DB
	Secret     []byte
	AccessTTL  time.Duration
	RefreshTTL time.Duration
	Now        func() time.Time
}

func New(d *db.DB, secret string, access, refresh time.Duration) *Service {
	return &Service{DB: d, Secret: []byte(secret), AccessTTL: access, RefreshTTL: refresh, Now: time.Now}
}

type claims struct {
	Kind string `json:"kind"` // always "customer"
	jwt.RegisteredClaims
}

type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type Profile struct {
	ID     uuid.UUID `json:"id"`
	Email  *string   `json:"email,omitempty"`
	Phone  *string   `json:"phone,omitempty"`
	Name   string    `json:"name"`
	Locale string    `json:"locale"`
}

func hashTok(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

func (s *Service) issue(ctx context.Context, tx pgx.Tx, id, family uuid.UUID) (*Tokens, error) {
	exp := s.Now().Add(s.AccessTTL)
	acc, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{Kind: "customer", RegisteredClaims: jwt.RegisteredClaims{
		Subject: id.String(), ExpiresAt: jwt.NewNumericDate(exp), IssuedAt: jwt.NewNumericDate(s.Now())}}).SignedString(s.Secret)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	ref := base64.RawURLEncoding.EncodeToString(b)
	if _, err := tx.Exec(ctx, `INSERT INTO customer_refresh_tokens(customer_id,family_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, id, family, hashTok(ref), s.Now().Add(s.RefreshTTL)); err != nil {
		return nil, err
	}
	return &Tokens{AccessToken: acc, RefreshToken: ref, ExpiresAt: exp}, nil
}

var errBad = httpx.Unauthorized("invalid credentials")

type SignupIn struct {
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Name     string `json:"name"`
	Password string `json:"password"`
	Locale   string `json:"locale"`
}

func (s *Service) Signup(ctx context.Context, in SignupIn) (*Profile, *Tokens, error) {
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Phone = strings.TrimSpace(in.Phone)
	if in.Email == "" && in.Phone == "" {
		return nil, nil, httpx.BadRequest("email or phone required")
	}
	if in.Email != "" && !strings.Contains(in.Email, "@") {
		return nil, nil, httpx.BadRequest("invalid email")
	}
	if len(in.Password) < 8 {
		return nil, nil, httpx.BadRequest("password must be at least 8 characters")
	}
	if in.Locale == "" {
		in.Locale = "en"
	}
	h, err := auth.HashSecret(in.Password)
	if err != nil {
		return nil, nil, err
	}
	var p Profile
	var tk *Tokens
	err = s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO customers(email,phone,name,password_hash,locale) VALUES(nullif($1,''),nullif($2,''),$3,$4,$5) RETURNING id,email,phone,name,locale`,
			in.Email, in.Phone, in.Name, h, in.Locale).Scan(&p.ID, &p.Email, &p.Phone, &p.Name, &p.Locale)
		if db.IsUnique(err) {
			return httpx.Conflict("account_exists", "an account with this email or phone already exists")
		}
		if err != nil {
			return err
		}
		tk, err = s.issue(ctx, tx, p.ID, uuid.New())
		return err
	})
	return &p, tk, err
}

func (s *Service) Login(ctx context.Context, ident, password string) (*Profile, *Tokens, error) {
	ident = strings.TrimSpace(ident)
	var p Profile
	var tk *Tokens
	err := s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		var hash *string
		var status string
		err := tx.QueryRow(ctx, `SELECT id,email,phone,name,locale,password_hash,status FROM customers
			WHERE (lower(email)=lower($1) OR phone=$1) AND status<>'deleted'`, ident).Scan(&p.ID, &p.Email, &p.Phone, &p.Name, &p.Locale, &hash, &status)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && hash == nil) {
			auth.VerifySecret(password, "$argon2id$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
			return errBad
		}
		if err != nil {
			return err
		}
		if status != "active" || !auth.VerifySecret(password, *hash) {
			return errBad
		}
		tk, err = s.issue(ctx, tx, p.ID, uuid.New())
		return err
	})
	return &p, tk, err
}

func (s *Service) Refresh(ctx context.Context, token string) (*Tokens, error) {
	var tk *Tokens
	reuse := false
	err := s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		var id, cid, fam uuid.UUID
		var exp time.Time
		var used, rev *time.Time
		err := tx.QueryRow(ctx, `SELECT id,customer_id,family_id,expires_at,used_at,revoked_at FROM customer_refresh_tokens WHERE token_hash=$1 FOR UPDATE`, hashTok(token)).Scan(&id, &cid, &fam, &exp, &used, &rev)
		if err != nil || rev != nil || exp.Before(s.Now()) {
			return errBad
		}
		if used != nil {
			reuse = true
			return nil
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT status='active' FROM customers WHERE id=$1`, cid).Scan(&ok); err != nil || !ok {
			return errBad
		}
		if _, err := tx.Exec(ctx, `UPDATE customer_refresh_tokens SET used_at=now() WHERE id=$1`, id); err != nil {
			return err
		}
		tk, err = s.issue(ctx, tx, cid, fam)
		return err
	})
	if err != nil {
		return nil, err
	}
	if reuse {
		_, _ = s.DB.Platform.Exec(ctx, `UPDATE customer_refresh_tokens SET revoked_at=now() WHERE family_id=(SELECT family_id FROM customer_refresh_tokens WHERE token_hash=$1)`, hashTok(token))
		return nil, errBad
	}
	return tk, nil
}

// Authenticate attaches a customer identity when a valid customer bearer token is present.
// It must run after the staff authenticator and only acts on tokens with kind=customer.
func (s *Service) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if tok == "" || httpx.IdentityFrom(r.Context()) != nil {
			next.ServeHTTP(w, r)
			return
		}
		var c claims
		t, err := jwt.ParseWithClaims(tok, &c, func(*jwt.Token) (any, error) { return s.Secret, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(s.Now))
		if err != nil || !t.Valid || c.Kind != "customer" {
			next.ServeHTTP(w, r)
			return
		}
		cid, err := uuid.Parse(c.Subject)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		var ok bool
		if err := s.DB.Platform.QueryRow(r.Context(), `SELECT status='active' FROM customers WHERE id=$1`, cid).Scan(&ok); err != nil || !ok {
			httpx.WriteError(w, r, httpx.Unauthorized("account unavailable"))
			return
		}
		next.ServeHTTP(w, r.WithContext(httpx.WithIdentity(r.Context(), &httpx.Identity{CustomerID: cid, Perms: map[string]bool{}})))
	})
}

// Routes mounts /customer/* endpoints.
func (s *Service) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: s.DB}
	rt.Public("POST", "/customer/auth/signup", 201, func(r *http.Request, _ pgx.Tx) (any, error) {
		var in SignupIn
		if err := web.Decode(r, &in); err != nil {
			return nil, err
		}
		p, t, err := s.Signup(r.Context(), in)
		if err != nil {
			return nil, err
		}
		return map[string]any{"profile": p, "tokens": t}, nil
	})
	rt.Public("POST", "/customer/auth/login", 200, func(r *http.Request, _ pgx.Tx) (any, error) {
		var in struct{ Identifier, Password string }
		if err := web.Decode(r, &in); err != nil {
			return nil, err
		}
		p, t, err := s.Login(r.Context(), in.Identifier, in.Password)
		if err != nil {
			return nil, err
		}
		return map[string]any{"profile": p, "tokens": t}, nil
	})
	rt.Public("POST", "/customer/auth/refresh", 200, func(r *http.Request, _ pgx.Tx) (any, error) {
		var in struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := web.Decode(r, &in); err != nil {
			return nil, err
		}
		return s.Refresh(r.Context(), in.RefreshToken)
	})
	rt.Customer("GET", "/customer/me", 200, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
		var p Profile
		err := tx.QueryRow(r.Context(), `SELECT id,email,phone,name,locale FROM customers WHERE id=$1`, id.CustomerID).Scan(&p.ID, &p.Email, &p.Phone, &p.Name, &p.Locale)
		return p, err
	})
	rt.Customer("PATCH", "/customer/me", 200, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
		var in struct {
			Name   *string `json:"name"`
			Locale *string `json:"locale"`
		}
		if err := web.Decode(r, &in); err != nil {
			return nil, err
		}
		var p Profile
		err := tx.QueryRow(r.Context(), `UPDATE customers SET name=coalesce($2,name),locale=coalesce($3,locale) WHERE id=$1 RETURNING id,email,phone,name,locale`, id.CustomerID, in.Name, in.Locale).Scan(&p.ID, &p.Email, &p.Phone, &p.Name, &p.Locale)
		return p, err
	})
	// Account deletion: anonymises PII, revokes sessions. Orders keep their financial record (legal retention) without the link to a person.
	rt.Customer("DELETE", "/customer/me", 200, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
		for _, q := range []string{
			`UPDATE customer_refresh_tokens SET revoked_at=now() WHERE customer_id=$1`,
			`UPDATE customers SET status='deleted',email=NULL,phone=NULL,name='',password_hash=NULL WHERE id=$1`,
		} {
			if _, err := tx.Exec(r.Context(), q, id.CustomerID); err != nil {
				return nil, err
			}
		}
		return map[string]any{"ok": true}, nil
	})
}
