import { useEffect, useState } from "react";
import { Banner, useSession } from "@ros/ui";
import { Card, CopyBtn, Load, Page, Status, Tag, useApi, useSubmit } from "../../components/kit";
import { DOMAIN_ERRORS } from "../../lib/errors";
import { DOMAIN_STATUS, FONTS, LOCALES, MAX_SECTIONS, SECTION_TYPES, TEMPLATES, addSection, dnsInstructionsText, dnsRecords, domainPayload, moveItem, previewUrl, removeAt, siteFromDraft, sitePayload, type DomainInfo, type SiteForm } from "../../lib/payloads";

export function WebsitePage() {
  const { api } = useSession();
  const site = useApi(() => api.get<{ site: any; url?: string }>("/website"), []);
  return (
    <Page title="Website" intro="A branded site with your live menu, ordering and booking links — kept in sync automatically.">
      <Load q={site}>{(d) => <Editor key={JSON.stringify(d.site?.subdomain)} initial={d.site ? { ...d.site, subdomain: d.site.subdomain } : null} url={d.url} onSaved={site.reload} />}</Load>
      <Domains />
      <Analytics />
    </Page>
  );
}

const BLANK: SiteForm = { subdomain: "", published: false, template: "modern", theme: { primary: "#2563eb", background: "#ffffff", text: "#111827", font: "system" }, sections: [], locales: ["en"], analytics_enabled: true };

function Editor({ initial, url, onSaved }: { initial: SiteForm | null; url?: string; onSaved: () => void }) {
  const { api } = useSession();
  const [f, setF] = useState<SiteForm>(initial ?? BLANK);
  const s = useSubmit();
  const [nonce, setNonce] = useState(0);
  const set = <K extends keyof SiteForm>(k: K, v: SiteForm[K]) => setF((x) => ({ ...x, [k]: v }));
  const prev = previewUrl(f.subdomain, !!initial?.published);
  return (
    <Card title="Site" actions={<>
      <button type="button" disabled={s.busy} onClick={() => s.run(async () => { const d = await api.post<{ draft: any }>("/website/generate"); setF({ ...siteFromDraft(d.draft), subdomain: f.subdomain || d.draft.subdomain || "" }); s.setDone("Draft generated from your profile and menu — review and save."); })}>Generate draft</button>
    </>}>
      <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(sitePayload(f), (p) => api.put("/website", p), "Saved.", () => { setNonce((n) => n + 1); onSaved(); }); }}>
        <div className="form">
          <label>Subdomain<input value={f.subdomain} onChange={(e) => set("subdomain", e.target.value)} required placeholder="my-cafe" /></label>
          <label>Template<select value={f.template} onChange={(e) => set("template", e.target.value as any)}>{TEMPLATES.map((t) => <option key={t}>{t}</option>)}</select></label>
          <label>Font<select value={f.theme.font} onChange={(e) => set("theme", { ...f.theme, font: e.target.value as any })}>{FONTS.map((t) => <option key={t}>{t}</option>)}</select></label>
          {(["primary", "background", "text"] as const).map((k) => <label key={k}>{k}<input type="color" value={f.theme[k]} onChange={(e) => set("theme", { ...f.theme, [k]: e.target.value })} /></label>)}
        </div>
        <div className="chips">{LOCALES.map(([c, l]) => <label key={c}><input type="checkbox" checked={f.locales.includes(c)} onChange={(e) => set("locales", e.target.checked ? [...f.locales, c] : f.locales.filter((x) => x !== c))} />{l}</label>)}</div>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.published} onChange={(e) => set("published", e.target.checked)} style={{ minHeight: 0 }} /> Published (visible to the public)</label>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.analytics_enabled} onChange={(e) => set("analytics_enabled", e.target.checked)} style={{ minHeight: 0 }} /> Count page views (anonymous, no cookies)</label>
        <h4 style={{ margin: 0 }}>Sections ({f.sections.length}/{MAX_SECTIONS})</h4>
        {f.sections.map((sec, i) => (
          <div key={i} className="card grid">
            <div className="row gap wrap"><Tag>{sec.type}</Tag><span className="spacer" />
              <button type="button" className="small" disabled={i === 0} onClick={() => set("sections", moveItem(f.sections, i, i - 1))}>↑</button>
              <button type="button" className="small" disabled={i === f.sections.length - 1} onClick={() => set("sections", moveItem(f.sections, i, i + 1))}>↓</button>
              <button type="button" className="small" onClick={() => set("sections", removeAt(f.sections, i))}>Remove</button></div>
            <input placeholder="Title" value={sec.title} maxLength={120} onChange={(e) => set("sections", f.sections.map((x, k) => (k === i ? { ...x, title: e.target.value } : x)))} />
            {["menu", "reservations", "order"].includes(sec.type) ? <span className="muted small">This section is generated from your live data.</span>
              : <textarea rows={3} placeholder="Text" value={sec.body} maxLength={4000} onChange={(e) => set("sections", f.sections.map((x, k) => (k === i ? { ...x, body: e.target.value } : x)))} />}
          </div>))}
        <div className="row gap wrap">{SECTION_TYPES.map((t) => <button key={t} type="button" className="small" disabled={f.sections.length >= MAX_SECTIONS} onClick={() => set("sections", addSection(f.sections, t))}>+ {t}</button>)}</div>
        <Status error={s.error} done={s.done} />
        <div className="row gap"><button className="primary" disabled={s.busy}>Save site</button>{url && initial?.published && <a href={url} target="_blank" rel="noreferrer">{url}</a>}</div>
      </form>
      {prev && <iframe key={nonce} title="Site preview" src={prev} style={{ width: "100%", height: 420, border: "1px solid var(--line)", borderRadius: 8 }} />}
    </Card>
  );
}

function Domains() {
  const { api } = useSession();
  const list = useApi(() => api.get<(DomainInfo & { id: string })[]>("/website/domains"), []);
  const [d, setD] = useState("");
  const s = useSubmit(DOMAIN_ERRORS);
  return (
    <Card title="Custom domain" actions={<span className="muted small">Connect a domain you already own</span>}>
      <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(domainPayload(d), (p) => api.post("/website/domains", p), "Domain added — follow the DNS steps below.", () => { setD(""); void list.reload(); }); }}>
        <label>Domain<input value={d} onChange={(e) => setD(e.target.value)} placeholder="mycafe.com.my" /></label><button disabled={s.busy}>Add domain</button>
      </form>
      <Status error={s.error} done={s.done} />
      <Load q={list} empty={<p className="muted">No custom domain yet. Your site is available on your free subdomain.</p>}>{(rows) => <>{rows.map((r) => {
        const st = DOMAIN_STATUS[r.status] ?? { label: r.status, kind: "" as const };
        return (
          <div key={r.id} className="card grid">
            <div className="row gap wrap"><b>{r.domain}</b><Tag kind={st.kind}>{st.label}</Tag><span className="spacer" />
              <button className="small" onClick={() => s.run(async () => { await api.post(`/website/domains/${r.id}/verify`); await list.reload(); })}>Verify</button>
              <button className="small" onClick={() => confirm(`Remove ${r.domain}?`) && s.run(async () => { await api.del(`/website/domains/${r.id}`); await list.reload(); })}>Remove</button></div>
            {r.status !== "active" && <table><thead><tr><th>Type</th><th>Host</th><th>Value</th><th /></tr></thead><tbody>{dnsRecords(r).map((x) => <tr key={x.type}><td>{x.type}</td><td><code>{x.host}</code></td><td><code>{x.value}</code></td><td><CopyBtn text={x.value} /></td></tr>)}</tbody></table>}
            {r.status !== "active" && <div className="row gap"><CopyBtn text={dnsInstructionsText(r)} label="Copy all records" />{r.hint && <span className="muted small">{r.hint}</span>}</div>}
          </div>);
      })}</>}</Load>
      <Banner kind="info">Buying a domain through the platform is not available yet.</Banner>
    </Card>
  );
}

function Analytics() {
  const { api } = useSession();
  const q = useApi(() => api.get<{ totals: Record<string, number> }>("/website/analytics"), []);
  useEffect(() => { void q.reload(); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <Card title="Visits — last 30 days"><Load q={q}>{(d) => <div className="row gap wrap">
      {[["view", "Page views"], ["order_click", "Order clicks"], ["reserve_click", "Reserve clicks"]].map(([k, l]) => <div key={k} className="card stat"><span className="muted">{l}</span><b>{d.totals?.[k] ?? 0}</b></div>)}</div>}</Load></Card>
  );
}
