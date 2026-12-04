# Restaurant OS — architecture

One Go modular monolith (`apps/api`) on PostgreSQL, six TypeScript web apps and shared packages.

| App | Port | Users |
|---|---|---|
| `web-pos` | 5171 | cashiers (PWA, offline-capable) |
| `web-kds` | 5172 | kitchen |
| `web-merchant` | 5173 | owners / managers |
| `web-admin` | 5174 | platform staff |
| `web-qr` | 5175 | guests scanning a table QR (no login) |
| `web-customer` | 5176 | diners (mobile-first PWA; the screens port to React Native) |

## Tenancy and trust boundaries
* Every tenant table has `merchant_id` and **forced Row-Level Security** keyed on `app.merchant_id`.
  CI fails if a table with `merchant_id` lacks forced RLS + a policy (`internal/tenancy`).
* Roles: `restaurant_app` (RLS enforced; all tenant work via `db.Tenant`) and `restaurant_platform` (BYPASSRLS; identity,
  public/QR capability flows, super admin — must filter explicitly).
* **Global data** (customers, consents, push tokens, vendors, platform points) is unreadable by the tenant role. Tenant code
  reaches it only through narrow `SECURITY DEFINER` functions that check the caller's RLS context
  (`consent_allowed`, `merchant_has_module`, `record_commission`, `platform_redeem`, ...).
* Public flows (QR, booking, gift-card purchase) resolve an unguessable capability token in the platform tx, then do all
  writes in the merchant's RLS scope with a minimum-permission system identity. Guests can only pay through gateway methods.
* Entitlements: plan + add-ons gate features (`web.Rt.With(module)` and `merchant_has_module`). Add-ons are granted only by platform admins.

## Money
* Integer sen. The server re-prices every order. `ledger_entries`, `audit_log`, `order_events`, `stock_movements`, `loyalty_ledger`,
  `gift_card_ledger`, `subscription_events`, `platform_points_ledger`, `consents` are append-only (trigger + revoked grants).
* Client-generated UUIDs make orders, payments, refunds, gift-card purchases, claims and redemptions idempotent; row locks serialise races
  (tested with concurrent requests: duplicate payments, overselling surplus, capacity, gift-card balance).
* Non-order tenders (points, vouchers, gift cards, subscription credits, platform points) are real payments via `TakeInternal`; refunds restore value.
* Commission is computed once per online order and reversed proportionally; settlements are immutable snapshots; cross-merchant reward
  liabilities net to zero across settlements. Reconciliation flags differences and never edits booked money.
* **Business days are Malaysia time** (`internal/clock`, DB sessions use the same zone). Mixing UTC and local dates was a real bug class here.

## Safety rules
* Allergens: `unknown` is never "safe". Verdicts are computed from merchant-verified data (`ai.CheckAllergens`); model text is accepted only
  if it preserves every dish name and warning; invented numbers are rejected in the business assistant.
* Marketing messages need explicit per-merchant consent, re-checked at send time; consent history is append-only.
* Reviews require a completed order; merchants cannot hide honest reviews. Customer data export and account deletion exist.

## Offline POS
IndexedDB outbox -> idempotent `POST /v1/sync`. Server wins on menu/price (order flagged for review); client wins on money already taken.
Only cash is accepted offline.

## Background work
`notify` (queued messages), `platform` (webhook delivery with signed payloads, SSRF guard), billing (monthly invoices), subscription renewals,
surplus-claim expiry/refunds. All idempotent and safe on several instances.
