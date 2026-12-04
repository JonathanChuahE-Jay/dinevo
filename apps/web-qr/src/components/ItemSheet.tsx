import { Icon } from "@ros/ui";
import { useMemo, useState } from "react";
import { formatMoney, newId } from "@ros/api-client";
import type { MenuItem, NewLine } from "../lib/types";
import { NOTE_MAX, QTY_MAX, activeGroups, activeVariants, groupBounds, groupHint, previewLineTotal, previewUnitPrice, signedMoney, validateSelection } from "../lib/pricing";
import { Modal } from "./Modal";
import { AllergenLine } from "./Menu";
import { useAction } from "../lib/useAction";

export function ItemSheet({ item, currency, placed, onClose, onAdd }: {
  item: MenuItem; currency: string;
  /** True when the order was already sent: new lines go to the kitchen immediately. */
  placed: boolean;
  onClose: () => void;
  onAdd: (line: NewLine) => Promise<void>;
}) {
  const variants = useMemo(() => activeVariants(item), [item]);
  const groups = useMemo(() => activeGroups(item), [item]);
  const [variantId, setVariantId] = useState<string | null>(variants.length === 1 ? variants[0].id : null);
  const [sel, setSel] = useState<Record<string, string[]>>({});
  const [qty, setQty] = useState(1);
  const [note, setNote] = useState("");
  const { busy, error, run } = useAction();
  const [touched, setTouched] = useState(false);

  const modIds = Object.values(sel).flat();
  const problem = validateSelection(item, variantId, sel);
  const fmt = (c: number) => formatMoney(c, currency);
  const total = previewLineTotal(item, variantId, modIds, qty);

  function toggle(gid: string, mid: string, max: number) {
    setSel((s) => {
      const cur = s[gid] ?? [];
      if (max === 1) return { ...s, [gid]: [mid] };
      if (cur.includes(mid)) return { ...s, [gid]: cur.filter((x) => x !== mid) };
      if (cur.length >= max) return s;
      return { ...s, [gid]: [...cur, mid] };
    });
  }

  async function add() {
    setTouched(true);
    if (problem) return;
    const line: NewLine = { id: newId(), item_id: item.id, qty };
    if (variantId) line.variant_id = variantId;
    if (modIds.length) line.modifier_ids = modIds;
    if (note.trim()) line.note = note.trim();
    const ok = await run(async () => { await onAdd(line); return true; });
    if (ok) onClose();
  }

  return (
    <Modal
      title={item.name}
      onClose={onClose}
      footer={
        <div className="qr-foot-stack">
          {error ? <p className="qr-error" role="alert">{error}</p> : null}
          {touched && problem ? <p className="qr-error" role="alert">{problem}</p> : null}
          <div className="qr-foot-row">
            <div className="qr-stepper" role="group" aria-label="Quantity">
              <button type="button" className="qr-icon-btn" onClick={() => setQty((q) => Math.max(1, q - 1))} disabled={qty <= 1} aria-label="Decrease quantity"><Icon name="minus" size={20} /></button>
              <output aria-live="polite" aria-label={`Quantity ${qty}`}>{qty}</output>
              <button type="button" className="qr-icon-btn" onClick={() => setQty((q) => Math.min(QTY_MAX, q + 1))} disabled={qty >= QTY_MAX} aria-label="Increase quantity"><Icon name="plus" size={20} /></button>
            </div>
            <button type="button" className="qr-btn primary qr-grow" onClick={add} disabled={busy}>
              {busy ? "Adding…" : placed ? `Add & send to kitchen · ${fmt(total)}` : `Add to order · ${fmt(total)}`}
            </button>
          </div>
        </div>
      }
    >
      {item.description ? <p className="qr-item-desc">{item.description}</p> : null}
      <AllergenLine item={item} />
      {placed ? <p className="qr-banner info" role="note">Your order has already been sent. Items you add now go to the kitchen immediately.</p> : null}

      {variants.length > 0 ? (
        <fieldset className="qr-fieldset" aria-describedby="qr-variant-hint">
          <legend>Options <span className="qr-req">Required</span></legend>
          <p id="qr-variant-hint" className="qr-sub">Choose 1</p>
          {variants.map((v) => (
            <label key={v.id} className="qr-choice">
              <input type="radio" name="variant" checked={variantId === v.id} onChange={() => setVariantId(v.id)} />
              <span className="qr-choice-name">{v.name}</span>
              <span className="qr-choice-price">{signedMoney(v.price_delta_cents, fmt)}</span>
            </label>
          ))}
        </fieldset>
      ) : null}

      {groups.map((g) => {
        const { min, max } = groupBounds(g);
        const cur = sel[g.id] ?? [];
        const single = max === 1;
        const hid = `qr-grp-${g.id}`;
        return (
          <fieldset key={g.id} className="qr-fieldset" aria-describedby={hid}>
            <legend>{g.name} {min > 0 ? <span className="qr-req">Required</span> : null}</legend>
            <p id={hid} className="qr-sub">{groupHint(g)}</p>
            {g.modifiers.map((m) => {
              const checked = cur.includes(m.id);
              const full = !single && !checked && cur.length >= max;
              return (
                <label key={m.id} className={`qr-choice ${full ? "dim" : ""}`}>
                  <input
                    type={single ? "radio" : "checkbox"}
                    name={`grp-${g.id}`}
                    checked={checked}
                    disabled={full}
                    onChange={() => toggle(g.id, m.id, max)}
                  />
                  <span className="qr-choice-name">{m.name}</span>
                  <span className="qr-choice-price">{signedMoney(m.price_delta_cents, fmt)}</span>
                </label>
              );
            })}
            {single && min === 0 && cur.length > 0 ? (
              <button type="button" className="qr-link" onClick={() => setSel((s) => ({ ...s, [g.id]: [] }))}>Clear {g.name}</button>
            ) : null}
          </fieldset>
        );
      })}

      <label className="qr-field">
        <span>Note for the kitchen (optional)</span>
        <textarea value={note} maxLength={NOTE_MAX} rows={2} onChange={(e) => setNote(e.target.value)} placeholder="e.g. less spicy" />
        <span className="qr-sub qr-right">{note.length}/{NOTE_MAX}</span>
      </label>
      <p className="qr-sub">Price each: {fmt(previewUnitPrice(item, variantId, modIds))} (final price confirmed by the restaurant)</p>
    </Modal>
  );
}
