# End-to-end tests

Real browser, real apps, real API and Postgres.

1. Start a database and the API (any free ports):
   `make db-embedded` (or docker), then `cd apps/api && AUTO_APPROVE_MERCHANTS=true ADDR=:18090 go run ./cmd/server`
2. Start the apps with `API_URL=http://127.0.0.1:18090` on ports 5171 (POS), 5172 (KDS), 5173 (merchant), 5174 (admin), 5175 (QR), 5176 (customer). Start the landing page on 5180 with `pnpm dev:landing`.
3. `pnpm --filter @ros/e2e e2e` (set `CHROME_PATH` if Chrome is not `/usr/bin/google-chrome`).

`full-service`, `customer`, `merchant-pages`, `admin` and `qr-live` need seeded data: see the header comments / `SEED*_FILE`
env vars (the seed scripts create a listed restaurant and enable add-ons). `admin` needs a platform admin `root@hq.test`.

The older tests have differing default ports. Set `API_URL`, `POS_URL`, `KDS_URL`, `MERCHANT_URL`, `ADMIN_URL`, `QR_URL`, and `CUSTOMER_URL` explicitly for a whole-suite run. `landing.spec.ts` uses `LANDING_URL` (default 5180). `interface.spec.ts` targets the standard local app ports.

Run only one suite per output directory: concurrent Playwright processes otherwise delete one another's trace artifacts. Use `--output=/tmp/dinevo-e2e-<run>` when isolating runs. QR fixtures need the QR add-on; an unavailable module deliberately renders as an invalid QR code.

New browser coverage includes 390px and 1440px landing interactions, keyboard product tabs/mobile menu, phone-width app shells, and the KDS logout dialog's contrast, Escape behavior and focus restoration.
