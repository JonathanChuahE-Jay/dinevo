import { Icon } from "@ros/ui";
import { useState, type FormEvent, type ReactNode } from "react";
import { formatMoney } from "@ros/api-client";
import { getQ, retryAnon, api } from "../lib/api";
import { useAuth } from "../lib/auth";
import { errorMessage } from "../lib/errors";
import { useAction, useQuery } from "../lib/hooks";
import { useProfile } from "../lib/useProfile";
import { dishDietTags, hasAllergies } from "../lib/profile";
import { allergenLabel, isBlocking, normalizeVerdict } from "../lib/allergens";
import { distanceLabel, formatDate, openingHoursRows, priceLabel } from "../lib/format";
import { navigate, useBack } from "../lib/useRoute";
import type { AssistantReply, DishExplain, DishView, MenuResponse, RestaurantDetail, Review } from "../lib/types";
import type { RestaurantSection } from "../lib/router";
import { Badge, SponsoredLabel, VerdictBadge } from "../components/Badge";
import { Sheet } from "../components/Sheet";
import { useToast } from "../components/Toast";
import { BackBar, Disclaimer, Empty, ErrorState, Loading, Notice, QueryState, Section, Stars } from "../components/ui";
import { BookTable, JoinQueue } from "./Booking";
import { GiftCardBuy, PlansList } from "./Wallet";
import { CateringForm } from "./Catering";
import { MessageRestaurant } from "./Messages";

export function useRestaurant(id: string) {
  return useQuery<RestaurantDetail>(() => retryAnon(() => api.get(`/public/restaurants/${id}`)), [id]);
}

/** Wrapper for the sub-pages under a restaurant (#/restaurant/<id>/book etc.). */
export function RestaurantSectionScreen({ id, section }: { id: string; section: Exclude<RestaurantSection, ""> }) {
  const back = useBack({ name: "restaurant", id, section: "" });
  const q = useRestaurant(id);
  const titles: Record<string, string> = { book: "Book a table", queue: "Join the queue", gift: "Gift card", plans: "Subscriptions", catering: "Catering & events", message: "Message the restaurant" };
  const r = q.data?.restaurant;
  let body: ReactNode = null;
  if (r) {
    switch (section) {
      case "book": body = <BookTable branchId={id} restaurantName={r.name} bookingsEnabled={r.bookings_enabled} />; break;
      case "queue": body = <JoinQueue branchId={id} restaurantName={r.name} />; break;
      case "gift": body = <GiftCardBuy branchId={id} restaurantName={r.name} />; break;
      case "plans": body = <PlansList branchId={id} restaurantName={r.name} />; break;
      case "catering": body = <CateringForm branchId={id} restaurantName={r.name} />; break;
      case "message": body = <MessageRestaurant merchantId={r.merchant_id} branchId={id} restaurantName={r.name} />; break;
    }
  }
  return (
    <div className="grid">
      <BackBar title={titles[section]} onBack={back} />
      {r && <p className="muted">{r.name}{r.branch_name ? ` · ${r.branch_name}` : ""}</p>}
      <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
      {body}
    </div>
  );
}

export function RestaurantScreen({ id }: { id: string }) {
  const back = useBack({ name: "discover" });
  const q = useRestaurant(id);
  const { user, guard } = useAuth();
  const toast = useToast();
  const fav = useQuery<{ merchant_id: string }[]>(() => api.get("/customer/favourites"), [id], { auth: true });
  const { busy, run } = useAction();
  const r = q.data?.restaurant;
  const isFav = !!r && !!fav.data?.some((f) => f.merchant_id === r.merchant_id);

  async function toggleFav() {
    if (!r) return;
    await run(async () => {
      await guard(() => (isFav ? api.del(`/customer/favourites/${r.merchant_id}`) : api.put(`/customer/favourites/${r.merchant_id}`)));
      await fav.reload();
      toast.show(isFav ? "Removed from favourites" : "Added to favourites");
    });
  }
  const go = (section: RestaurantSection) => navigate({ name: "restaurant", id, section });

  if (q.loading) return <div className="grid"><BackBar title="Restaurant" onBack={back} /><Loading /></div>;
  if (q.error || !r) return <div className="grid"><BackBar title="Restaurant" onBack={back} /><ErrorState message={q.error ?? "Restaurant not found"} onRetry={q.reload} /></div>;
  const hours = openingHoursRows(q.data?.opening_hours);

  return (
    <div className="grid">
      <BackBar title={r.name} onBack={back}>
        <button onClick={toggleFav} disabled={busy} aria-pressed={isFav} aria-label={isFav ? "Remove from favourites" : "Add to favourites"} className={`fav ${isFav ? "on" : ""}`}><Icon name="heart" size={18} />{isFav ? "Saved" : "Save"}</button>
      </BackBar>
      <div className="card grid">
        <div className="row gap wrap">
          {r.sponsored && <SponsoredLabel />}
          {(r.halal_status === "certified" || r.halal_status === "muslim_owned") && <Badge tone="green">Halal{r.halal_status === "certified" ? " certified" : ""}</Badge>}
          {r.price_level > 0 && <span>{priceLabel(r.price_level)}</span>}
          {r.distance_km !== undefined && <span className="muted small">{distanceLabel(r.distance_km)}</span>}
        </div>
        <div className="row gap small">
          {r.review_count > 0 ? <><Stars value={r.rating} /><strong>{r.rating.toFixed(1)}</strong><span className="muted">({r.review_count} reviews)</span></> : <span className="muted">No reviews yet</span>}
        </div>
        {r.description && <p>{r.description}</p>}
        <div className="muted small">{[r.branch_name, r.address].filter(Boolean).join(" · ")}</div>
        {r.cuisines?.length > 0 && <div className="muted small">{r.cuisines.join(" · ")}</div>}
      </div>

      <nav className="actions" aria-label="Restaurant actions">
        {r.bookings_enabled && <button className="primary" onClick={() => go("book")}><Icon name="calendar" size={18} /> Book a table</button>}
        <button onClick={() => go("queue")}><Icon name="users" size={18} /> Join queue</button>
        <button onClick={() => go("gift")}><Icon name="gift" size={18} /> Gift card</button>
        <button onClick={() => go("plans")}><Icon name="repeat" size={18} /> Subscriptions</button>
        <button onClick={() => go("catering")}><Icon name="utensils" size={18} /> Catering</button>
        <button onClick={() => (user ? go("message") : void guard(async () => {}).then(() => go("message")).catch(() => {}))}><Icon name="message" size={18} /> Message</button>
      </nav>

      {hours.length > 0 && (
        <Section title="Opening hours">
          <table className="hours"><tbody>{hours.map((h) => <tr key={h.day}><th scope="row">{h.day}</th><td>{h.text}</td></tr>)}</tbody></table>
        </Section>
      )}

      <MenuSection branchId={id} />
      <Assistant branchId={id} />
      <Reviews branchId={id} />
    </div>
  );
}

function DishRowView({ d, showVerdict, onOpen }: { d: DishView; showVerdict: boolean; onOpen: () => void }) {
  const v = normalizeVerdict(d.allergen?.verdict);
  return (
    <li className={`dish ${showVerdict && isBlocking(v) ? "dim" : ""}`}>
      <div className="row gap">
        <button className="link dish-name" onClick={onOpen}>{d.name}</button>
        <span className="spacer" />
        <span className="bold">{formatMoney(d.price_cents)}</span>
      </div>
      {d.description && <div className="muted small">{d.description}</div>}
      {d.dietary?.length > 0 && <div className="row gap wrap">{d.dietary.map((t) => <Badge key={t}>{t}</Badge>)}</div>}
      {showVerdict && <VerdictBadge verdict={v} matched={d.allergen?.matched} />}
    </li>
  );
}

function MenuSection({ branchId }: { branchId: string }) {
  const [profile] = useProfile();
  const [hideBlocked, setHideBlocked] = useState(false);
  const [open, setOpen] = useState<DishView | null>(null);
  const avoid = profile.allergens.join(",");
  const diet = dishDietTags(profile).join(",");
  const menu = useQuery<MenuResponse>(() => retryAnon(() => getQ(`/public/restaurants/${branchId}/menu`, { avoid, diet })), [branchId, avoid, diet]);
  const check = hasAllergies(profile);
  const dishes = (menu.data?.dishes ?? []).filter((d) => !(check && hideBlocked && isBlocking(d.allergen?.verdict)));
  return (
    <Section title="Menu">
      {check
        ? <Notice kind="info">Checking against your allergies: <strong>{profile.allergens.map(allergenLabel).join(", ")}</strong>. <a href="#/profile">Edit</a></Notice>
        : <Notice kind="info">Add your allergies in your <a href="#/profile">allergy &amp; diet profile</a> to see allergen info on every dish.</Notice>}
      {check && <label className="check"><input type="checkbox" checked={hideBlocked} onChange={(e) => setHideBlocked(e.target.checked)} /> Hide dishes that contain or may contain my allergens</label>}
      <QueryState loading={menu.loading} error={menu.error} onRetry={menu.reload} label="Loading menu…" />
      {!menu.loading && !menu.error && menu.data && (dishes.length === 0 ? <Empty title="No dishes to show">{diet ? "No dishes match your diet tags." : "This menu is empty."}</Empty>
        : <ul className="list dishes" aria-label="Menu">{dishes.map((d) => <DishRowView key={d.id} d={d} showVerdict={check} onOpen={() => setOpen(d)} />)}</ul>)}
      {menu.data && <Disclaimer text={menu.data.disclaimer} />}
      {open && <DishSheet dish={open} avoid={avoid} onClose={() => setOpen(null)} />}
    </Section>
  );
}

function DishSheet({ dish, avoid, onClose }: { dish: DishView; avoid: string; onClose: () => void }) {
  const q = useQuery<DishExplain>(() => retryAnon(() => getQ(`/public/dishes/${dish.id}/explain`, { avoid })), [dish.id, avoid]);
  const d = q.data;
  return (
    <Sheet title={dish.name} onClose={onClose}>
      <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
      {d && (
        <div className="grid">
          <div className="bold">{formatMoney(dish.price_cents)}</div>
          {d.description && <p>{d.description}</p>}
          {d.translation?.description && <p className="muted">{d.translation.name ? `${d.translation.name} — ` : ""}{d.translation.description}</p>}
          {d.ingredients && <p className="small"><strong>Ingredients:</strong> {d.ingredients}</p>}
          {avoid && <VerdictBadge verdict={d.allergen?.verdict} matched={d.allergen?.matched} block />}
          {avoid && d.allergen?.message && <p className="small">{d.allergen.message}</p>}
          {d.allergen_status === "declared" || d.allergen_status === "not_declared"
            ? <>
              <p className="small"><strong>Restaurant declares:</strong> {d.allergens?.length ? d.allergens.map(allergenLabel).join(", ") : "no allergens"}</p>
              {d.cross_contact?.length > 0 && <p className="small"><strong>Cross-contact risk:</strong> {d.cross_contact.map(allergenLabel).join(", ")}</p>}
            </>
            : <p className="small"><span className="verdict amber"><Icon name="circle-help" size={15} /> Not confirmed by restaurant — ask staff</span></p>}
          <Disclaimer />
        </div>
      )}
    </Sheet>
  );
}

interface Turn { q: string; a?: AssistantReply; err?: string }

function Assistant({ branchId }: { branchId: string }) {
  const [profile] = useProfile();
  const [text, setText] = useState("");
  const [turns, setTurns] = useState<Turn[]>([]);
  const { busy, run } = useAction();
  const check = hasAllergies(profile);

  async function ask(e: FormEvent) {
    e.preventDefault();
    const question = text.trim();
    if (!question || busy) return;
    setText("");
    const idx = turns.length;
    setTurns((t) => [...t, { q: question }]);
    await run(async () => {
      try {
        const a = await retryAnon(() => api.post<AssistantReply>(`/public/restaurants/${branchId}/assistant`, {
          question, avoid_allergens: profile.allergens, diet: dishDietTags(profile),
        }));
        setTurns((t) => t.map((x, i) => (i === idx ? { ...x, a } : x)));
      } catch (e) {
        setTurns((t) => t.map((x, i) => (i === idx ? { ...x, err: errorMessage(e) } : x)));
      }
    });
  }

  return (
    <Section title="Ask the menu assistant">
      <p className="muted small">Ask about dishes, diets or budget. Answers use the restaurant's confirmed menu data{check ? " and your allergy profile" : ""}.</p>
      <div className="chat" aria-live="polite">
        {turns.map((t, i) => (
          <div key={i} className="grid">
            <div className="bubble me">{t.q}</div>
            {!t.a && !t.err && <div className="bubble them muted">Thinking…</div>}
            {t.err && <div className="bubble them err-text" role="alert">{t.err}</div>}
            {t.a && (
              <div className="bubble them grid">
                <div>{t.a.answer}</div>
                {t.a.dishes?.length > 0 && <ul className="list">{t.a.dishes.map((d) => (
                  <li key={d.id}><div className="row gap"><strong>{d.name}</strong><span className="spacer" />{formatMoney(d.price_cents)}</div>
                    {check && <VerdictBadge verdict={d.allergen?.verdict} matched={d.allergen?.matched} />}</li>
                ))}</ul>}
                <Disclaimer text={t.a.disclaimer} />
              </div>
            )}
          </div>
        ))}
      </div>
      <form className="search" onSubmit={ask}>
        <input value={text} onChange={(e) => setText(e.target.value)} placeholder="e.g. What vegetarian dishes under RM20?" aria-label="Question for the menu assistant" maxLength={500} />
        <button className="primary" disabled={busy || !text.trim()}>Ask</button>
      </form>
    </Section>
  );
}

function Reviews({ branchId }: { branchId: string }) {
  const q = useQuery<Review[]>(() => retryAnon(() => api.get(`/public/restaurants/${branchId}/reviews`)), [branchId]);
  return (
    <Section title="Reviews">
      <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
      {q.data && (q.data.length === 0 ? <Empty title="No reviews yet">Reviews come from verified completed orders.</Empty>
        : <ul className="list">{q.data.map((r) => (
          <li key={r.id} className="card">
            <div className="row gap"><Stars value={r.rating} /><strong>{r.author}</strong><span className="spacer" /><span className="muted small">{formatDate(r.created_at)}</span></div>
            {r.body && <p>{r.body}</p>}
            {r.reply && <div className="reply"><strong>Restaurant replied:</strong> {r.reply}</div>}
          </li>))}</ul>)}
    </Section>
  );
}
