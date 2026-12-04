import { formatMoney } from "@ros/api-client";

export interface Pad { l: number; r: number; t: number; b: number }
export interface Bar { x: number; y: number; w: number; h: number; value: number; label: string }

/** Round a maximum up to a "nice" axis value (1, 2, 5 × 10^n). */
export function niceMax(max: number): number {
  if (!(max > 0)) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(max)));
  const f = max / p;
  const step = f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10;
  return step * p;
}

/** Lay out vertical bars inside a width×height box. Values are clamped at 0. */
export function barLayout(values: number[], labels: string[], width: number, height: number, pad: Pad = { l: 8, r: 8, t: 12, b: 24 }, gap = 0.3) {
  const max = niceMax(Math.max(0, ...values));
  const innerW = Math.max(0, width - pad.l - pad.r);
  const innerH = Math.max(0, height - pad.t - pad.b);
  const slot = values.length ? innerW / values.length : 0;
  const w = slot * (1 - gap);
  const bars: Bar[] = values.map((v, i) => {
    const h = (Math.max(0, v) / max) * innerH;
    return { x: pad.l + i * slot + (slot - w) / 2, y: pad.t + innerH - h, w, h, value: v, label: labels[i] ?? "" };
  });
  return { bars, max, ticks: [0, max / 2, max] };
}

/** Polyline through the values (same scaling as barLayout). */
export function linePath(values: number[], width: number, height: number, pad: Pad = { l: 8, r: 8, t: 12, b: 24 }) {
  const max = niceMax(Math.max(0, ...values));
  const innerW = Math.max(0, width - pad.l - pad.r);
  const innerH = Math.max(0, height - pad.t - pad.b);
  const points = values.map((v, i) => ({
    x: pad.l + (values.length <= 1 ? innerW / 2 : (i / (values.length - 1)) * innerW),
    y: pad.t + innerH - (Math.max(0, v) / max) * innerH,
  }));
  const d = points.map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(" ");
  return { d, points, max };
}

export function summarize(values: number[]) {
  if (values.length === 0) return { total: 0, mean: 0, peakIndex: -1 };
  const total = values.reduce((a, v) => a + v, 0);
  let peakIndex = 0;
  values.forEach((v, i) => { if (v > values[peakIndex]) peakIndex = i; });
  return { total, mean: total / values.length, peakIndex };
}

export type Metric = "sales_cents" | "orders";
export function formatMetric(metric: Metric, v: number): string {
  return metric === "sales_cents" ? formatMoney(Math.round(v)) : String(Math.round(v));
}

/** Plain-language reading of the back-test error. */
export function mapeQuality(mape: number | undefined | null): { label: string; kind: "ok" | "warn" | "err" } {
  if (mape == null || !Number.isFinite(mape)) return { label: "unknown", kind: "warn" };
  if (mape <= 15) return { label: "good", kind: "ok" };
  if (mape <= 30) return { label: "fair", kind: "warn" };
  return { label: "rough guide only", kind: "err" };
}
