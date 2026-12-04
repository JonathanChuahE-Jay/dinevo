import { useCallback, useEffect, useState } from "react";
import { parseHash, toHash, type Route } from "./router";

export function currentRoute(): Route {
  return parseHash(typeof location === "undefined" ? "" : location.hash);
}

export function navigate(to: Route | string, opts: { replace?: boolean } = {}) {
  const hash = typeof to === "string" ? to : toHash(to);
  if (opts.replace) history.replaceState(null, "", hash);
  else if (location.hash !== hash) location.hash = hash;
  window.dispatchEvent(new HashChangeEvent("hashchange"));
}

export function useRoute(): Route {
  const [route, setRoute] = useState<Route>(currentRoute);
  useEffect(() => {
    const on = () => { setRoute(currentRoute()); window.scrollTo?.(0, 0); };
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return route;
}

export function useBack(fallback: Route | string) {
  return useCallback(() => {
    if (history.length > 1) history.back(); else navigate(fallback);
  }, [fallback]);
}
