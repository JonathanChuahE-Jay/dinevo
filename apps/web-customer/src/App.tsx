import { AuthProvider } from "./lib/auth";
import { ToastProvider } from "./components/Toast";
import { useOnline } from "./lib/hooks";
import { navigate, useRoute } from "./lib/useRoute";
import { tabOf, type TabId } from "./lib/router";
import { DiscoverScreen } from "./screens/Discover";
import { RestaurantScreen, RestaurantSectionScreen } from "./screens/Restaurant";
import { ForYouScreen, GroupScreen } from "./screens/ForYou";
import { ProfileScreen } from "./screens/Profile";
import { QueueScreen, ReservationScreen, ReservationsScreen } from "./screens/Booking";
import { WalletScreen } from "./screens/Wallet";
import { MessagesScreen } from "./screens/Messages";
import { MyEventsScreen } from "./screens/Catering";
import { JobsScreen, MeScreen, OrdersScreen, PrivacyScreen, ReviewScreen } from "./screens/Account";

import { Icon } from "@ros/ui";

const TABS: { id: TabId; label: string; icon: string; go: () => void }[] = [
  { id: "discover", label: "Discover", icon: "search", go: () => navigate({ name: "discover" }) },
  { id: "foryou", label: "For you", icon: "sparkles", go: () => navigate({ name: "foryou" }) },
  { id: "book", label: "Book", icon: "calendar", go: () => navigate({ name: "reservations" }) },
  { id: "wallet", label: "Wallet", icon: "wallet", go: () => navigate({ name: "wallet", tab: "rewards" }) },
  { id: "me", label: "Me", icon: "user", go: () => navigate({ name: "me" }) },
];

function Screen() {
  const r = useRoute();
  switch (r.name) {
    case "discover": return <DiscoverScreen initialQ={r.q} />;
    case "restaurant": return r.section ? <RestaurantSectionScreen id={r.id} section={r.section} /> : <RestaurantScreen id={r.id} />;
    case "foryou": return <ForYouScreen />;
    case "group": return <GroupScreen code={r.code} />;
    case "reservations": return <ReservationsScreen />;
    case "reservation": return <ReservationScreen token={r.token} />;
    case "queue": return <QueueScreen token={r.token} />;
    case "wallet": return <WalletScreen tab={r.tab} />;
    case "messages": return <MessagesScreen id={r.id} />;
    case "orders": return <OrdersScreen />;
    case "review": return <ReviewScreen orderId={r.orderId} />;
    case "privacy": return <PrivacyScreen />;
    case "profile": return <ProfileScreen />;
    case "catering": return <MyEventsScreen />;
    case "jobs": return <JobsScreen />;
    case "me": return <MeScreen />;
    default: return <DiscoverScreen />;
  }
}

export function App() {
  const online = useOnline();
  const route = useRoute();
  const tab = tabOf(route);
  return (
    <ToastProvider>
      <AuthProvider>
        <div className="shell">
          {!online && <div className="banner warn" role="status">You're offline. Some things won't load until you reconnect.</div>}
          <main className="content"><Screen /></main>
          <nav className="tabbar" aria-label="Main">
            {TABS.map((t) => <button key={t.id} className={tab === t.id ? "on" : ""} aria-current={tab === t.id ? "page" : undefined} onClick={t.go}><Icon name={t.icon} size={21} /><span>{t.label}</span></button>)}
          </nav>
        </div>
      </AuthProvider>
    </ToastProvider>
  );
}
