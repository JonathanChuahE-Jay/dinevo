import { parseMoney } from "@ros/api-client";
import { fail, ok, type Result } from "./result";
import { hmToMinutes, isEmail, isHexColour, isHm, isHttpUrl, isHttpsUrl, parseIntIn, parseNum, percentToBps, splitList, toIso } from "./format";

/* ---------- Marketplace profile & branding ---------- */

export const HALAL = ["unknown", "certified", "muslim_owned", "non_halal"] as const;
export type Halal = (typeof HALAL)[number];
export const HALAL_LABEL: Record<Halal, string> = { unknown: "Not stated", certified: "Halal certified", muslim_owned: "Muslim-owned", non_halal: "Not halal" };

export interface ProfileForm { listed: boolean; description: string; cuisines: string; price_level: string; phone: string; website: string; logo_url: string; cover_url: string; halal_status: Halal; accepts_online_orders: boolean }
export function profilePayload(f: ProfileForm) {
  const price = parseIntIn(f.price_level, 1, 4);
  if (price == null) return fail("Price level must be 1 to 4.");
  if (f.description.length > 2000) return fail("Description can be at most 2,000 characters.");
  const cuisines = splitList(f.cuisines).map((c) => c.toLowerCase());
  if (cuisines.length > 10) return fail("List at most 10 cuisines.");
  for (const [label, v] of [["Website", f.website], ["Logo URL", f.logo_url], ["Cover URL", f.cover_url]] as const) if (v.trim() && !isHttpUrl(v.trim())) return fail(`${label} must be a full link starting with https://`);
  return ok({ listed: f.listed, description: f.description.trim(), cuisines, price_level: price, phone: f.phone.trim(), website: f.website.trim(), logo_url: f.logo_url.trim(), cover_url: f.cover_url.trim(), halal_status: f.halal_status, accepts_online_orders: f.accepts_online_orders });
}

export function locationPayload(lat: string, lng: string): Result<{ lat: number; lng: number }> {
  const a = parseNum(lat), b = parseNum(lng);
  if (a == null || b == null) return fail("Enter latitude and longitude as numbers, e.g. 3.1390 and 101.6869.");
  if (a < -90 || a > 90) return fail("Latitude must be between -90 and 90.");
  if (b < -180 || b > 180) return fail("Longitude must be between -180 and 180.");
  return ok({ lat: a, lng: b });
}

export const DIETARY = ["vegetarian", "vegan", "halal", "gluten_free_claim", "spicy"] as const;
export const DIETARY_LABEL: Record<string, string> = { vegetarian: "Vegetarian", vegan: "Vegan", halal: "Halal", gluten_free_claim: "Gluten-free (claim)", spicy: "Spicy" };

export interface BrandingForm { app_name: string; primary_colour: string; logo_url: string; support_email: string; hide_platform_brand: boolean }
export function brandingPayload(f: BrandingForm) {
  if (f.app_name.length > 60) return fail("App name can be at most 60 characters.");
  if (!isHexColour(f.primary_colour)) return fail("Colour must look like #2563EB.");
  if (f.logo_url.trim() && !isHttpsUrl(f.logo_url.trim())) return fail("Logo must be an https:// link.");
  if (f.support_email.trim() && (!isEmail(f.support_email.trim()) || f.support_email.length > 120)) return fail("Enter a valid support email.");
  return ok({ app_name: f.app_name.trim(), primary_colour: f.primary_colour, logo_url: f.logo_url.trim(), support_email: f.support_email.trim(), hide_platform_brand: f.hide_platform_brand });
}

/* ---------- Bookings ---------- */

export interface BookingForm { enabled: boolean; slot_minutes: string; default_duration_min: string; max_covers_per_slot: string; max_party_size: string; min_notice_minutes: string; horizon_days: string; deposit_per_head: string; open_time: string; close_time: string; avg_turn_minutes: string }
export function bookingSettingsPayload(f: BookingForm) {
  const slot = parseIntIn(f.slot_minutes, 10, 240); if (slot == null) return fail("Slot length must be 10 to 240 minutes.");
  const dur = parseIntIn(f.default_duration_min, 15, 600); if (dur == null) return fail("Table time must be at least 15 minutes.");
  const covers = parseIntIn(f.max_covers_per_slot, 1, 1000); if (covers == null) return fail("Covers per slot must be at least 1.");
  const party = parseIntIn(f.max_party_size, 1, 200); if (party == null) return fail("Max party size must be at least 1.");
  const notice = parseIntIn(f.min_notice_minutes, 0, 100000); if (notice == null) return fail("Minimum notice must be 0 or more minutes.");
  const horizon = parseIntIn(f.horizon_days, 1, 365); if (horizon == null) return fail("Booking window must be 1 to 365 days.");
  const turn = parseIntIn(f.avg_turn_minutes, 0, 600); if (turn == null) return fail("Average wait per party must be 0 or more minutes.");
  const deposit = f.deposit_per_head.trim() === "" ? 0 : parseMoney(f.deposit_per_head); if (deposit == null) return fail("Enter the deposit as an amount like 5.00.");
  if (!isHm(f.open_time) || !isHm(f.close_time)) return fail("Enter opening and closing times as HH:MM.");
  if (hmToMinutes(f.open_time) >= hmToMinutes(f.close_time)) return fail("Closing time must be after opening time.");
  return ok({ enabled: f.enabled, slot_minutes: slot, default_duration_min: dur, max_covers_per_slot: covers, max_party_size: party, min_notice_minutes: notice, horizon_days: horizon, deposit_per_head_cents: deposit, open_time: f.open_time, close_time: f.close_time, avg_turn_minutes: turn });
}

export function manualBookingPayload(f: { guest_name: string; guest_phone: string; party_size: string; starts_at: string; notes: string }) {
  if (!f.guest_name.trim()) return fail("Guest name is required.");
  if (f.guest_name.trim().length > 100) return fail("Guest name is too long.");
  if (!f.guest_phone.trim()) return fail("A phone number is required so you can reach the guest.");
  const party = parseIntIn(f.party_size, 1, 200); if (party == null) return fail("Party size must be a whole number of 1 or more.");
  const iso = toIso(f.starts_at); if (!iso) return fail("Pick a date and time.");
  if (f.notes.length > 500) return fail("Notes can be at most 500 characters.");
  return ok({ guest_name: f.guest_name.trim(), guest_phone: f.guest_phone.trim(), party_size: party, starts_at: iso, notes: f.notes.trim() });
}

export function walkInPayload(f: { guest_name: string; guest_phone: string; party_size: string }) {
  if (!f.guest_name.trim()) return fail("Guest name is required.");
  const party = parseIntIn(f.party_size, 1, 30); if (party == null) return fail("Party size must be 1 to 30.");
  return ok({ guest_name: f.guest_name.trim(), guest_phone: f.guest_phone.trim(), party_size: party });
}

/** Which status buttons a reservation offers (mirrors the server's state machine). */
export function reservationActions(status: string): { status: "seated" | "no_show" | "completed" | "cancelled"; label: string }[] {
  switch (status) {
    case "confirmed": return [{ status: "seated", label: "Seat" }, { status: "no_show", label: "No-show" }, { status: "cancelled", label: "Cancel" }];
    case "pending_deposit": return [{ status: "cancelled", label: "Cancel" }];
    case "seated": return [{ status: "completed", label: "Complete" }];
    default: return [];
  }
}

export function waitActions(status: string): { status: "called" | "seated" | "left" | "no_show"; label: string }[] {
  if (status === "waiting") return [{ status: "called", label: "Call" }, { status: "seated", label: "Seat" }, { status: "left", label: "Left" }, { status: "no_show", label: "No-show" }];
  if (status === "called") return [{ status: "seated", label: "Seat" }, { status: "left", label: "Left" }, { status: "no_show", label: "No-show" }];
  return [];
}

/* ---------- Loyalty & vouchers ---------- */

export interface LoyaltyForm { enabled: boolean; points_per_rm: string; point_value_cents: string; stamp_min_spend: string; stamp_target: string; stamp_reward: string; referral_bonus_points: string; platform_rewards: boolean }
/** Points earned per RM × value of a point (sen). Must not exceed 100 sen, otherwise spending RM1 mints more than RM1. */
export const loyaltyRatePerRm = (pointsPerRm: number, pointValueSen: number) => pointsPerRm * pointValueSen;
export function loyaltyPayload(f: LoyaltyForm) {
  const ppr = parseNum(f.points_per_rm); if (ppr == null || ppr < 0 || ppr > 100) return fail("Points per RM must be between 0 and 100.");
  const pv = parseNum(f.point_value_cents); if (pv == null || pv < 0 || pv > 1000) return fail("Point value must be between 0 and 1,000 sen.");
  if (loyaltyRatePerRm(ppr, pv) > 100) return fail("Too generous: points earned per RM × point value must not exceed 100 sen (RM1 spent can never be worth more than RM1).");
  const target = parseIntIn(f.stamp_target, 0, 50); if (target == null) return fail("Stamp target must be 0 to 50 (0 turns stamps off).");
  const minSpend = f.stamp_min_spend.trim() === "" ? 0 : parseMoney(f.stamp_min_spend); if (minSpend == null) return fail("Enter the minimum spend per stamp like 15.00.");
  const reward = f.stamp_reward.trim() === "" ? 0 : parseMoney(f.stamp_reward); if (reward == null) return fail("Enter the stamp reward voucher like 10.00.");
  const bonus = parseIntIn(f.referral_bonus_points, 0, 1000000); if (bonus == null) return fail("Referral bonus must be a whole number of points.");
  return ok({ enabled: f.enabled, points_per_rm: ppr, point_value_cents: pv, stamp_min_spend_cents: minSpend, stamp_target: target, stamp_reward_voucher_cents: reward, referral_bonus_points: bonus, platform_rewards: f.platform_rewards });
}

export function adjustPayload(points: string, reason: string) {
  const n = parseIntIn(points, -100000, 100000);
  if (n == null || n === 0) return fail("Enter a non-zero whole number of points (max 100,000), negative to deduct.");
  if (!reason.trim()) return fail("A reason is required — it is recorded in the audit log.");
  return ok({ points: n, reason: reason.trim() });
}

export interface VoucherForm { code: string; description: string; kind: "percent" | "fixed"; value: string; min_spend: string; max_uses: string; per_customer_limit: string; starts_at: string; expires_at: string }
export function voucherPayload(f: VoucherForm) {
  const code = f.code.trim().toUpperCase();
  if (!/^[A-Z0-9_-]{2,40}$/.test(code)) return fail("Code must be 2-40 letters, numbers, - or _.");
  let value: number | null;
  if (f.kind === "percent") { value = percentToBps(f.value); if (value == null) return fail("Percent off must be between 0.01 and 100."); }
  else { value = parseMoney(f.value); if (value == null || value <= 0) return fail("Enter the discount amount like 5.00."); }
  const minSpend = f.min_spend.trim() === "" ? 0 : parseMoney(f.min_spend); if (minSpend == null) return fail("Enter the minimum spend like 30.00.");
  let maxUses: number | null = null;
  if (f.max_uses.trim() !== "") { maxUses = parseIntIn(f.max_uses, 1, 10000000); if (maxUses == null) return fail("Max uses must be a whole number of 1 or more (or leave blank for unlimited)."); }
  const per = f.per_customer_limit.trim() === "" ? 1 : parseIntIn(f.per_customer_limit, 1, 1000); if (per == null) return fail("Per-customer limit must be 1 or more.");
  const starts = f.starts_at ? toIso(f.starts_at) : null, expires = f.expires_at ? toIso(f.expires_at) : null;
  if (f.starts_at && !starts) return fail("Start date is not valid.");
  if (f.expires_at && !expires) return fail("Expiry date is not valid.");
  if (starts && expires && expires <= starts) return fail("Expiry must be after the start.");
  return ok({ code, description: f.description.trim(), kind: f.kind, value, min_spend_cents: minSpend, max_uses: maxUses, per_customer_limit: per, starts_at: starts, expires_at: expires });
}
export function voucherValueLabel(kind: string, value: number): string {
  return kind === "percent" ? `${value / 100}% off` : `RM${(value / 100).toFixed(2)} off`;
}

/* ---------- Campaigns ---------- */

export const CHANNELS = ["email", "whatsapp", "push", "sms"] as const;
export type Channel = (typeof CHANNELS)[number];
export const CAMPAIGN_KINDS = ["manual", "birthday", "reengage"] as const;
export interface CampaignForm { name: string; kind: (typeof CAMPAIGN_KINDS)[number]; channel: Channel; subject: string; body: string; reengage_days: string; voucher: string }
export function campaignPayload(f: CampaignForm) {
  if (!f.name.trim()) return fail("Give the campaign a name.");
  if (!f.body.trim()) return fail("Write the message body.");
  if (f.body.length > 1000) return fail("Message can be at most 1,000 characters.");
  const days = f.kind === "reengage" ? parseIntIn(f.reengage_days, 1, 365) : 30;
  if (days == null) return fail("“Inactive for” must be 1 to 365 days.");
  const voucher = f.voucher.trim() === "" ? 0 : parseMoney(f.voucher); if (voucher == null) return fail("Enter the voucher value like 5.00 (or leave blank).");
  return ok({ name: f.name.trim(), kind: f.kind, channel: f.channel, subject: f.subject.trim(), body: f.body.trim(), reengage_days: days, voucher_cents: voucher });
}
export function campaignResultText(r: { queued: number; skipped_no_consent: number }): string {
  const q = `${r.queued} message${r.queued === 1 ? "" : "s"} queued.`;
  if (r.skipped_no_consent <= 0) return q;
  return `${q} ${r.skipped_no_consent} customer${r.skipped_no_consent === 1 ? " was" : "s were"} skipped because they have not given marketing consent for this channel — we never message them.`;
}

/* ---------- Website ---------- */

export const SECTION_TYPES = ["hero", "about", "menu", "reservations", "order", "contact", "gallery_text"] as const;
export type SectionType = (typeof SECTION_TYPES)[number];
export interface SectionForm { type: SectionType; title: string; body: string }
export const MAX_SECTIONS = 12;

export function moveItem<T>(list: readonly T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) return [...list];
  const out = [...list];
  const [x] = out.splice(from, 1);
  out.splice(to, 0, x);
  return out;
}
export const removeAt = <T,>(list: readonly T[], i: number): T[] => list.filter((_, k) => k !== i);
export function addSection(list: readonly SectionForm[], type: SectionType): SectionForm[] {
  if (list.length >= MAX_SECTIONS) return [...list];
  return [...list, { type, title: "", body: "" }];
}

export const FONTS = ["system", "serif", "mono", "rounded"] as const;
export const TEMPLATES = ["classic", "modern", "minimal"] as const;
export const LOCALES = [["en", "English"], ["ms", "Bahasa Melayu"], ["zh", "中文"], ["ta", "தமிழ்"]] as const;
export interface SiteForm { subdomain: string; published: boolean; template: (typeof TEMPLATES)[number]; theme: { primary: string; background: string; text: string; font: (typeof FONTS)[number] }; sections: SectionForm[]; locales: string[]; analytics_enabled: boolean }
export function sitePayload(f: SiteForm) {
  const sub = f.subdomain.trim().toLowerCase();
  if (!/^[a-z0-9]([a-z0-9-]{1,38}[a-z0-9])$/.test(sub)) return fail("Subdomain must be 3-40 characters: a-z, 0-9 and hyphens, not starting or ending with a hyphen.");
  for (const [label, v] of [["Primary", f.theme.primary], ["Background", f.theme.background], ["Text", f.theme.text]] as const) if (!isHexColour(v)) return fail(`${label} colour must look like #2563EB.`);
  if (f.sections.length > MAX_SECTIONS) return fail(`At most ${MAX_SECTIONS} sections.`);
  for (const [i, s] of f.sections.entries()) {
    if (s.title.length > 120) return fail(`Section ${i + 1}: title is too long (max 120).`);
    if (s.body.length > 4000) return fail(`Section ${i + 1}: text is too long (max 4,000).`);
  }
  if (f.locales.length === 0) return fail("Choose at least one language.");
  return ok({ subdomain: sub, published: f.published, template: f.template, theme: { ...f.theme }, sections: f.sections.map((s) => ({ type: s.type, title: s.title.trim(), body: s.body.trim() })), locales: f.locales, analytics_enabled: f.analytics_enabled });
}

/** Parses the AI/ server `draft` into the editable form shape (unknown values fall back to safe defaults). */
export function siteFromDraft(d: any): SiteForm {
  const th = d?.theme ?? {};
  return {
    subdomain: String(d?.subdomain ?? ""), published: false,
    template: (TEMPLATES as readonly string[]).includes(d?.template) ? d.template : "modern",
    theme: { primary: isHexColour(th.primary ?? "") ? th.primary : "#2563eb", background: isHexColour(th.background ?? "") ? th.background : "#ffffff", text: isHexColour(th.text ?? "") ? th.text : "#111827", font: (FONTS as readonly string[]).includes(th.font) ? th.font : "system" },
    sections: Array.isArray(d?.sections) ? d.sections.filter((s: any) => (SECTION_TYPES as readonly string[]).includes(s?.type)).slice(0, MAX_SECTIONS).map((s: any) => ({ type: s.type, title: String(s.title ?? ""), body: String(s.body ?? "") })) : [],
    locales: Array.isArray(d?.locales) && d.locales.length ? d.locales.filter((l: unknown) => LOCALES.some(([c]) => c === l)) : ["en"],
    analytics_enabled: d?.analytics_enabled !== false,
  };
}

/** Preview URL served by the API for a published site (empty until published). */
export function previewUrl(subdomain: string, published: boolean): string {
  return published && subdomain ? `/v1/site?site=${encodeURIComponent(subdomain)}` : "";
}

export function domainPayload(domain: string) {
  const d = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/.*$/, "");
  if (d.length > 253 || !/^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*\.[a-z]{2,}$/.test(d)) return fail("Enter a domain you own, e.g. mycafe.com.my");
  return ok({ domain: d });
}

/** Text blocks the merchant copies into their DNS provider. */
export interface DomainInfo { domain: string; status: string; verify_host: string; verify_value: string; cname_target: string; hint?: string }
export function dnsRecords(d: DomainInfo): { type: "TXT" | "CNAME"; host: string; value: string }[] {
  return [
    { type: "TXT", host: d.verify_host, value: d.verify_value },
    { type: "CNAME", host: d.domain, value: d.cname_target },
  ];
}
export function dnsInstructionsText(d: DomainInfo): string {
  return dnsRecords(d).map((r) => `${r.type}  ${r.host}  ${r.value}`).join("\n");
}
export const DOMAIN_STATUS: Record<string, { label: string; kind: "ok" | "warn" | "err" | "" }> = {
  pending_dns: { label: "Waiting for DNS", kind: "warn" }, verified: { label: "Ownership verified — add CNAME", kind: "warn" },
  ssl_pending: { label: "Issuing certificate", kind: "warn" }, active: { label: "Live", kind: "ok" },
};

/* ---------- Sell more ---------- */

export function subscriptionPlanPayload(f: { name: string; price: string; meals: string; max_meal: string; period_days: string }) {
  if (!f.name.trim()) return fail("Give the plan a name.");
  const price = parseMoney(f.price); if (price == null || price <= 0) return fail("Enter the plan price like 59.00.");
  const meals = parseIntIn(f.meals, 1, 1000); if (meals == null) return fail("Meals per period must be a whole number of 1 or more.");
  const max = parseMoney(f.max_meal); if (max == null || max <= 0) return fail("Enter the maximum value of one meal like 15.00.");
  const days = parseIntIn(f.period_days, 7, 366); if (days == null) return fail("Period must be 7 to 366 days.");
  if (meals * max > price * 3) return fail("This plan could cost you money: meals × max meal value is more than 3× the price. Lower the meals or max value, or raise the price.");
  return ok({ name: f.name.trim(), price_cents: price, meals_per_period: meals, max_meal_value_cents: max, period_days: days });
}

export function surplusOfferPayload(f: { branch_id: string; title: string; description: string; original: string; price: string; qty: string; pickup_from: string; pickup_until: string }, now: Date = new Date()) {
  if (!f.branch_id) return fail("Choose the branch where it will be collected.");
  if (!f.title.trim()) return fail("Give the offer a title, e.g. “Surprise bag”.");
  const original = parseMoney(f.original); if (original == null || original <= 0) return fail("Enter the normal value like 20.00.");
  const price = parseMoney(f.price); if (price == null || price <= 0) return fail("Enter the sale price like 7.00.");
  if (price > original) return fail("The sale price cannot be above the normal value.");
  const qty = parseIntIn(f.qty, 1, 500); if (qty == null) return fail("Quantity must be 1 to 500.");
  const from = toIso(f.pickup_from), until = toIso(f.pickup_until);
  if (!from || !until) return fail("Set the pickup window.");
  if (new Date(until).getTime() <= now.getTime()) return fail("The pickup window must end in the future.");
  if (new Date(until) <= new Date(from)) return fail("Pickup must end after it starts.");
  if (new Date(until).getTime() - new Date(from).getTime() > 12 * 3600_000) return fail("The pickup window can be at most 12 hours long.");
  return ok({ branch_id: f.branch_id, title: f.title.trim(), description: f.description.trim(), original_cents: original, price_cents: price, qty, pickup_from: from, pickup_until: until });
}

export const normaliseCode = (s: string) => s.trim().toUpperCase().replace(/\s+/g, "");
export function collectPayload(code: string) {
  const c = normaliseCode(code);
  return c.length < 4 ? fail("Enter the pickup code the customer shows you.") : ok({ code: c });
}

export function cateringPackagePayload(f: { name: string; description: string; per_head: string; min_pax: string; max_pax: string; lead_days: string }) {
  if (!f.name.trim()) return fail("Give the package a name.");
  const per = parseMoney(f.per_head); if (per == null || per <= 0) return fail("Enter the price per head like 35.00.");
  const min = parseIntIn(f.min_pax, 1, 5000); if (min == null) return fail("Minimum guests must be 1 or more.");
  const max = parseIntIn(f.max_pax, 1, 5000); if (max == null || max < min) return fail("Maximum guests must be at least the minimum.");
  const lead = parseIntIn(f.lead_days, 0, 365); if (lead == null) return fail("Lead time must be 0 or more days.");
  return ok({ name: f.name.trim(), description: f.description.trim(), price_per_head_cents: per, min_pax: min, max_pax: max, lead_days: lead });
}
export function quotePayload(quote: string, deposit: string) {
  const q = parseMoney(quote); if (q == null || q <= 0) return fail("Enter the quote like 1,500.00.");
  const d = deposit.trim() === "" ? 0 : parseMoney(deposit); if (d == null) return fail("Enter the deposit like 300.00 (or leave blank for none).");
  if (d > q) return fail("The deposit cannot be more than the quote.");
  return ok({ quote_cents: q, deposit_cents: d });
}
export function requestActions(status: string): ("quote" | "decline" | "complete")[] {
  if (status === "requested") return ["quote", "decline"];
  if (status === "quoted") return ["quote", "decline"];
  if (status === "accepted") return ["complete", "decline"];
  return [];
}

export const EMPLOYMENT = ["full_time", "part_time", "contract", "internship"] as const;
export function jobPayload(f: { title: string; description: string; employment_type: string; pay_min: string; pay_max: string; closes_at: string; branch_id: string }) {
  if (!f.title.trim()) return fail("Job title is required.");
  if (f.title.length > 120) return fail("Job title is too long (max 120).");
  if (f.description.length > 5000) return fail("Description is too long (max 5,000).");
  const min = f.pay_min.trim() === "" ? null : parseMoney(f.pay_min); if (f.pay_min.trim() !== "" && min == null) return fail("Enter the minimum pay like 1,800.00.");
  const max = f.pay_max.trim() === "" ? null : parseMoney(f.pay_max); if (f.pay_max.trim() !== "" && max == null) return fail("Enter the maximum pay like 2,400.00.");
  if (min != null && max != null && max < min) return fail("Maximum pay cannot be below minimum pay.");
  const closes = f.closes_at ? toIso(f.closes_at) : null; if (f.closes_at && !closes) return fail("Closing date is not valid.");
  return ok({ title: f.title.trim(), description: f.description.trim(), employment_type: f.employment_type, pay_min_cents: min, pay_max_cents: max, closes_at: closes, branch_id: f.branch_id || null });
}

/* ---------- Procurement cart ---------- */

export interface Listing { id: string; vendor_id?: string; vendor?: string; title: string; unit: string; price_cents: number; min_qty: number; stock_qty: number | null }
export type Cart = Record<string, number>;
export function cartSet(cart: Cart, id: string, qty: number): Cart {
  const next = { ...cart };
  if (!(qty > 0)) delete next[id]; else next[id] = Math.floor(qty);
  return next;
}
export function cartLines(cart: Cart, listings: readonly Listing[]) {
  return listings.filter((l) => cart[l.id] > 0).map((l) => ({ listing: l, qty: cart[l.id], total: cart[l.id] * l.price_cents }));
}
export const cartTotal = (cart: Cart, listings: readonly Listing[]) => cartLines(cart, listings).reduce((a, l) => a + l.total, 0);
export function cartVendors(cart: Cart, listings: readonly Listing[]): string[] {
  return [...new Set(cartLines(cart, listings).map((l) => l.listing.vendor_id ?? l.listing.vendor ?? ""))];
}
export function poPayload(id: string, note: string, cart: Cart, listings: readonly Listing[]) {
  const lines = cartLines(cart, listings);
  if (lines.length === 0) return fail("Add at least one item to your order.");
  if (lines.length > 50) return fail("An order can have at most 50 lines.");
  if (cartVendors(cart, listings).length > 1) return fail("One purchase order can only contain items from one vendor. Remove items from the other vendor(s).");
  for (const l of lines) {
    if (l.qty < l.listing.min_qty) return fail(`${l.listing.title}: minimum order is ${l.listing.min_qty} ${l.listing.unit}.`);
    if (l.listing.stock_qty != null && l.qty > l.listing.stock_qty) return fail(`${l.listing.title}: only ${l.listing.stock_qty} in stock.`);
  }
  if (note.length > 500) return fail("Note is too long (max 500).");
  return ok({ id, note: note.trim(), lines: lines.map((l) => ({ listing_id: l.listing.id, qty: l.qty })) });
}

export interface ReceiveRow { title: string; ingredient_id: string; qty: string }
export function receivePayload(branchId: string, rows: ReceiveRow[]) {
  const stock: { title: string; ingredient_id: string; qty: number }[] = [];
  for (const r of rows) {
    if (!r.ingredient_id && !r.qty.trim()) continue; // skipped line: not stocked
    if (!r.ingredient_id) return fail(`${r.title}: choose which ingredient to add stock to, or clear the quantity.`);
    const q = parseNum(r.qty); if (q == null || q <= 0) return fail(`${r.title}: enter a quantity greater than 0.`);
    stock.push({ title: r.title, ingredient_id: r.ingredient_id, qty: q });
  }
  if (stock.length > 0 && !branchId) return fail("Choose the branch that received the goods.");
  return ok({ branch_id: branchId, stock });
}

/* ---------- Billing & compliance ---------- */

export interface EinvoiceForm { enabled: boolean; tin: string; brn: string; msic_code: string; sst_registration: string; legal_name: string; address: string; consolidated_b2c: boolean }
export function einvoiceSettingsPayload(f: EinvoiceForm) {
  const msic = f.msic_code.trim();
  if (!/^\d{5}$/.test(msic)) return fail("MSIC code must be exactly 5 digits (restaurants are usually 56101).");
  if (f.enabled) for (const [label, v] of [["TIN", f.tin], ["BRN", f.brn], ["Legal name", f.legal_name], ["Address", f.address]] as const) if (!v.trim()) return fail(`${label} is required to enable e-invoicing.`);
  return ok({ enabled: f.enabled, tin: f.tin.trim(), brn: f.brn.trim(), msic_code: msic, sst_registration: f.sst_registration.trim(), legal_name: f.legal_name.trim(), address: f.address.trim(), consolidated_b2c: f.consolidated_b2c });
}
export function buyerPayload(f: { buyer_name: string; buyer_tin: string; buyer_brn: string; buyer_address: string }) {
  const out: Record<string, string> = {};
  if (f.buyer_tin.trim() && !f.buyer_name.trim()) return fail("Enter the buyer's name along with their TIN.");
  for (const k of ["buyer_name", "buyer_tin", "buyer_brn", "buyer_address"] as const) if (f[k].trim()) out[k] = f[k].trim();
  return ok(out);
}
export function consolidateDayPayload(day: string, today: string) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return fail("Pick a date.");
  if (day >= today) return fail("Choose a day before today — a day can only be consolidated once it has ended.");
  return ok({ day });
}
export const EINVOICE_STATUS: Record<string, { label: string; kind: "ok" | "warn" | "err" | "" }> = {
  pending: { label: "Pending — not yet submitted", kind: "warn" }, submitted: { label: "Submitted", kind: "ok" },
  valid: { label: "Valid", kind: "ok" }, invalid: { label: "Rejected", kind: "err" }, cancelled: { label: "Cancelled", kind: "" },
};
/** Honest summary of a submit response: never claims anything was submitted unless the server says so. */
export function submitResultText(r: { submitted?: number; accepted?: number; rejected?: number; message?: string }): string {
  if (r.accepted == null && r.rejected == null) return r.message === "nothing to submit" || (r.submitted ?? 0) === 0 ? "Nothing to submit — there are no pending documents." : "Submission finished.";
  const a = r.accepted ?? 0, b = r.rejected ?? 0;
  return `${a} document${a === 1 ? "" : "s"} accepted by LHDN, ${b} rejected.`;
}

export const API_SCOPES = [["read", "Read (general)"], ["orders:read", "Read orders"], ["menu:read", "Read menu"]] as const;
export function apiKeyPayload(name: string, scopes: string[]) {
  if (!name.trim()) return fail("Give the key a name so you can recognise it later.");
  if (name.trim().length > 80) return fail("Name is too long (max 80).");
  if (scopes.length === 0) return fail("Choose at least one scope.");
  return ok({ name: name.trim(), scopes });
}
export const WEBHOOK_EVENTS = ["order.paid", "order.placed", "order.status"] as const;
export function webhookPayload(url: string, events: string[]) {
  if (!isHttpsUrl(url.trim())) return fail("The webhook URL must start with https://");
  if (events.length === 0) return fail("Choose at least one event.");
  return ok({ url: url.trim(), events });
}

export const SUPPORT_KINDS = [["support", "Question / help"], ["dispute", "Payment dispute"], ["abuse", "Report abuse"]] as const;
export function supportPayload(f: { kind: string; subject: string; body: string; order_id: string }) {
  if (!f.subject.trim()) return fail("Add a short subject.");
  if (f.subject.length > 200) return fail("Subject is too long (max 200).");
  if (f.body.length > 4000) return fail("Message is too long (max 4,000).");
  const oid = f.order_id.trim();
  if (oid && !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(oid)) return fail("Order reference must be the full order id (a UUID), or leave blank.");
  return ok({ kind: f.kind, subject: f.subject.trim(), body: f.body.trim(), ...(oid ? { order_id: oid } : {}) });
}

/* ---------- Inbox & reviews ---------- */
export function replyPayload(body: string, max = 4000) {
  const t = body.trim();
  if (!t) return fail("Write a reply first.");
  if (t.length > max) return fail(`Reply is too long (max ${max.toLocaleString()} characters).`);
  return ok(t);
}
export function hidePayload(reason: string) {
  return reason.trim() ? ok({ reason: reason.trim() }) : fail("A reason is required — it is recorded in the audit log.");
}
export const stars = (n: number) => "★".repeat(Math.max(0, Math.min(5, n))) + "☆".repeat(Math.max(0, 5 - Math.max(0, Math.min(5, n))));
