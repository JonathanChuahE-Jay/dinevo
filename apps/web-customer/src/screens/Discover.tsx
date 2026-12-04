import { Icon } from "@ros/ui";
import { useEffect, useState, type FormEvent } from "react";
import { getQ, retryAnon } from "../lib/api";
import { distanceLabel, priceLabel } from "../lib/format";
import { navigate } from "../lib/useRoute";
import { useQuery } from "../lib/hooks";
import { useProfile } from "../lib/useProfile";
import { dishDietTags, hasAllergies, wantsHalal } from "../lib/profile";
import { clientVerdict } from "../lib/allergens";
import type { DishRow, RestaurantSummary } from "../lib/types";
import { Badge, SponsoredLabel, VerdictBadge } from "../components/Badge";
import { Disclaimer, Empty, QueryState, Stars } from "../components/ui";
import { formatMoney } from "@ros/api-client";

const CUISINES = ["malay", "chinese", "indian", "western", "japanese", "korean", "thai", "cafe", "seafood", "vegetarian"];

interface Geo { lat: number; lng: number }

export function RestaurantCard({ r }: { r: RestaurantSummary }) {
  return (
    <li>
      <a className="card rest-card" href={`#/restaurant/${r.branch_id}`}>
        <div className="row gap wrap">
          <strong className="rest-name">{r.name}</strong>
          {r.sponsored && <SponsoredLabel />}
          <span className="spacer" />
          {r.distance_km !== undefined && <span className="muted small">{distanceLabel(r.distance_km)}</span>}
        </div>
        <div className="muted small">{[r.branch_name, r.address].filter(Boolean).join(" · ")}</div>
        <div className="row gap wrap small">
          {r.review_count > 0 ? <><Stars value={r.rating} /><span>{r.rating.toFixed(1)} ({r.review_count})</span></> : <span className="muted">No reviews yet</span>}
          {r.price_level > 0 && <span aria-label={`Price level ${r.price_level} of 4`}>{priceLabel(r.price_level)}</span>}
          {(r.halal_status === "certified" || r.halal_status === "muslim_owned") && <Badge tone="green">Halal{r.halal_status === "certified" ? " certified" : ""}</Badge>}
          {r.bookings_enabled && <Badge tone="blue">Bookings</Badge>}
        </div>
        {r.cuisines?.length > 0 && <div className="muted small">{r.cuisines.join(" · ")}</div>}
        {r.matched_dish && <div className="small"><Icon name="utensils" size={15} /> Matches: <strong>{r.matched_dish}</strong></div>}
      </a>
    </li>
  );
}

export function DiscoverScreen({ initialQ }: { initialQ?: string }) {
  const [profile] = useProfile();
  const [text, setText] = useState(initialQ ?? "");
  const [q, setQ] = useState(initialQ ?? "");
  const [cuisine, setCuisine] = useState("");
  const [maxPrice, setMaxPrice] = useState(0);
  const [halal, setHalal] = useState(wantsHalal(profile));
  const [radius, setRadius] = useState(0);
  const [geo, setGeo] = useState<Geo | null>(null);
  const [geoErr, setGeoErr] = useState<string | null>(null);
  const [geoBusy, setGeoBusy] = useState(false);
  const [mode, setMode] = useState<"restaurants" | "dishes">("restaurants");

  useEffect(() => { setText(initialQ ?? ""); setQ(initialQ ?? ""); }, [initialQ]);

  const rests = useQuery<RestaurantSummary[]>(
    () => retryAnon(() => getQ("/public/restaurants", { q, cuisine, max_price: maxPrice, halal, lat: geo?.lat, lng: geo?.lng, radius_km: geo && radius ? radius : undefined })),
    [q, cuisine, maxPrice, halal, geo?.lat, geo?.lng, radius], { enabled: mode === "restaurants" });

  const diet = dishDietTags(profile).join(",");
  const avoid = profile.allergens.join(",");
  const dishes = useQuery<DishRow[]>(
    () => retryAnon(() => getQ("/public/dishes", { q, diet, avoid_allergens: avoid })),
    [q, diet, avoid], { enabled: mode === "dishes" });

  function locate() {
    setGeoErr(null);
    if (!navigator.geolocation) { setGeoErr("Location is not available on this device."); return; }
    setGeoBusy(true);
    navigator.geolocation.getCurrentPosition(
      (p) => { setGeo({ lat: p.coords.latitude, lng: p.coords.longitude }); if (!radius) setRadius(10); setGeoBusy(false); },
      (e) => { setGeoErr(e.code === e.PERMISSION_DENIED ? "Location permission was denied." : "Could not get your location."); setGeoBusy(false); },
      { enableHighAccuracy: false, timeout: 10000, maximumAge: 300000 },
    );
  }
  function submit(e: FormEvent) { e.preventDefault(); setQ(text.trim()); }

  return (
    <div className="grid">
      <form className="search" onSubmit={submit} role="search">
        <input type="search" value={text} onChange={(e) => setText(e.target.value)} placeholder="Search restaurant, cuisine or dish" aria-label="Search restaurants or dishes" enterKeyHint="search" />
        <button className="primary">Search</button>
      </form>

      <div className="seg" role="tablist" aria-label="Search for">
        <button role="tab" aria-selected={mode === "restaurants"} className={mode === "restaurants" ? "on" : ""} onClick={() => setMode("restaurants")}>Restaurants</button>
        <button role="tab" aria-selected={mode === "dishes"} className={mode === "dishes" ? "on" : ""} onClick={() => setMode("dishes")}>Dishes</button>
      </div>

      {mode === "restaurants" && (
        <details className="filters" open>
          <summary>Filters</summary>
          <div className="grid two">
            <label className="field"><span>Cuisine</span>
              <select value={cuisine} onChange={(e) => setCuisine(e.target.value)}>
                <option value="">Any</option>
                {CUISINES.map((c) => <option key={c} value={c}>{c[0].toUpperCase() + c.slice(1)}</option>)}
              </select>
            </label>
            <label className="field"><span>Price level</span>
              <select value={maxPrice} onChange={(e) => setMaxPrice(Number(e.target.value))}>
                <option value={0}>Any</option><option value={1}>$ (budget)</option><option value={2}>$$ or less</option><option value={3}>$$$ or less</option><option value={4}>$$$$</option>
              </select>
            </label>
            <label className="check"><input type="checkbox" checked={halal} onChange={(e) => setHalal(e.target.checked)} /> Halal only</label>
            <label className="field"><span>Distance</span>
              <select value={radius} onChange={(e) => setRadius(Number(e.target.value))} disabled={!geo}>
                <option value={0}>Any distance</option>{[1, 3, 5, 10, 20, 50].map((k) => <option key={k} value={k}>Within {k} km</option>)}
              </select>
            </label>
          </div>
          <div className="row gap wrap">
            <button type="button" onClick={locate} disabled={geoBusy}><Icon name="map-pin" size={17} />{geoBusy ? "Locating…" : geo ? "Update my location" : "Use my location"}</button>
            {geo && <button type="button" className="link" onClick={() => { setGeo(null); setRadius(0); }}>Clear location</button>}
          </div>
          {geoErr && <p className="err-text" role="alert">{geoErr}</p>}
        </details>
      )}

      {mode === "restaurants" ? (
        <>
          <QueryState loading={rests.loading} error={rests.error} onRetry={rests.reload} label="Finding restaurants…" />
          {!rests.loading && !rests.error && rests.data && (rests.data.length === 0
            ? <Empty title="No restaurants found">Try a different search or remove some filters.</Empty>
            : <ul className="list" aria-label="Restaurants">{rests.data.map((r) => <RestaurantCard key={r.branch_id} r={r} />)}</ul>)}
        </>
      ) : (
        <>
          {hasAllergies(profile)
            ? <p className="muted small">Only dishes whose restaurant has <em>confirmed</em> they do not declare {profile.allergens.length} of your allergens are listed. Dishes with unconfirmed allergen info are hidden.</p>
            : <p className="muted small">Tip: <a href="#/profile">set your allergy profile</a> to filter dishes.</p>}
          <QueryState loading={dishes.loading} error={dishes.error} onRetry={dishes.reload} label="Searching dishes…" />
          {!dishes.loading && !dishes.error && dishes.data && (dishes.data.length === 0
            ? <Empty title="No dishes found">Try another search.</Empty>
            : <ul className="list" aria-label="Dishes">
              {dishes.data.map((d) => {
                const cv = clientVerdict(d, profile.allergens);
                return (
                  <li key={d.id} className="card">
                    <a className="row gap" href={`#/restaurant/${d.branch_id}`}>
                      <span><strong>{d.name}</strong><br /><span className="muted small">{d.restaurant}</span></span>
                      <span className="spacer" /><span className="bold">{formatMoney(d.price_cents)}</span>
                    </a>
                    {d.description && <div className="muted small">{d.description}</div>}
                    {cv && <VerdictBadge verdict={cv.verdict} matched={cv.matched} />}
                    {d.dietary?.length > 0 && <div className="row gap wrap">{d.dietary.map((t) => <Badge key={t}>{t}</Badge>)}</div>}
                  </li>
                );
              })}
            </ul>)}
          {hasAllergies(profile) && <Disclaimer />}
        </>
      )}
      <button className="link" onClick={() => navigate({ name: "jobs" })}>Browse restaurant jobs</button>
    </div>
  );
}

