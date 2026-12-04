# End-to-end tests

Real browser, real apps, real API and Postgres.

1. Start a database and the API (any free ports):
   `make db-embedded` (or docker), then `cd apps/api && AUTO_APPROVE_MERCHANTS=true ADDR=:18090 go run ./cmd/server`
2. Start the apps with `API_URL=http://127.0.0.1:18090` on ports 5181 (POS), 5182 (KDS), 5183 (merchant), 5184 (admin), 5185 (QR), 5186 (customer).
3. `pnpm --filter @ros/e2e e2e` (set `CHROME_PATH` if Chrome is not `/usr/bin/google-chrome`).

`full-service`, `customer`, `merchant-pages`, `admin` and `qr-live` need seeded data: see the header comments / `SEED*_FILE`
env vars (the seed scripts create a listed restaurant and enable add-ons). `admin` needs a platform admin `root@hq.test`.
