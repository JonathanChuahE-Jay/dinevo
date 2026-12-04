# Restaurant OS

One Go API (`apps/api`) and six web apps for restaurants in Malaysia: POS, kitchen display, merchant portal, super admin,
guest QR ordering and a customer app, plus a separate Dinevo marketing website (`apps/web-landing`, `pnpm dev:landing`, port 5180). See `docs/architecture.md`, `docs/integrations.md` (what is real vs. not) and `docs/api-routes.txt`.

```
make db            # Postgres via docker compose   (or: make db-embedded when you have no Docker; not on /mnt/* drives)
make api           # :8080, migrates on start       (AUTO_APPROVE_MERCHANTS=true for local use)
pnpm install
pnpm dev:pos | dev:kds | dev:merchant | dev:admin | dev:qr | dev:customer | dev:landing
make test          # Go (race, embedded Postgres) + web unit tests
pnpm --filter @ros/e2e e2e   # browser tests against a running stack (see e2e/README.md)
```

First platform admin: `UPDATE users SET is_platform_admin = true WHERE email = '...';`
New merchants start on the Starter plan; platform admins enable add-ons (marketplace, loyalty, ai, website, ...) per merchant.
Receipt printing needs `tools/print-bridge` running on the till's network.
Production checklist: `JWT_SECRET`, `APP_DB_PASSWORD`, `PLATFORM_DB_PASSWORD`, `PLATFORM_TIMEZONE`, HTTPS in front, backups.
