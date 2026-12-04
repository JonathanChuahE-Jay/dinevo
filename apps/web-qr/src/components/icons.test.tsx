import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { Icon } from "@ros/ui";
import { AllergenLine } from "./Menu";
import type { MenuItem } from "../lib/types";

describe("QR SVG controls and allergen labels", () => {
  it("renders quantity and dismiss icons as decorative SVG", () => {
    for (const name of ["minus", "plus", "close", "bell", "check"]) {
      const html = renderToStaticMarkup(<button aria-label="Action"><Icon name={name} size={20} /></button>);
      expect(html).toContain("<svg");
      expect(html).toContain('aria-hidden="true"');
      expect(html).toContain('aria-label="Action"');
    }
  });
  it("keeps unknown allergens explicit and declared cross-contact intact", () => {
    const item = { id: "dish", name: "Lunch", price_cents: 1200 } as MenuItem;
    expect(renderToStaticMarkup(<AllergenLine item={item} />)).toContain("not confirmed");
    const declared = { ...item, allergens: { status: "declared", allergens: ["egg"], cross_contact: ["milk"] } } as MenuItem;
    const html = renderToStaticMarkup(<AllergenLine item={declared} />);
    expect(html).toContain("Contains: egg");
    expect(html).toContain("May contain: milk");
    expect(html).not.toMatch(/\bsafe\b/i);
  });
});
