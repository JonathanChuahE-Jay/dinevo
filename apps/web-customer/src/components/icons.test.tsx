import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { VerdictBadge } from "./Badge";
import { BackBar, Chips, StarInput, Stars } from "./ui";

describe("SVG icons retain accessible dining controls", () => {
  it("renders all allergen verdicts as SVG with explicit text, including unknown input", () => {
    for (const verdict of ["contains", "may_contain", "no_declared_allergen", "unknown", "unexpected"]) {
      const html = renderToStaticMarkup(<VerdictBadge verdict={verdict} />);
      expect(html).toContain("<svg");
      expect(html).toContain('aria-hidden="true"');
      expect(html).toContain('aria-label="Allergen info:');
      expect(html).not.toMatch(/[\u26d4\u26a0\u2713]/u);
    }
  });
  it("keeps a spoken rating and SVG stars", () => {
    const html = renderToStaticMarkup(<Stars value={4.5} />);
    expect(html).toContain('aria-label="4.5 out of 5 stars"');
    expect(html.match(/<svg/g)).toHaveLength(5);
    const input = renderToStaticMarkup(<StarInput value={3} onChange={() => {}} />);
    expect(input.match(/role="radio"/g)).toHaveLength(5);
    expect(input).toContain('aria-checked="true"');
    expect(input).not.toContain("\u2605");
  });
  it("keeps selected chips and the back button accessible", () => {
    const chips = renderToStaticMarkup(<Chips items={[{ code: "egg", label: "Egg" }]} selected={["egg"]} onToggle={() => {}} label="Allergies" />);
    expect(chips).toContain('aria-pressed="true"');
    expect(chips).toContain("<svg");
    expect(chips).toContain("Egg");
    const back = renderToStaticMarkup(<BackBar title="Restaurant" onBack={() => {}} />);
    expect(back).toContain('aria-label="Back"');
    expect(back).toContain("<svg");
  });
});
