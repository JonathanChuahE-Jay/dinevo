import { useEffect, useState, type ReactElement } from "react";
import { Icon, LoginScreen, SessionProvider, TopBar, createApi, useSession } from "@ros/ui";
import { Setup } from "./pages/Setup";
import { MenuPage } from "./pages/Menu";
import { StaffPage } from "./pages/Staff";
import { StockPage } from "./pages/Stock";
import { ReportsPage } from "./pages/Reports";
import { AuditPage } from "./pages/Audit";
import { CampaignsPage, InboxPage, LoyaltyPage, ProfilePage } from "./pages/customers/Marketing";
import { BookingsPage } from "./pages/bookings/Bookings";
import { InsightsPage } from "./pages/insights/Insights";
import { WebsitePage } from "./pages/website/Website";
import { CateringPage, GiftCardsPage, JobsPage, ProcurementPage, SubscriptionsPage, SurplusPage } from "./pages/sell/Sell";
import { BillingPage, EInvoicePage, IntegrationsPage } from "./pages/billing/Billing";

const api = createApi("ros.merchant.tokens");

export function App() {
  return (
    <SessionProvider api={api} login={<LoginScreen api={api} title="Merchant Portal" signup onDone={() => location.reload()} />}>
      <Portal />
    </SessionProvider>
  );
}

type Page = { id: string; label: string; perm: string | string[]; el: () => ReactElement };
const PAGE_ICONS: Record<string, string> = {
  setup: "store", menu: "utensils", staff: "users", stock: "package", reports: "chart",
  profile: "store", loyalty: "heart", campaigns: "bell", inbox: "message",
  bookings: "calendar", insights: "chart", website: "globe", gift: "gift", subs: "repeat",
  surplus: "leaf", catering: "utensils", jobs: "users", buy: "shopping-bag", billing: "credit-card",
  einvoice: "receipt", integrations: "settings", audit: "shield-alert",
};
const GROUPS: { title: string; pages: Page[] }[] = [
  { title: "Restaurant", pages: [
    { id: "setup", label: "Branches & tax", perm: "branch.manage", el: () => <Setup /> },
    { id: "menu", label: "Menu", perm: "menu.manage", el: () => <MenuPage /> },
    { id: "staff", label: "Staff", perm: "staff.manage", el: () => <StaffPage /> },
    { id: "stock", label: "Inventory", perm: "inventory.manage", el: () => <StockPage /> },
    { id: "reports", label: "Reports", perm: "reports.view", el: () => <ReportsPage /> },
  ] },
  { title: "Customers & marketing", pages: [
    { id: "profile", label: "Marketplace profile", perm: "merchant.manage", el: () => <ProfilePage /> },
    { id: "loyalty", label: "Loyalty & vouchers", perm: "marketing.manage", el: () => <LoyaltyPage /> },
    { id: "campaigns", label: "Campaigns", perm: "marketing.manage", el: () => <CampaignsPage /> },
    { id: "inbox", label: "Inbox & reviews", perm: ["messaging.use", "reviews.manage"], el: () => <InboxPage /> },
  ] },
  { title: "Bookings", pages: [{ id: "bookings", label: "Bookings & queue", perm: "reservation.manage", el: () => <BookingsPage /> }] },
  { title: "Insights", pages: [{ id: "insights", label: "Insights", perm: "insights.view", el: () => <InsightsPage /> }] },
  { title: "Website", pages: [{ id: "website", label: "Website & domain", perm: "website.manage", el: () => <WebsitePage /> }] },
  { title: "Sell more", pages: [
    { id: "gift", label: "Gift cards", perm: "giftcard.manage", el: () => <GiftCardsPage /> },
    { id: "subs", label: "Subscriptions", perm: "subscription.manage", el: () => <SubscriptionsPage /> },
    { id: "surplus", label: "Surplus food", perm: "surplus.manage", el: () => <SurplusPage /> },
    { id: "catering", label: "Catering & events", perm: "catering.manage", el: () => <CateringPage /> },
    { id: "jobs", label: "Recruitment", perm: "recruitment.manage", el: () => <JobsPage /> },
    { id: "buy", label: "Suppliers & equipment", perm: "procurement.manage", el: () => <ProcurementPage /> },
  ] },
  { title: "Billing & compliance", pages: [
    { id: "billing", label: "Plan & billing", perm: "billing.view", el: () => <BillingPage /> },
    { id: "einvoice", label: "e-Invoice", perm: "einvoice.manage", el: () => <EInvoicePage /> },
    { id: "integrations", label: "Integrations & support", perm: "integrations.manage", el: () => <IntegrationsPage /> },
    { id: "audit", label: "Audit log", perm: "audit.view", el: () => <AuditPage /> },
  ] },
];

function Portal() {
  const { can, me } = useSession();
  const allowed = (p: Page) => (Array.isArray(p.perm) ? p.perm.some((x) => can(x)) : can(p.perm));
  const groups = GROUPS.map((g) => ({ ...g, pages: g.pages.filter(allowed) })).filter((g) => g.pages.length > 0);
  const flat = groups.flatMap((g) => g.pages);
  const fromHash = () => (flat.find((p) => p.id === location.hash.slice(1)) ?? flat[0])?.id ?? "";
  const [page, setPage] = useState<string>(fromHash);
  useEffect(() => { const on = () => setPage(fromHash()); window.addEventListener("hashchange", on); return () => window.removeEventListener("hashchange", on); }); // eslint-disable-line react-hooks/exhaustive-deps
  if (!me?.merchant_id) return <div className="center"><div className="card"><TopBar title="Merchant Portal" /><p>This account is not linked to a restaurant.</p></div></div>;
  if (flat.length === 0) return <div className="center"><div className="card"><TopBar title="Merchant Portal" /><p>Your role has no access to the portal. Use the POS or Kitchen app.</p></div></div>;
  const cur = flat.find((p) => p.id === page) ?? flat[0];
  return (
    <div className="layout">
      <a className="workspace-skip" href="#merchant-content" onClick={(e) => { e.preventDefault(); document.getElementById("merchant-content")?.focus(); }}>Skip to content</a>
      <TopBar title="Merchant Portal" />
      <label className="mobile-section">Workspace
        <select aria-label="Workspace section" value={cur.id} onChange={(e) => { location.hash = e.target.value; setPage(e.target.value); }}>
          {groups.map((g) => <optgroup key={g.title} label={g.title}>{g.pages.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}</optgroup>)}
        </select>
      </label>
      <div className="body">
        <nav className="nav" aria-label="Sections">
          {groups.map((g) => <div key={g.title} className="navgroup"><div className="navtitle">{g.title}</div>{g.pages.map((p) => <button key={p.id} className={cur.id === p.id ? "on" : ""} aria-current={cur.id === p.id ? "page" : undefined} onClick={() => { location.hash = p.id; setPage(p.id); }}><Icon name={PAGE_ICONS[p.id] ?? "dashboard"} size={18} /><span>{p.label}</span></button>)}</div>)}
        </nav>
        <main id="merchant-content" tabIndex={-1} className="page" key={cur.id}>{cur.el()}</main>
      </div>
    </div>
  );
}
