import { PAYMENT_METHODS, type PaymentMethod } from "../lib/api";
import { Field } from "./ui";

export interface PaymentValue { method: PaymentMethod; reference: string }

export function PaymentFields({ value, onChange }: { value: PaymentValue; onChange: (v: PaymentValue) => void }) {
  return (
    <fieldset className="pay">
      <legend>Pay with</legend>
      <div className="chips" role="radiogroup" aria-label="Payment method">
        {PAYMENT_METHODS.map((m) => (
          <button key={m.code} type="button" role="radio" aria-checked={value.method === m.code}
            className={`chip ${value.method === m.code ? "on" : ""}`} onClick={() => onChange({ ...value, method: m.code })}>{m.label}</button>
        ))}
      </div>
      <Field label="Payment reference (optional)" hint="Provided by your payment app or card gateway when asked.">
        <input value={value.reference} onChange={(e) => onChange({ ...value, reference: e.target.value })} autoComplete="off" />
      </Field>
    </fieldset>
  );
}

export const defaultPayment: PaymentValue = { method: "card", reference: "" };
