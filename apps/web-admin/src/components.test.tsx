import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { Drawer } from "./components";

describe("detail drawer", () => {
  it("uses a named native dialog and an accessible SVG close control", () => {
    const html = renderToStaticMarkup(<Drawer title="Merchant details" onClose={() => {}}><p>Details</p></Drawer>);
    expect(html).toContain('<dialog');
    expect(html).toContain('aria-label="Merchant details"');
    expect(html).toContain('aria-label="Close"');
    expect(html).toContain('<svg');
    expect(html).not.toContain("✕");
    expect(html).toContain("Details");
  });
});
