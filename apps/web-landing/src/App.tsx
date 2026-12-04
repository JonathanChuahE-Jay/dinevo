import { useRef, useState, type KeyboardEvent } from 'react';
import { Icon } from '@ros/ui';
import { CUSTOMER_URL, MERCHANT_URL, faqs, products, stages } from './content';

function ArrowLink({ href, children, light = false }: { href: string; children: React.ReactNode; light?: boolean }) {
  return <a className={`button arrow-link${light ? ' button-light' : ''}`} href={href}>{children}<Icon name="arrow-right" size={18} /></a>;
}

function Header() {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  function escapeMenu(event: KeyboardEvent) {
    if (event.key === 'Escape' && open) { setOpen(false); trigger.current?.focus(); }
  }
  return <header className="site-header" onKeyDown={escapeMenu}>
    <a className="wordmark" href="#home" aria-label="Dinevo home">dinevo<span className="brand-dot" /></a>
    <nav className="desktop-nav" aria-label="Main navigation"><a href="#platform">The platform</a><a href="#flow">How it flows</a><a href="#questions">Good questions</a></nav>
    <a className="header-login arrow-link" href={MERCHANT_URL}>Merchant login <Icon name="arrow-right" size={17} /></a>
    <button ref={trigger} className="menu-toggle" aria-expanded={open} aria-controls="mobile-navigation" aria-label={open ? 'Close navigation' : 'Open navigation'} onClick={() => setOpen(!open)}><Icon name={open ? 'x' : 'menu'} size={24} /></button>
    <nav id="mobile-navigation" className={`mobile-nav ${open ? 'is-open' : ''}`} inert={!open} aria-label="Mobile navigation" onClick={() => setOpen(false)}>
      <a href="#platform">The platform</a><a href="#flow">How it flows</a><a href="#questions">Good questions</a><a href={MERCHANT_URL}>Merchant login <Icon name="arrow-right" size={18} /></a>
    </nav>
  </header>;
}

function OrderDemo() {
  const [step, setStep] = useState(0);
  const stage = stages[step];
  return <section id="flow" className="flow-section section-shell" aria-labelledby="flow-title">
    <div className="section-heading"><p className="eyebrow">A SMALL TASTE OF THE BIG PICTURE</p><h2 id="flow-title">Follow the order.<br /><span className="serif">Feel the flow.</span></h2><p>From the first tap to the final handoff.<br />Try a service, one step at a time.</p></div>
    <div className="flow-demo">
      <div className="demo-topline"><span><span className="status-dot" /> INTERACTIVE WALKTHROUGH</span><span>Sample order · not live</span></div>
      <div className="stage-buttons" aria-label="Order stages">{stages.map((item, i) => <button key={item.name} aria-pressed={step === i} onClick={() => setStep(i)}><span className="stage-number">0{i + 1}</span>{item.name}<Icon name={i < step ? 'check' : item.icon} size={19} /></button>)}</div>
      <div className="demo-body">
        <div className="demo-copy" aria-live="polite" aria-atomic="true"><span className="small-icon"><Icon name={stage.icon} size={26} /></span><h3>{stage.heading}</h3><p>{stage.description}</p><button className="button arrow-link" onClick={() => setStep((step + 1) % stages.length)}>{stage.action}<Icon name={step === 2 ? 'repeat' : 'arrow-right'} size={18} /></button></div>
        <div className="receipt"><div className="receipt-top"><span>DINEVO / SAMPLE TICKET</span><Icon name="utensils" size={20} /></div><div className="receipt-title"><strong>Table 04</strong><span>Dine-in</span></div><div className="receipt-rule" /><p><b>1</b> Wild mushroom toast</p><span className="receipt-note">No onions, please</span><p><b>2</b> Iced matcha</p><div className="receipt-rule" /><div className={`receipt-state state-${step}`}><Icon name={stage.icon} size={17} /><span>{stage.status}</span></div><span className="receipt-footer">Made for the handoff.</span></div>
      </div>
    </div>
  </section>;
}

function Platform() {
  const [active, setActive] = useState(0);
  const tabs = useRef<(HTMLButtonElement | null)[]>([]);
  function navigate(event: KeyboardEvent, index: number) {
    let next = index;
    if (event.key === 'ArrowRight') next = (index + 1) % products.length;
    else if (event.key === 'ArrowLeft') next = (index + products.length - 1) % products.length;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = products.length - 1;
    else return;
    event.preventDefault(); setActive(next); tabs.current[next]?.focus();
  }
  return <section id="platform" className="platform section-shell" aria-labelledby="platform-title">
    <div className="platform-heading"><div><p className="eyebrow">ONE CONNECTED RESTAURANT</p><h2 id="platform-title">Different stations.<br /><span className="serif">Same rhythm.</span></h2></div><p>Your front of house, back of house and next chapter.<br />Give every part of your restaurant a place to work.</p></div>
    <div className="product-tabs" role="tablist" aria-label="Explore the platform">{products.map((product, i) => <button key={product.name} ref={node => { tabs.current[i] = node; }} id={`product-tab-${i}`} role="tab" aria-selected={active === i} aria-controls={`product-panel-${i}`} tabIndex={active === i ? 0 : -1} onClick={() => setActive(i)} onKeyDown={event => navigate(event, i)}><Icon name={product.icon} size={21} />{product.name}<span>0{i + 1}</span></button>)}</div>
    <div className="product-panels">{products.map((product, i) => <div key={product.name} className={`product-panel ${active === i ? 'is-active' : ''}`} role="tabpanel" id={`product-panel-${i}`} aria-labelledby={`product-tab-${i}`} inert={active !== i} aria-hidden={active !== i} tabIndex={active === i ? 0 : -1}>
      <div className="product-copy"><p className="eyebrow">{product.eyebrow}</p><h3>{product.title}</h3><p>{product.description}</p><ul>{product.features.map(feature => <li key={feature}><Icon name="check" size={16} />{feature}</li>)}</ul><a className="text-link arrow-link" href={MERCHANT_URL}>Explore the merchant workspace<Icon name="arrow-right" size={18} /></a></div>
      <div className={`product-visual visual-${i}`}><div className="visual-header"><span className="mini-wordmark">dinevo<span> / {product.name}</span></span><Icon name={product.icon} size={20} /></div><p>{product.visualTitle}</p><div className="visual-tiles">{product.tiles.map((tile, index) => <div className={`visual-tile tile-${index}`} key={tile}><Icon name={index === 3 ? 'shopping-bag' : product.icon} size={24} /><span>{tile}</span>{index === 1 && <span className="tile-badge">Selected</span>}</div>)}</div><div className="visual-caption"><Icon name="circle-alert" size={14} />{product.visualCaption} · not a live workspace</div></div>
    </div>)}</div>
  </section>;
}

export function App() {
  return <><a className="skip-link" href="#main">Skip to content</a><div id="home" /><Header /><main id="main">
    <section className="hero section-shell" aria-labelledby="hero-title"><div className="hero-top"><p className="eyebrow"><span className="status-dot" /> RESTAURANT OPERATIONS, IN SYNC.</p><span className="hero-edition">Built around your service.</span></div><h1 id="hero-title">Good food.<br /><span className="hero-second">Better <span className="serif">flow.</span><span className="hero-symbol" aria-hidden="true"><Icon name="arrow-right" size={72} /></span></span></h1><div className="hero-bottom"><p>You bring the flavour.<br />We connect the counter, the kitchen<br className="desktop-break" /> and everything in between.</p><div className="hero-actions"><ArrowLink href={MERCHANT_URL}>Open merchant workspace</ArrowLink><a className="quiet-link" href="#flow">Take a little tour <Icon name="chevron-down" size={16} /></a></div><span className="hero-side-note">LESS FRICTION.<br />MORE HOSPITALITY.</span></div><div className="service-strip"><span><Icon name="layout-dashboard" size={18} /> Front of house</span><Icon name="arrow-right" size={16} /><span><Icon name="chef-hat" size={18} /> Back of house</span><Icon name="arrow-right" size={16} /><span><Icon name="leaf" size={18} /> Room to grow</span><span className="strip-end">All on the same page.</span></div></section>
    <OrderDemo /><Platform />
    <section className="customer-section section-shell" aria-labelledby="customer-title"><div className="customer-icon"><Icon name="receipt" size={56} /></div><div><p className="eyebrow">THE OTHER SIDE OF THE TABLE</p><h2 id="customer-title">A good experience.<br /><span className="serif">Before the first bite.</span></h2><p>A separate space for customers to discover menus and order.<br />Connected to the restaurant. Made for the guest.</p></div><a className="text-link arrow-link" href={CUSTOMER_URL}>Explore customer ordering<Icon name="arrow-right" size={20} /></a></section>
    <section id="questions" className="faq-section section-shell" aria-labelledby="faq-title"><div><p className="eyebrow">A FEW THINGS, EXPLAINED</p><h2 id="faq-title">Good <br /><span className="serif">questions.</span></h2></div><div className="faq-list">{faqs.map(([question, answer]) => <details key={question}><summary>{question}<Icon name="plus" size={20} /></summary><p>{answer}</p></details>)}</div></section>
    <section className="closing section-shell"><p className="eyebrow">YOUR NEXT SERVICE STARTS HERE.</p><h2>Keep the craft.<br /><span className="serif">Find your flow.</span></h2><ArrowLink href={MERCHANT_URL} light>Step into Dinevo</ArrowLink><span className="closing-mark" aria-hidden="true"><Icon name="utensils" size={180} /></span></section>
  </main><footer className="site-footer section-shell"><a className="wordmark" href="#home">dinevo<span className="brand-dot" /></a><p>Good food. Better flow.</p><nav aria-label="Footer navigation"><a href={MERCHANT_URL}>For restaurants <Icon name="arrow-right" size={14} /></a><a href={CUSTOMER_URL}>For customers <Icon name="arrow-right" size={14} /></a></nav><small>© {new Date().getFullYear()} Dinevo <span>Web v0.2.0 · Informational site</span></small></footer></>;
}
