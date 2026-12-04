import { Icon } from "@ros/ui";
import { useProfile } from "../lib/useProfile";
import { ALLERGENS, DIET_TAGS, allergenLabel } from "../lib/allergens";
import { toggleIn } from "../lib/profile";
import { Chips, Disclaimer, Notice, Section } from "../components/ui";
import { BackBar } from "../components/ui";
import { useBack } from "../lib/useRoute";

export function ProfileScreen() {
  const [p, update] = useProfile();
  const back = useBack({ name: "me" });
  return (
    <div className="grid">
      <BackBar title="Allergy & diet profile" onBack={back} />
      <Notice kind="info">Saved on this device only. It filters menus, the assistant and recommendations — it is never shared with restaurants unless you tell them.</Notice>
      <Section title="Allergies I avoid">
        <Chips label="Allergens" items={ALLERGENS} selected={p.allergens} onToggle={(c) => update((x) => ({ ...x, allergens: toggleIn(x.allergens, c) }))} />
        <p className="muted small">{p.allergens.length ? `Avoiding: ${p.allergens.map(allergenLabel).join(", ")}` : "No allergies selected."}</p>
      </Section>
      <Section title="Diet">
        <Chips label="Diet" items={DIET_TAGS} selected={p.diet} onToggle={(c) => update((x) => ({ ...x, diet: toggleIn(x.diet, c) }))} />
      </Section>
      {(p.allergens.length > 0 || p.diet.length > 0) && <button className="link" onClick={() => update(() => ({ allergens: [], diet: [] }))}>Clear profile</button>}
      <div className="card grid">
        <strong>How allergen labels work</strong>
        <span className="verdict green"><Icon name="check" size={15} /> Restaurant declares none of your allergens — always tell staff</span>
        <span className="verdict orange"><Icon name="alert-triangle" size={15} /> May contain traces (cross-contact)</span>
        <span className="verdict red"><Icon name="shield-alert" size={15} /> Contains your allergen</span>
        <span className="verdict amber"><Icon name="circle-help" size={15} /> Not confirmed by restaurant — ask staff</span>
      </div>
      <Disclaimer />
    </div>
  );
}
