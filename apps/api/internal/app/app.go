// Package app assembles the HTTP router from all modules.
package app

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/dinevo/restaurant-os/api/internal/admin"
	"github.com/dinevo/restaurant-os/api/internal/ai"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/billing"
	"github.com/dinevo/restaurant-os/api/internal/booking"
	"github.com/dinevo/restaurant-os/api/internal/config"
	"github.com/dinevo/restaurant-os/api/internal/customer"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/einvoice"
	"github.com/dinevo/restaurant-os/api/internal/engage"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/insights"
	"github.com/dinevo/restaurant-os/api/internal/inventory"
	"github.com/dinevo/restaurant-os/api/internal/kds"
	"github.com/dinevo/restaurant-os/api/internal/loyalty"
	"github.com/dinevo/restaurant-os/api/internal/market"
	"github.com/dinevo/restaurant-os/api/internal/menu"
	"github.com/dinevo/restaurant-os/api/internal/merchant"
	"github.com/dinevo/restaurant-os/api/internal/notify"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/orderapi"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/platform"
	"github.com/dinevo/restaurant-os/api/internal/qr"
	"github.com/dinevo/restaurant-os/api/internal/receipt"
	"github.com/dinevo/restaurant-os/api/internal/reporting"
	"github.com/dinevo/restaurant-os/api/internal/shift"
	"github.com/dinevo/restaurant-os/api/internal/stored"
	osync "github.com/dinevo/restaurant-os/api/internal/sync"
	"github.com/dinevo/restaurant-os/api/internal/website"
)

// Options are optional integration overrides (tests, production providers).
type Options struct {
	AI        ai.Chain
	DNS       website.DNS
	Registrar website.Registrar
	Submitter einvoice.Submitter
	// AllowPrivateWebhooks permits loopback webhook targets (tests only).
	AllowPrivateWebhooks bool
}

type App struct {
	Handler  http.Handler
	Hub      *kds.Hub
	Auth     *auth.Service
	Notify   *notify.Service
	Platform *platform.Module
	Billing  *billing.Module
	EInvoice *einvoice.Module
	Stored   *stored.Module
	Market   *market.Module
}

// New builds the router. useMockPayments enables the test gateway for non-cash methods.
func New(cfg config.Config, d *db.DB, useMockPayments bool, opts ...Options) *App {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	if len(o.AI) == 0 {
		o.AI = ai.Chain{ai.Local{}}
	}
	site := website.New(d)
	if o.DNS != nil {
		site.DNS = o.DNS
	}
	site.Registrar = o.Registrar
	a := auth.New(d, cfg.JWTSecret, cfg.AccessTTL, cfg.RefreshTTL, cfg.AutoApprove)
	orders := &order.Service{DB: d}
	providers := payment.DefaultRegistry(useMockPayments)
	pays := &payment.Service{DB: d, Orders: orders, Providers: providers}
	hub := kds.NewHub(d, cfg.CORSOrigins)
	cust := customer.New(d, cfg.JWTSecret, cfg.AccessTTL, cfg.RefreshTTL)
	notifier := notify.New(d, notify.Log{Chan: "push"}, notify.Log{Chan: "email"}, notify.Log{Chan: "whatsapp"}, notify.Log{Chan: "sms"})
	loy := &loyalty.Module{DB: d, Orders: orders, Payments: pays}
	menuMod := &menu.Module{DB: d}
	stor := stored.New(d, orders, pays, cfg.JWTSecret)
	mkt := market.New(d, pays)
	pays.OnInternalRefund = func(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, method string, paymentID uuid.UUID, amount int64) error {
		switch method {
		case "gift_card":
			return stored.RestoreCard(ctx, tx, merchant, paymentID, amount)
		case "subscription":
			return stored.RestoreCredit(ctx, tx, merchant, paymentID, amount)
		case "platform_points":
			return stored.RestorePlatform(ctx, tx, merchant, paymentID, amount)
		}
		return nil // points/voucher tenders: value stays spent (documented policy)
	}
	plat := platform.New(d)
	plat.AllowPrivate = o.AllowPrivateWebhooks
	bill := billing.New(d)
	einv := einvoice.New(d)
	if o.Submitter != nil {
		einv.Submitter = o.Submitter
	}
	orders.Hooks = &order.Hooks{
		OnPaid: func(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, ord *order.Order) error {
			if err := loy.OnPaid(ctx, tx, merchant, ord); err != nil {
				return err
			}
			if err := billing.OnPaid(ctx, tx, merchant, ord); err != nil {
				return err
			}
			return stored.EarnPlatform(ctx, tx, merchant, ord)
		},
		OnRefund: func(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, ord *order.Order, c int64) error {
			if err := loy.OnRefund(ctx, tx, merchant, ord, c); err != nil {
				return err
			}
			return billing.OnRefund(ctx, tx, merchant, ord, c)
		},
		OnEvent: func(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, ev string, ord *order.Order) error {
			key := fmt.Sprintf("%s-%s-%d", ev, ord.ID, ord.Version)
			return platform.Enqueue(ctx, tx, merchant, ev, key, map[string]any{"order_id": ord.ID, "order_no": ord.OrderNo, "status": ord.Status, "total_cents": ord.TotalCents, "paid_cents": ord.PaidCents, "branch_id": ord.BranchID})
		},
		OnStatus: func(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, o *order.Order, from, to string) error {
			if to == order.StCompleted || to == order.StCancelled || to == order.StVoid {
				return qr.CloseSessionsForOrder(ctx, tx, o.ID)
			}
			return nil
		},
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer, requestLog, cors(cfg.CORSOrigins), securityHeaders)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := d.App.Ping(ctx); err != nil {
			httpx.JSON(w, 503, map[string]any{"ok": false})
			return
		}
		httpx.JSON(w, 200, map[string]any{"ok": true})
	})
	r.Route("/v1", func(r chi.Router) {
		r.Use(a.Authenticate)
		r.Use(cust.Authenticate)
		r.Use(middleware.Timeout(30 * time.Second))
		a.Routes(r)
		(&merchant.Module{DB: d}).Routes(r)
		menuMod.Routes(r)
		cust.Routes(r)
		loy.Routes(r)
		(&booking.Module{DB: d, Providers: providers}).Routes(r)
		(&qr.Module{DB: d, Orders: orders, Payments: pays, Menu: menuMod}).Routes(r)
		(&engage.Module{DB: d}).Routes(r)
		(&ai.Module{DB: d, Provider: o.AI}).Routes(r)
		(&insights.Module{DB: d, Provider: o.AI}).Routes(r)
		site.Routes(r)
		bill.Routes(r)
		stor.Routes(r)
		stor.SubRoutes(r)
		stor.RewardRoutes(r)
		mkt.Routes(r)
		einv.Routes(r)
		plat.Routes(r)
		plat.APIRoutes(r, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			os, err := orders.List(r.Context(), tx, order.ListFilter{BranchID: branchFromQuery(r), Limit: 100})
			return os, err
		}, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			return menuMod.LoadBranchMenu(r.Context(), tx, branchFromQuery(r))
		})
		(&orderapi.Module{Orders: orders, Payments: pays}).Routes(r)
		(&shift.Module{DB: d}).Routes(r)
		(&reporting.Module{DB: d}).Routes(r)
		(&inventory.Module{DB: d}).Routes(r)
		(&receipt.Module{DB: d, Orders: orders, Payments: pays}).Routes(r)
		(&osync.Module{DB: d, Orders: orders, Payments: pays}).Routes(r)
		(&admin.Module{DB: d}).Routes(r)
		// The WebSocket route must not be wrapped by the timeout middleware.
	})
	r.Group(func(r chi.Router) {
		r.Use(a.Authenticate)
		(&kds.Module{DB: d, Hub: hub}).RoutesAt(r, "/v1")
	})
	return &App{Handler: r, Hub: hub, Auth: a, Notify: notifier, Platform: plat, Billing: bill, EInvoice: einv, Stored: stor, Market: mkt}
}

func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "ms", time.Since(start).Milliseconds(), "rid", middleware.GetReqID(r.Context()))
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func cors(origins []string) func(http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, o := range origins {
		allowed[o] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if o := r.Header.Get("Origin"); o != "" && allowed[o] {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func branchFromQuery(r *http.Request) uuid.UUID {
	u, _ := uuid.Parse(r.URL.Query().Get("branch_id"))
	return u
}
