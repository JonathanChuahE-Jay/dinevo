import { Icon } from "@ros/ui";
import type { ReactNode } from "react";
import { verdictView, type Tone } from "../lib/allergens";

export function Badge({ tone = "neutral", children, title }: { tone?: Tone | "neutral" | "blue" | "gold"; children: ReactNode; title?: string }) {
  return <span className={`badge ${tone}`} title={title}>{children}</span>;
}

/** Allergen verdict. Never uses the word "safe". */
export function VerdictBadge({ verdict, matched, block }: { verdict: unknown; matched?: string[]; block?: boolean }) {
  const v = verdictView(verdict, matched);
  return (
    <span className={`verdict ${v.tone} ${block ? "block" : ""}`} role="note" aria-label={`Allergen info: ${v.label}`}>
      <Icon name={v.icon} size={15} className="verdict-icon" /> {v.label}
    </span>
  );
}

export function SponsoredLabel() {
  return <span className="badge sponsored" title="The restaurant paid to be shown higher in results">Sponsored</span>;
}
