# Dinevo / A little more flow

## Design contract
The screen introduces a restaurant operations suite, then lets an owner understand the order handoff before entering the actual merchant app. Primary action: open merchant workspace. Customer ordering has a separate, clearly labelled external link.

No reference catalogue is available in this task. Direction is based on the existing Dinevo forest/ivory/citrus palette, with an independent editorial marketing treatment: oversized condensed-feeling typography, fine rules, offset receipt, numbered chapters and a broad forest product stage. Reject generic SaaS metric cards, invented proof, pricing, gradients and stock testimonials. All demo content is explicitly illustrative. No backend requests, forms, toast or modal are needed on this static site; API version is not fabricated.

## Responsive and accessibility
Desktop: asymmetric hero and interactive receipt; mobile: stacked hero, receipt and single-column product stage. Minimum width 320px, audit 390px. Normal text wraps in editorial content. Native links/buttons, named navigation, visible focus, proper tab semantics with arrow/Home/End navigation, native FAQ disclosure. Mobile menu is an in-flow disclosure, not a modal or focus trap. Escape closes it and restores trigger focus.

## Motion
- Directional CTA: `buttons/icon-nudge`, 4px / 150ms / cubic-bezier(0.25,1,0.5,1).
- Product panels: `tabs/tab-crossfade`, overlapping 200ms opacity, fixed shared grid, inactive content inert. Reduced motion instant.
- Mobile navigation: `dropdowns/fade-menu`, 150ms entry, 100ms exit; stays mounted, hidden after exit. Reduced motion 100ms.
- FAQ: none; native details disclosure with instant state, no forced height animation (preserves native keyboard/assistive behavior).
- Order steps: none; direct selected-state update and polite status, no timer or misleading live data.

## Stack
Existing workspace React 19 / Vite 7 / TypeScript / plain CSS. Keep existing styling stack, use @ros/ui Icon (Lucide SVG) rather than create another icon system. No new animation dependency for small effects.
