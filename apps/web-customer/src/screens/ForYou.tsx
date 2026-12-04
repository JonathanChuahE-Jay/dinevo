import { Icon } from "@ros/ui";
import { useState } from "react";
import { formatMoney } from "@ros/api-client";
import { api } from "../lib/api";
import { useAuth } from "../lib/auth";
import { useAction } from "../lib/hooks";
import { useProfile } from "../lib/useProfile";
import { dishDietTags, hasAllergies, wantsHalal } from "../lib/profile";
import { distanceLabel, parseMoneyInput } from "../lib/format";
import { navigate } from "../lib/useRoute";
import type { GroupMatch, Recommendation } from "../lib/types";
import { Badge, VerdictBadge } from "../components/Badge";
import { CopyButton, Disclaimer, Empty, Field, Notice, Section } from "../components/ui";

interface Geo { lat: number; lng: number }

export function ForYouScreen() {
  const [profile] = useProfile();
  const { guard } = useAuth();
  const [budget, setBudget] = useState("");
  const [radius, setRadius] = useState(0);
  const [geo, setGeo] = useState<Geo | null>(null);
  const [geoErr, setGeoErr] = useState<string | null>(null);
  const [recs, setRecs] = useState<Recommendation[] | null>(null);
  const [disclaimer, setDisclaimer] = useState<string>("");
  const { busy, error, run } = useAction();

  function locate() {
    setGeoErr(null);
    if (!navigator.geolocation) { setGeoErr("Location is not available on this device."); return; }
    navigator.geolocation.getCurrentPosition(
      (p) => { setGeo({ lat: p.coords.latitude, lng: p.coords.longitude }); if (!radius) setRadius(10); },
      () => setGeoErr("Could not get your location."), { timeout: 10000, maximumAge: 300000 });
  }

  async function load() {
    const max = budget.trim() ? parseMoneyInput(budget) : 0;
    if (max === null) { setGeoErr("Enter the budget as an amount like 25 or 25.50."); return; }
    setGeoErr(null);
    await run(async () => {
      const r = await guard(() => api.post<{ recommendations: Recommendation[]; disclaimer: string }>("/customer/recommendations", {
        avoid_allergens: profile.allergens, diet: dishDietTags(profile), max_price_cents: max, cuisines: [],
        lat: geo?.lat ?? null, lng: geo?.lng ?? null, radius_km: geo ? radius : 0, halal: wantsHalal(profile), limit: 20,
      }));
      setRecs(r.recommendations ?? []); setDisclaimer(r.disclaimer);
    });
  }

  return (
    <div className="grid">
      <h1>For you</h1>
      <p className="muted">Dish suggestions based on your allergy &amp; diet profile, budget and location.</p>
      <div className="card grid">
        <div className="row gap wrap small">
          <span>Allergies: <strong>{profile.allergens.length || "none"}</strong></span><span>Diet: <strong>{profile.diet.join(", ") || "any"}</strong></span>
          <a href="#/profile">Edit profile</a>
        </div>
        <div className="grid two">
          <Field label="Max price per dish (RM)"><input inputMode="decimal" value={budget} onChange={(e) => setBudget(e.target.value)} placeholder="No limit" /></Field>
          <Field label="Distance">
            <select value={radius} disabled={!geo} onChange={(e) => setRadius(Number(e.target.value))}>
              <option value={0}>Any</option>{[1, 3, 5, 10, 20].map((k) => <option key={k} value={k}>Within {k} km</option>)}
            </select>
          </Field>
        </div>
        <div className="row gap wrap">
          <button type="button" onClick={locate}><Icon name="map-pin" size={17} />{geo ? "Location set" : "Use my location"}</button>
          <span className="spacer" />
          <button className="primary" onClick={load} disabled={busy}>{busy ? "Finding…" : recs ? "Refresh" : "Get recommendations"}</button>
        </div>
        {geoErr && <p className="err-text" role="alert">{geoErr}</p>}
        {error && <Notice kind="error">{error}</Notice>}
      </div>

      {recs && (recs.length === 0
        ? <Empty title="No recommendations yet">{hasAllergies(profile) ? "With your allergies we only suggest dishes whose allergens the restaurant has confirmed. Try widening your filters." : "Try widening your filters."}</Empty>
        : <ul className="list" aria-label="Recommendations">
          {recs.map((r, i) => (
            <li key={`${r.branch_id}-${r.dish}-${i}`} className="card grid">
              <a className="row gap" href={`#/restaurant/${r.branch_id}`}>
                <span><strong>{r.dish}</strong><br /><span className="muted small">{r.restaurant}{r.distance_km !== undefined ? ` · ${distanceLabel(r.distance_km)}` : ""}</span></span>
                <span className="spacer" /><span className="bold">{formatMoney(r.price_cents)}</span>
              </a>
              {r.reasons?.length > 0 && <ul className="chips" aria-label="Why recommended">{r.reasons.map((x) => <li key={x}><Badge tone="blue">{x}</Badge></li>)}</ul>}
              {hasAllergies(profile) && <VerdictBadge verdict={r.allergen?.verdict} matched={r.allergen?.matched} />}
            </li>
          ))}
        </ul>)}
      {recs && <Disclaimer text={disclaimer} />}

      <Section title="Eating with friends?">
        <p className="muted small">Find restaurants where everyone in your group has something to eat.</p>
        <button onClick={() => navigate({ name: "group" })}><Icon name="users" size={18} /> Group meal</button>
      </Section>
    </div>
  );
}

export function GroupScreen({ code: initial }: { code?: string }) {
  const [profile] = useProfile();
  const { guard } = useAuth();
  const [code, setCode] = useState((initial ?? "").toUpperCase());
  const [joinCode, setJoinCode] = useState("");
  const [budget, setBudget] = useState("");
  const [result, setResult] = useState<{ members: number; restaurants: GroupMatch[] } | null>(null);
  const create = useAction(), join = useAction(), load = useAction();

  const prefs = () => {
    const max = budget.trim() ? parseMoneyInput(budget) : 0;
    if (max === null) throw new Error("Enter the budget as an amount like 25 or 25.50.");
    return { avoid_allergens: profile.allergens, diet: dishDietTags(profile), max_price_cents: max };
  };
  async function matches(c: string) {
    await load.run(async () => {
      setResult(await guard(() => api.get(`/customer/groups/${encodeURIComponent(c)}/matches`)));
    });
  }
  async function doCreate() {
    await create.run(async () => {
      const p = prefs();
      const r = await guard(() => api.post<{ code: string }>("/customer/groups", p));
      setCode(r.code); navigate({ name: "group", code: r.code }, { replace: true });
      await matches(r.code);
    });
  }
  async function doJoin() {
    const c = joinCode.trim().toUpperCase();
    if (!c) return;
    await join.run(async () => {
      const p = prefs();
      await guard(() => api.post(`/customer/groups/${encodeURIComponent(c)}/join`, p));
      setCode(c); navigate({ name: "group", code: c }, { replace: true });
      await matches(c);
    });
  }
  const shareText = code ? `Join my group meal on Restaurant OS with code ${code}: ${location.origin}/#/group/${code}` : "";

  return (
    <div className="grid">
      <h1>Group meal</h1>
      <p className="muted">Everyone adds their allergies, diet and budget. We only compare what restaurants have <em>confirmed</em>; other members only see counts, never names.</p>
      <div className="card grid">
        <div className="small">Your profile will be used: <strong>{profile.allergens.length}</strong> allergies, diet: <strong>{profile.diet.join(", ") || "any"}</strong>. <a href="#/profile">Edit</a></div>
        <Field label="Max price per dish (RM, optional)"><input inputMode="decimal" value={budget} onChange={(e) => setBudget(e.target.value)} /></Field>
        <button className="primary" onClick={doCreate} disabled={create.busy}>{create.busy ? "Creating…" : "Start a new group"}</button>
        {create.error && <Notice kind="error">{create.error}</Notice>}
        <div className="row gap">
          <input value={joinCode} onChange={(e) => setJoinCode(e.target.value.toUpperCase())} placeholder="Have a code? Enter it" aria-label="Group code" autoCapitalize="characters" />
          <button onClick={doJoin} disabled={join.busy || !joinCode.trim()}>{join.busy ? "Joining…" : "Join"}</button>
        </div>
        {join.error && <Notice kind="error">{join.error}</Notice>}
      </div>

      {code && (
        <div className="card grid">
          <div className="small muted">Group code — share it with friends</div>
          <div className="bigcode" aria-label={`Group code ${code}`}>{code}</div>
          <div className="row gap"><CopyButton text={code} label="Copy code" /><CopyButton text={shareText} label="Copy invite" />
            <span className="spacer" /><button onClick={() => matches(code)} disabled={load.busy}>{load.busy ? "Refreshing…" : "Refresh matches"}</button></div>
        </div>
      )}
      {load.error && <Notice kind="error">{load.error}</Notice>}
      {result && (
        <Section title={`Matches for ${result.members} member${result.members === 1 ? "" : "s"}`}>
          {result.restaurants.length === 0 ? <Empty title="No restaurants match yet">Wait for more members to join, or relax the budget.</Empty>
            : <ul className="list">{result.restaurants.map((m) => (
              <li key={m.branch_id} className="card grid">
                <a href={`#/restaurant/${m.branch_id}`}><strong>{m.restaurant}</strong></a>
                {m.everyone_covered ? <Badge tone="green">Everyone has options</Badge> : <Badge tone="orange">Not everyone covered</Badge>}
                <div className="small muted">Options per member: {m.per_member_options.join(" · ")}</div>
                {m.dishes?.length > 0 && <div className="small">Dishes: {m.dishes.join(", ")}</div>}
              </li>))}</ul>}
          <Disclaimer />
        </Section>
      )}
    </div>
  );
}
