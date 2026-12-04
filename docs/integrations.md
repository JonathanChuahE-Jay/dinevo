# Integrations — what is real and what is not

Do not assume any provider offers an open API. Confirm eligibility, fees and terms before relying on one.

| Area | Status in this repo | What is needed to go live |
|---|---|---|
| Payments (DuitNow QR, FPX, cards, e-wallets) | **Interface + test gateway only.** `payment.Provider`; `Manual` (cash / external terminal) and `Mock` (dev). Every online flow (QR ordering, deposits, gift cards, subscriptions, surplus, catering) goes through `Registry.ChargeOnline`/`Take`, so a real PSP is one `Registry.Register(...)` call. | Pick an acquirer/PSP, check merchant eligibility, implement `Provider` (charge, refund, webhooks), add reconciliation file import. |
| LHDN MyInvois e-Invoice | **Documents are built, validated and batched** to the published limits (100 docs / 5 MB / 300 KB). `HTTPSubmitter` implements `POST /api/v1.0/documentsubmissions/`. **Not done:** OAuth login as taxpayer/intermediary and the XAdES digital signature + full UBL JSON mapping. Without them `/einvoice/submit` returns 501 and nothing is marked submitted. | LHDN client credentials, the taxpayer's signing certificate, UBL mapping verified in LHDN's sandbox, and confirmation of each merchant's phase-in date. |
| WhatsApp Business / push / email / SMS | **Queue, consent and retry are real** (`notify`). Senders are log-only (`notify.Log`). | Provider accounts, approved WhatsApp templates, SMTP, Expo push credentials; implement `notify.Sender`. |
| AI | Provider chain with a deterministic local fallback; safety guards are enforced in code. | Configure an OpenAI-compatible endpoint with `ai.HTTP` (key, model). Without it, translation returns the original text and says so. |
| Domain purchase | Not available (`501 registrar_unavailable`). DNS-verified custom domains work. | A registrar API contract; implement `website.Registrar`. TLS issuance/renewal for custom domains is expected at the edge (e.g. Caddy/Traefik on-demand TLS) — the app only tracks status. |
| Receipt printers | **Print bridge works** (`tools/print-bridge`, tested against a raw TCP printer). USB printers and cash-drawer kick through the printer are untested. | Test real hardware; see `docs/hardware-compat.md`. |
| Delivery, accounting, payroll | Not started. Webhooks and read-only API keys exist as the integration surface. | Provider-specific work. |
