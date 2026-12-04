# Dinevo frontend 0.2.0

## Sites
- Marketing: https://dinevo-home.devcraft.my
- Customer: https://dinevo.devcraft.my (unchanged)
- Merchant: https://dinevo-merchant.devcraft.my
- POS: https://dinevo-pos.devcraft.my
- Kitchen: https://dinevo-kds.devcraft.my
- Admin: https://dinevo-admin.devcraft.my
- QR: https://dinevo-order.devcraft.my/t/<table-token>

## Libraries and contracts
Lucide renders decorative SVG icons through `packages/ui/src/icons.tsx`; enclosing controls must retain labels. Radix manages shared modal focus/Escape; outside pointer dismissal is disabled to protect forms. Native admin drawers require nested confirmation portals to stay inside the native dialog top layer. Busy confirmations pass `closeDisabled`.

TanStack Query backs `useLoad` without changing caller signatures. Keys are instance-scoped and include dependencies. Explicit reload cancels a pending read before fetching again, so post-mutation refresh cannot reuse a pre-mutation snapshot. No shared tenant cache is introduced.

## Release verification
Run `pnpm -r typecheck`, `pnpm -r test`, `pnpm -r build`, Go vet/race tests and the full browser suite with explicit local URLs. Use a fresh QR table fixture for each full-suite run: a previously submitted shared table order intentionally changes the item action to add directly to the kitchen. Do not interpret that expected persistent state as a UI failure.

## Deploy and rollback
After all checks pass, push the verified checkout, pull it on the Oracle host and run `bash tools/deploy-frontend.sh`. This updates only frontend assets/Caddy; the API and database are untouched. The script retains previous hashed assets for open sessions, backs up the static sites and Caddyfile under `/var/backups/dinevo/frontend-<timestamp>`, validates configuration and reloads Caddy. Restore that backup's `sites/.` to `/var/www/dinevo/` and `Caddyfile` to `/etc/caddy/Caddyfile`, then reload Caddy for rollback.

Only the new `dinevo-home.devcraft.my` DNS record is added. Existing customer and unrelated project hosts are not repointed.
