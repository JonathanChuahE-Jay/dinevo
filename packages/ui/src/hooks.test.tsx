// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { useLoad } from "./hooks";
import { useEffect } from "react";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
it("restarts a pending initial read on reload and preserves string failures", async () => {
  const node = document.createElement("div"); const root = createRoot(node);
  let calls = 0; let reload: (() => Promise<void>) | undefined;
  function View() {
    const q = useLoad<string>(() => { calls++; return calls === 1 ? new Promise(() => {}) : Promise.reject("read failed"); });
    useEffect(() => { reload = q.reload; }, [q.reload]);
    return <span>{q.error}</span>;
  }
  await act(async () => { root.render(<View />); });
  await act(async () => { await reload?.(); await new Promise(r => setTimeout(r, 40)); });
  expect(calls).toBe(2);
  expect(node.textContent).toBe("read failed");
  await act(async () => root.unmount());
});
it("keeps async loads isolated and reloads on dependency changes", async () => {
  const node = document.createElement("div"); const root = createRoot(node);
  function View({ id }: { id: string }) {
    const q = useLoad(async () => id, [id]);
    return <span>{q.loading ? "loading" : q.data}</span>;
  }
  await act(async () => { root.render(<View id="first" />); await new Promise(r => setTimeout(r, 40)); });
  await act(async () => { await new Promise(r => setTimeout(r, 40)); });
  expect(node.textContent).toBe("first");
  await act(async () => { root.render(<View id="second" />); });
  await act(async () => { await new Promise(r => setTimeout(r, 40)); });
  expect(node.textContent).toBe("second");
  await act(async () => root.unmount());
});
