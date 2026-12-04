/** The platform must never mint more value than was spent: points_per_rm x point_value_cents <= 100 (cents per RM). */
export function validateRewardRule(pointsPerRm: number, pointValueCents: number): string | null {
  if (!Number.isFinite(pointsPerRm) || !Number.isFinite(pointValueCents)) return "Enter a number for both fields.";
  if (pointsPerRm < 0 || pointValueCents < 0) return "Values cannot be negative.";
  const product = pointsPerRm * pointValueCents;
  // tolerate float noise (e.g. 0.1 x 1000)
  if (product > 100 + 1e-9) return `Points per RM (${pointsPerRm}) × point value (${pointValueCents} cents) = ${+product.toFixed(4)} cents back per RM spent, which is more than the 100 cents (RM1) spent. Lower one of the values so the product is at most 100.`;
  return null;
}

/** Cashback percentage implied by the rule: cents back per RM spent (100 cents) as a % of spend. */
export function rewardPaybackPercent(pointsPerRm: number, pointValueCents: number): number {
  return pointsPerRm * pointValueCents;
}
