# QR: the table-side menu

## Design contract
Preserve table session recovery, cart persistence, variant/modifier validation, send-to-kitchen, call-staff cooldowns, live order status, idempotent payment attempts and split arithmetic. Keep all existing unavailable, offline and payment-error states.

Warm ivory `#f6f4ec`, forest `#173e35`, citrus `#d5ec83` unify the brand. The QR app is intentionally more utilitarian than discovery: compact restaurant/table header, readable menu rows with right-aligned prices, sticky categories, persistent order/pay actions. No decorative hero or photo placeholders. Existing product hierarchy is the reference; no catalogue available.

At phone widths headers wrap without losing call-staff, sheet footers remain reachable, controls are 44px minimum, and modifiers and notices wrap. Wider screens retain a focused table-side canvas. Shared `@ros/ui` SVG icons replace glyph controls; accessible action labels remain intact.

## Motion
- Cards: `cards/shadow-fade`, stationary shadow pseudo-layer with 250ms opacity transition; instant under reduced motion.
- Inputs: `inputs/ring-scale-in`, instant forest outline then 200ms settling ring; instant under reduced motion.
- Buttons, category tabs, overlays and alerts: standard immediate state changes. Existing modal unmount lifecycle has no exit phase; keep it rather than introduce incomplete motion or change payment safeguards.
- Reduced motion disables spinner travel and transitions.
