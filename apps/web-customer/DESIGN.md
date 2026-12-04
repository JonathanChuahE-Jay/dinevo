# Customer: a personal dining field guide

Preserve every route, consent, payment, booking and allergy decision. Discovery remains the entry point; restaurant detail provides booking and conversation actions. No new dependencies or API changes.

## Design contract
- Warm ivory `#f6f4ec`, forest `#173e35`, citrus `#d5ec83`; quiet borders and editorial headings instead of blue dashboard styling.
- A centered, comfortably readable canvas; five persistent mobile navigation destinations, distinct active state, safe-area spacing.
- Inputs and actions remain usable at 390px; long restaurant names, notices and allergy descriptions explicitly wrap. Icon-only actions retain accessible names.
- Icons are decorative SVG from `@ros/ui`, including allergy verdicts; text labels continue to convey severity. Never describe an item as safe.
- Existing loading, empty, offline and failure paths are preserved. Reference catalogue unavailable; existing product hierarchy is the reference, not a new generic hero.

## Motion
- Cards: `cards/shadow-fade`, one stationary shadow layer, 250ms; instant under reduced motion.
- Inputs: `inputs/ring-scale-in`, instant forest 2px outline with 200ms settling shadow; instant under reduced motion.
- Buttons, tabs, sheets, toast: standard immediate states. No entry fits the existing immediately-unmounted overlay lifecycle without behavior changes; preserve lifecycle instead of incomplete exit animations.
- Reduced motion disables existing spinner travel and all added transitions.
