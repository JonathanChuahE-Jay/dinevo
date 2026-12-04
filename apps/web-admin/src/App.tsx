import { useEffect, useState, type ComponentType } from "react";
import { Icon, LoginScreen, SessionProvider, TopBar, createApi, useSession } from "@ros/ui";
import { MerchantsPage } from "./pages/MerchantsPage";
import { BillingPage } from "./pages/BillingPage";
import { ReconciliationPage } from "./pages/ReconciliationPage";
import { RewardsPage } from "./pages/RewardsPage";
import { VendorsPage } from "./pages/VendorsPage";
import { ModerationPage } from "./pages/ModerationPage";
import { HealthPage } from "./pages/HealthPage";
import { AuditPage } from "./pages/AuditPage";
import { PlansPage } from "./pages/PlansPage";

const api = createApi("ros.admin.tokens");

const SECTIONS = [
  { id: "merchants", label: "Merchants", Page: MerchantsPage },
  { id: "billing", label: "Billing & settlements", Page: BillingPage },
  { id: "reconciliation", label: "Reconciliation", Page: ReconciliationPage },
  { id: "rewards", label: "Rewards", Page: RewardsPage },
  { id: "vendors", label: "Vendors", Page: VendorsPage },
  { id: "moderation", label: "Moderation & support", Page: ModerationPage },
  { id: "health", label: "System health", Page: HealthPage },
  { id: "audit", label: "Audit", Page: AuditPage },
  { id: "plans", label: "Plans", Page: PlansPage },
] as const satisfies readonly { id: string; label: string; Page: ComponentType }[];

const SECTION_ICONS: Record<string, string> = { merchants: "store", billing: "credit-card", reconciliation: "receipt", rewards: "gift", vendors: "shopping-bag", moderation: "shield-alert", health: "chart", audit: "clipboard", plans: "book-open" };

type SectionId = (typeof SECTIONS)[number]["id"];
const fromHash = (): SectionId => SECTIONS.find((s) => s.id === location.hash.slice(1))?.id ?? "merchants";

export function App() {
  return (
    <SessionProvider api={api} login={<LoginScreen api={api} title="Super Admin" onDone={() => location.reload()} />}>
      <Admin />
    </SessionProvider>
  );
}

function Admin() {
  const { me } = useSession();
  const [section, setSection] = useState<SectionId>(fromHash);
  const [menuOpen, setMenuOpen] = useState(false);
  useEffect(() => {
    const on = () => setSection(fromHash());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  if (!me?.user.platform_admin) return <div className="center"><div className="card"><TopBar title="Super Admin" /><p>This area is for platform staff only.</p></div></div>;

  const current = SECTIONS.find((s) => s.id === section) ?? SECTIONS[0];
  const Page = current.Page;
  const go = (id: SectionId) => { location.hash = id; setSection(id); setMenuOpen(false); };
  return (
    <div className="admin-shell">
      <a className="workspace-skip" href="#admin-content" onClick={(e) => { e.preventDefault(); document.getElementById("admin-content")?.focus(); }}>Skip to content</a>
      <nav id="admin-navigation" className={`admin-side ${menuOpen ? "open" : ""}`} aria-label="Sections">
        <div className="brand">Super Admin</div>
        {SECTIONS.map((s) => (
          <button key={s.id} className={`nav ${s.id === section ? "active" : ""}`} aria-current={s.id === section ? "page" : undefined} onClick={() => go(s.id)}><Icon name={SECTION_ICONS[s.id]} size={18} /><span>{s.label}</span></button>
        ))}
      </nav>
      <div className="admin-main">
        <TopBar title={current.label}>
          <button className="admin-menu-btn" onClick={() => setMenuOpen((o) => !o)} aria-label="Toggle menu" aria-controls="admin-navigation" aria-expanded={menuOpen}><Icon name={menuOpen ? "x" : "menu"} size={18} /> Menu</button>
        </TopBar>
        <main id="admin-content" tabIndex={-1} className="admin-content"><Page /></main>
      </div>
    </div>
  );
}
