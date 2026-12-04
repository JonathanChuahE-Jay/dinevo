# Dinevo interface refresh

## Scope and acceptance
- Keep the six existing apps and business/API workflows. Add a separate `web-landing` marketing website at `dinevo-home.devcraft.my` (the existing customer app stays at `dinevo.devcraft.my`).
- Replace decorative emoji and text-glyph icons with library-rendered SVGs. Preserve accessible text labels.
- Make navigation, feedback, dialogs and product exploration interactive without inventing integrations, pricing, customer endorsements or production metrics.
- Verify typechecks, frontend and Go tests, production builds, real-browser desktop/mobile checks and existing end-to-end journeys where local prerequisites permit.

## Visual contract
Restaurant-led rather than generic SaaS: warm ivory paper, forest-green ink and restrained citrus accents. Editorial typography on marketing; compact legible controls in operations. Preserve familiar information architecture. Product demos are explicitly illustrative. No purple gradients or unnecessary motion.

## Responsive and accessibility
390×844 primary phone audit; desktop 1440px. Keep navigation reachable, buttons at least 40px, tables in horizontal scroll containers, visible keyboard focus, labelled SVG-only controls and reduced-motion support. Dialogs trap and restore focus, support Escape and do not discard form edits on outside click. Destructive/logout actions require confirmation.

## Libraries
- Lucide React: tree-shakeable SVG icons shared through `@ros/ui`.
- Radix Dialog: shared accessible modal focus management and dismissal.
- TanStack Query: shared async loading lifecycle while keeping existing caller contracts.
- Retain current CSS stack; no styling migration.

## Motion
- Buttons with directional icons: `buttons/icon-nudge`, 4px / 150ms; labels stay still.
- Inputs: `inputs/ring-scale-in`; immediate visible focus ring.
- Modal: `modals/fade-up`, 300ms entrance / 200ms exit and backdrop; reduced motion fade only, max 120ms.
- Cards: `cards/shadow-fade`; no movement for dense operational cards.
- Navigation: simple background/color transitions, no spring dependency needed.
- Existing custom customer/QR sheets remain within their existing lifecycle, with reduced-motion overrides.

## Deployment
Deploy only after verification. Back up existing static sites/Caddy config. Landing gets its own host; do not modify unrelated DNS records. Keep existing app subdomains and API routing unchanged.
