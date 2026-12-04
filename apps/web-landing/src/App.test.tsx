// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';

// Shared SVG rendering is covered by @ros/ui; keep this suite about page behavior.
vi.mock('@ros/ui', () => ({ Icon: ({ name }: { name: string }) => <svg aria-hidden="true" data-icon={name} /> }));

let container: HTMLDivElement;
let root: Root;
beforeEach(async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  container = document.createElement('div'); document.body.append(container);
  root = createRoot(container);
  await act(async () => root.render(<App />));
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

function button(text: string) {
  const result = [...container.querySelectorAll('button')].find(node => node.textContent?.includes(text));
  if (!result) throw new Error(`Button not found: ${text}`);
  return result;
}
async function click(node: HTMLElement) { await act(async () => node.click()); }

describe('Dinevo landing interactions', () => {
  it('walks an illustrative order through the kitchen and restarts', async () => {
    expect(container.textContent).toContain('Sample order · not live');
    await click(button('Send to kitchen'));
    expect(container.querySelector('.receipt-state')?.textContent).toBe('Preparing order');
    await click(button('Mark ready'));
    expect(container.querySelector('.receipt-state')?.textContent).toBe('Ready for collection');
    await click(button('Try it again'));
    expect(container.querySelector('.receipt-state')?.textContent).toBe('Order received');
    await click(button('Ready to serve'));
    expect(button('Ready to serve').getAttribute('aria-pressed')).toBe('true');
  });
  it('supports product selection and keyboard tab navigation', async () => {
    const tabs = [...container.querySelectorAll<HTMLButtonElement>('[role=tab]')];
    await click(tabs[1]);
    expect(tabs[1].getAttribute('aria-selected')).toBe('true');
    await act(async () => { tabs[1].dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })); });
    expect(tabs[2].getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(tabs[2]);
    expect(container.querySelector('#product-panel-2')?.getAttribute('aria-hidden')).toBe('false');
    await act(async () => { tabs[2].dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true })); });
    expect(tabs[0].getAttribute('aria-selected')).toBe('true');
  });
  it('opens mobile navigation and closes on Escape or selection', async () => {
    const toggle = container.querySelector<HTMLButtonElement>('.menu-toggle')!;
    await click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    await act(async () => { toggle.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(toggle);
    await click(toggle);
    await click(container.querySelector<HTMLAnchorElement>('#mobile-navigation a')!);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
  });
  it('uses native FAQ disclosures and only real CTA destinations', () => {
    expect(container.querySelectorAll('details summary')).toHaveLength(5);
    const links = [...container.querySelectorAll('a')];
    expect(links.some(link => link.href === 'https://dinevo-merchant.devcraft.my/')).toBe(true);
    expect(links.some(link => link.href === 'https://dinevo.devcraft.my/')).toBe(true);
    expect(links.every(link => link.getAttribute('href')?.startsWith('#') || link.href.startsWith('https://'))).toBe(true);
    expect(container.querySelectorAll('h1')).toHaveLength(1);
    expect(container.querySelectorAll('form')).toHaveLength(0);
  });
});
