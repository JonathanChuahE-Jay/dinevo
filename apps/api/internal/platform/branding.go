package platform

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// White-label: large customers get their own branding (name, colour, logo, support email) and can hide the
// platform brand. The product, data model and features are identical to the shared platform; a "dedicated"
// deployment is the same code on a separate database/stack (deployment_mode is a recorded property so billing,
// support and routing know which one a customer is on).

var colourRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type Branding struct {
	AppName           string `json:"app_name"`
	PrimaryColour     string `json:"primary_colour"`
	LogoURL           string `json:"logo_url"`
	SupportEmail      string `json:"support_email"`
	HidePlatformBrand bool   `json:"hide_platform_brand"`
	DeploymentMode    string `json:"deployment_mode,omitempty"`
}

func (m *Module) brandingRoutes(rt web.Rt) {
	rt.Tenant("GET", "/branding", auth.PermMerchantManage, 200, m.getBranding)
	rt.Tenant("PUT", "/branding", auth.PermMerchantManage, 200, m.putBranding)
	rt.Public("GET", "/public/branding/{slug}", 200, m.publicBranding)
	rt.Admin("POST", "/admin/merchants/{id}/deployment", 200, m.adminDeployment)
}

func (m *Module) getBranding(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	b := Branding{PrimaryColour: "#2563eb"}
	err := tx.QueryRow(r.Context(), `SELECT coalesce(b.app_name,''),coalesce(b.primary_colour,'#2563eb'),coalesce(b.logo_url,''),coalesce(b.support_email,''),coalesce(b.hide_platform_brand,false),m.deployment_mode
		FROM merchants m LEFT JOIN branding b ON b.merchant_id=m.id WHERE m.id=$1`, id.MerchantID).Scan(&b.AppName, &b.PrimaryColour, &b.LogoURL, &b.SupportEmail, &b.HidePlatformBrand, &b.DeploymentMode)
	return b, err
}

func (m *Module) putBranding(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Branding
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if !colourRe.MatchString(in.PrimaryColour) || len(in.AppName) > 60 || len(in.LogoURL) > 500 || (in.LogoURL != "" && !strings.HasPrefix(in.LogoURL, "https://")) || len(in.SupportEmail) > 120 {
		return nil, httpx.BadRequest("colour must be #RRGGBB; logo must be an https URL")
	}
	// Hiding the platform brand is a white-label privilege granted by the platform, not self-service.
	var mode string
	if err := tx.QueryRow(r.Context(), `SELECT deployment_mode FROM merchants WHERE id=$1`, id.MerchantID).Scan(&mode); err != nil {
		return nil, err
	}
	if in.HidePlatformBrand && mode != "white_label" {
		return nil, httpx.Err(402, "white_label_required", "hiding the platform brand needs a white-label agreement")
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO branding(merchant_id,app_name,primary_colour,logo_url,support_email,hide_platform_brand) VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT (merchant_id) DO UPDATE SET app_name=$2,primary_colour=$3,logo_url=$4,support_email=$5,hide_platform_brand=$6`, id.MerchantID, in.AppName, in.PrimaryColour, in.LogoURL, in.SupportEmail, in.HidePlatformBrand)
	if err != nil {
		return nil, err
	}
	in.DeploymentMode = mode
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "branding.update", EntityType: "merchant", EntityID: id.MerchantID.String(), After: in})
}

// publicBranding lets customer apps theme themselves for one restaurant (by its short code).
func (m *Module) publicBranding(r *http.Request, ptx pgx.Tx) (any, error) {
	var merchant uuid.UUID
	var name string
	if err := ptx.QueryRow(r.Context(), `SELECT id,name FROM merchants WHERE slug=$1 AND status='active'`, web.Param(r, "slug")).Scan(&merchant, &name); err != nil {
		return nil, httpx.NotFound("restaurant")
	}
	var out Branding
	err := m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		out.PrimaryColour = "#2563eb"
		err := tx.QueryRow(r.Context(), `SELECT app_name,primary_colour,logo_url,support_email,hide_platform_brand FROM branding WHERE merchant_id=$1`, merchant).Scan(&out.AppName, &out.PrimaryColour, &out.LogoURL, &out.SupportEmail, &out.HidePlatformBrand)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		return nil
	})
	if out.AppName == "" {
		out.AppName = name
	}
	return out, err
}

func (m *Module) adminDeployment(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	mid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Mode != "shared" && in.Mode != "dedicated" && in.Mode != "white_label" {
		return nil, httpx.BadRequest("mode must be shared, dedicated or white_label")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE merchants SET deployment_mode=$2 WHERE id=$1`, mid, in.Mode)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("merchant")
	}
	if in.Mode != "white_label" { // brand can only be hidden under a white-label agreement
		_, _ = tx.Exec(r.Context(), `UPDATE branding SET hide_platform_brand=false WHERE merchant_id=$1`, mid)
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.deployment", EntityType: "merchant", EntityID: mid.String(), After: in})
}
