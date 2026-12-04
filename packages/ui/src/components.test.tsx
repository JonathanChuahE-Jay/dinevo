// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { Modal } from "./components";
(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
it("labels the shared modal and closes it on Escape", async () => {
  const node = document.createElement("div"); document.body.append(node); const root = createRoot(node);
  const close = vi.fn();
  await act(async () => { root.render(<Modal title="Edit restaurant" onClose={close}><input aria-label="Name" /></Modal>); });
  expect(document.querySelector('[role="dialog"]')?.getAttribute("aria-modal")).toBe("true");
  await act(async () => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await new Promise(r => setTimeout(r, 240)); });
  expect(close).toHaveBeenCalledOnce();
  await act(async () => root.unmount()); node.remove();
});
it("portals nested confirmations inside their native dialog", async () => {
  const parent = document.createElement("dialog"); document.body.append(parent);
  const button = document.createElement("button"); parent.append(button); button.focus();
  const node = document.createElement("div"); parent.append(node); const root = createRoot(node);
  await act(async () => { root.render(<Modal title="Nested confirmation" onClose={() => {}}><p>Confirm</p></Modal>); });
  expect(parent.querySelector('[role="dialog"]')).not.toBeNull();
  await act(async () => root.unmount()); parent.remove();
});
it("does not dismiss a busy confirmation", async () => {
  const node = document.createElement("div"); document.body.append(node); const root = createRoot(node); const close = vi.fn();
  await act(async () => { root.render(<Modal title="Saving" closeDisabled onClose={close}><p>Working</p></Modal>); });
  await act(async () => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await new Promise(r => setTimeout(r, 240)); });
  expect(close).not.toHaveBeenCalled();
  expect(document.querySelector('[role="dialog"]')).not.toBeNull();
  await act(async () => root.unmount()); node.remove();
});
