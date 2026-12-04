#!/usr/bin/env bash
# Run on the Dinevo host from a verified checkout. API and database are not changed.
set -euo pipefail
cd "$(dirname "$0")/.."
release=$(date -u +%Y%m%dT%H%M%SZ)
backup="/var/backups/dinevo/frontend-$release"
sudo mkdir -p "$backup"
sudo cp -a /var/www/dinevo "$backup/sites"
sudo cp -a /etc/caddy/Caddyfile "$backup/Caddyfile"
pnpm install --frozen-lockfile
pnpm -r build
for app in web-pos web-kds web-merchant web-admin web-qr web-customer web-landing; do
  sudo mkdir -p "/var/www/dinevo/$app"
  sudo cp -a "apps/$app/dist/." "/var/www/dinevo/$app/"
done
if ! sudo grep -q '^dinevo-home.devcraft.my {' /etc/caddy/Caddyfile; then
  sudo tee -a /etc/caddy/Caddyfile >/dev/null <<'CADDY'

dinevo-home.devcraft.my {
  encode gzip
  header {
    X-Content-Type-Options nosniff
    Referrer-Policy no-referrer
    X-Frame-Options SAMEORIGIN
    Strict-Transport-Security "max-age=31536000"
  }
  root * /var/www/dinevo/web-landing
  try_files {path} /index.html
  file_server
}
CADDY
fi
if ! sudo caddy validate --config /etc/caddy/Caddyfile; then
  sudo cp -a "$backup/Caddyfile" /etc/caddy/Caddyfile
  echo "Caddy validation failed; configuration restored. Backup: $backup" >&2
  exit 1
fi
if ! sudo systemctl reload caddy; then
  sudo cp -a "$backup/Caddyfile" /etc/caddy/Caddyfile
  sudo cp -a "$backup/sites/." /var/www/dinevo/
  sudo systemctl reload caddy
  echo "Reload failed; restored backup: $backup" >&2
  exit 1
fi
printf 'Frontend deployed. Rollback backup: %s\n' "$backup"
