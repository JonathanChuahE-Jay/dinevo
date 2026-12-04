import { ALLERGEN_CODES, DIET_CODES } from "./allergens";

export interface Profile {
  allergens: string[];
  diet: string[];
}
export const PROFILE_KEY = "ros.profile";
export const EMPTY_PROFILE: Profile = { allergens: [], diet: [] };

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem?(key: string): void;
}

/** Keep only known codes, de-duplicated, in canonical order. */
export function normalizeProfile(raw: unknown): Profile {
  const o = (raw && typeof raw === "object" ? raw : {}) as Record<string, unknown>;
  const pick = (v: unknown, known: string[]) => {
    const set = new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);
    return known.filter((k) => set.has(k));
  };
  return { allergens: pick(o.allergens, ALLERGEN_CODES), diet: pick(o.diet, DIET_CODES) };
}

export function loadProfile(storage: StorageLike | null | undefined): Profile {
  if (!storage) return { ...EMPTY_PROFILE };
  try {
    const s = storage.getItem(PROFILE_KEY);
    return s ? normalizeProfile(JSON.parse(s)) : { ...EMPTY_PROFILE };
  } catch {
    return { ...EMPTY_PROFILE };
  }
}

export function saveProfile(storage: StorageLike | null | undefined, p: Profile): Profile {
  const n = normalizeProfile(p);
  try { storage?.setItem(PROFILE_KEY, JSON.stringify(n)); } catch { /* storage full / private mode */ }
  return n;
}

export function toggleIn(list: string[], v: string): string[] {
  return list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
}

export const hasAllergies = (p: Profile) => p.allergens.length > 0;
export const wantsHalal = (p: Profile) => p.diet.includes("halal");
/** Dish-level diet tags. "halal" is a restaurant-level property, so it is applied via the halal filter instead. */
export const dishDietTags = (p: Profile) => p.diet.filter((d) => d !== "halal");

export interface ProfileStore {
  get(): Profile;
  set(p: Profile): void;
  update(fn: (p: Profile) => Profile): void;
  subscribe(l: () => void): () => void;
}

/** Tiny observable store with an injected storage (localStorage in the app, a Map in tests). */
export function createProfileStore(storage: StorageLike | null | undefined): ProfileStore {
  let current = loadProfile(storage);
  const listeners = new Set<() => void>();
  const store: ProfileStore = {
    get: () => current,
    set(p) { current = saveProfile(storage, p); listeners.forEach((l) => l()); },
    update(fn) { store.set(fn(current)); },
    subscribe(l) { listeners.add(l); return () => { listeners.delete(l); }; },
  };
  return store;
}
