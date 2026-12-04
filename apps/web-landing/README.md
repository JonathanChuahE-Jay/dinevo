# Dinevo landing website

Independent public-facing marketing app. Not embedded in merchant/customer apps, and no authentication, API calls, analytics, forms or payments. Interactive sample order data is illustrative, never real service or performance data.

## Local development

From the workspace root, after `pnpm install`:

```sh
pnpm --filter @ros/web-landing dev       # http://localhost:5180
pnpm --filter @ros/web-landing typecheck
pnpm --filter @ros/web-landing test
pnpm --filter @ros/web-landing build
pnpm --filter @ros/web-landing exec vite preview
```

Uses workspace React 19, Vite 7, TypeScript and the shared `@ros/ui` Lucide `Icon` export. No extra runtime dependency. Strict port 5180 prevents silently starting on an unexpected port. Integrate start/stop/deployment at workspace level; this app does not own root tooling or deployment configuration. Build output is `dist/` and can be served by a dedicated static subdomain. No deployment performed by this task. The root lockfile must be updated by the coordinating agent.

All external destinations are centralized in `src/content.ts`:
- Landing website: https://dinevo-home.devcraft.my
- Merchant: https://dinevo-merchant.devcraft.my
- Customer: https://dinevo.devcraft.my

Typography uses Google Fonts with local sans-serif/Georgia fallbacks; page remains usable if font requests are blocked. Local CSS intentionally avoids importing the operational dashboard stylesheet. UI version is shown in the footer; there is no connected backend version to report.

## Interaction tests

`src/App.test.tsx` exercises order progression/reset/direct selection, keyboard product tabs, mobile menu Escape/selection, and valid external CTA destinations via Vitest/jsdom. Shared icon is mocked only in tests. Native FAQ details require the following real-browser check.

## Browser acceptance checklist

At 390×844 and 1440×1000 (also 320px minimum):
1. `document.documentElement.scrollWidth <= window.innerWidth`; no clipped text, unexpected horizontal scrolling, or overlapping CTA.
2. Open mobile navigation; follow each internal section link; Escape closes and restores trigger focus; closed links are not keyboard reachable.
3. Click Send to kitchen → Mark ready → Try it again. Receipt states match active stage. Click any stage directly. No live-data claim or network request occurs.
4. Select POS/Kitchen/Growth. Use Left/Right/Home/End from a focused tab. Only active panel is accessible; following content must not jump during selection.
5. Tab through primary links and FAQ summaries. Enter/Space toggles FAQ; visible focus stays clear. Footer links visit the correct real apps.
6. Emulate `prefers-reduced-motion: reduce`: no directional CTA movement, panel transitions or smooth scroll.
7. Inspect console for errors and verify blocked web-font requests do not prevent interaction or layout.

## Verification performed

- Production build and strict TypeScript completed successfully.
- All 4 Vitest interaction tests passed.
- Real browser at 390×844 and 1440×1000: document width stayed within viewport; screenshots reviewed.
- Real keyboard ArrowRight selected Kitchen; Enter opened native FAQ; Enter opened mobile navigation and Escape closed it/restored trigger focus.
- Browser console error list was empty at inspection.
- SVG names use the shared Icon registry's supported kebab-case names (no emoji or copied icon markup).

See `DESIGN.md` for design and motion contract.
