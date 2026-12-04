import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError } from "@ros/api-client";
import type { GuestOrder, NewLine, QrInfo, SessionState } from "./lib/types";
import { addLines, currentEpoch, fetchQr, fetchSession, removeLine, submitOrder } from "./lib/guestApi";
import { clearSecret, loadSecret, parseTokenFromPath, saveSecret } from "./lib/storage";
import { errMsg, isNetworkError } from "./lib/errors";
import { setOffline, useOffline } from "./lib/netstatus";
import { usePolling } from "./lib/usePolling";
import { isDraft } from "./lib/order";
import type { MenuItem } from "./lib/types";
import { Header } from "./components/Header";
import { Menu } from "./components/Menu";
import { ItemSheet } from "./components/ItemSheet";
import { CartSheet } from "./components/CartSheet";
import { CartBar } from "./components/CartBar";
import { PaySheet } from "./components/PaySheet";
import { StatusBanner } from "./components/StatusBanner";
import { Notice, type NoticeState } from "./components/Notice";
import { Loading, Message, ThankYou } from "./components/Screens";

const POLL_MS = 4000;

type Load = { s: "loading" } | { s: "error"; invalid: boolean; text: string; network: boolean } | { s: "ready"; info: QrInfo; secret: string };

export function App() {
  const token = parseTokenFromPath(location.pathname);
  if (!token) {
    return (
      <Message title="Scan your table’s QR code">
        <p>Open this page by scanning the QR code on your table to see the menu and order.</p>
      </Message>
    );
  }
  return <Table token={token} />;
}

function Table({ token }: { token: string }) {
  const [load, setLoad] = useState<Load>({ s: "loading" });

  const start = useCallback(async () => {
    setLoad({ s: "loading" });
    try {
      const info = await fetchQr(token);
      // Rejoin the same shared session after a refresh when it is still open.
      let secret = info.session_secret;
      const stored = loadSecret(token);
      if (stored && stored !== secret) {
        try {
          const st = await fetchSession(stored);
          if (st.status === "open") secret = stored;
        } catch (e) { if (isNetworkError(e)) throw e; /* stale secret: use the fresh one */ }
      }
      saveSecret(token, secret);
      setOffline(false);
      setLoad({ s: "ready", info, secret });
    } catch (e) {
      const invalid = e instanceof ApiError && (e.status === 404 || e.status === 410);
      setLoad({ s: "error", invalid, network: isNetworkError(e), text: errMsg(e) });
    }
  }, [token]);

  useEffect(() => { void start(); }, [start]);

  if (load.s === "loading") return <Loading />;
  if (load.s === "error") {
    return load.invalid ? (
      <Message title="This QR code isn’t working">
        <p>This table’s QR code is invalid or has been turned off. Please ask a member of staff for help.</p>
      </Message>
    ) : (
      <Message title={load.network ? "You’re offline" : "Something went wrong"} action={<button type="button" className="qr-btn primary" onClick={() => void start()}>Try again</button>}>
        <p>{load.text}</p>
      </Message>
    );
  }
  return <Session token={token} info={load.info} secret={load.secret} restart={() => { clearSecret(token); void start(); }} />;
}

type Sheet = null | { k: "item"; item: MenuItem } | { k: "cart" } | { k: "pay" };

function Session({ token, info, secret, restart }: { token: string; info: QrInfo; secret: string; restart: () => void }) {
  const [state, setState] = useState<SessionState>({ status: "open", order: null });
  const [sheet, setSheet] = useState<Sheet>(null);
  const [notice, setNotice] = useState<NoticeState | null>(null);
  const [expired, setExpired] = useState(false);
  const offline = useOffline();
  const prevStatus = useRef<string | undefined>(undefined);
  const noticeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  const flash = useCallback((kind: NoticeState["kind"], text: string) => {
    setNotice({ kind, text });
    clearTimeout(noticeTimer.current);
    noticeTimer.current = setTimeout(() => setNotice(null), kind === "error" ? 10000 : 6000);
  }, []);
  useEffect(() => () => clearTimeout(noticeTimer.current), []);

  const poll = useCallback(async () => {
    const epoch = currentEpoch();
    try {
      const st = await fetchSession(secret);
      // A mutation finished while this request was in flight: its snapshot may be stale.
      if (epoch !== currentEpoch()) return;
      setOffline(false);
      setState(st);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) { setExpired(true); return; }
      setOffline(true);
    }
  }, [secret]);

  const refresh = usePolling(poll, POLL_MS, !expired);

  const applyOrder = useCallback((order: GuestOrder) => {
    setState((s) => ({ ...s, order }));
    refresh();
  }, [refresh]);

  // Announce kitchen progress made by anyone at the table.
  const status = state.order?.status;
  useEffect(() => {
    if (prevStatus.current && status && prevStatus.current !== status && status !== "draft") {
      if (status === "ready") flash("ok", "Your order is ready!");
    }
    prevStatus.current = status;
  }, [status, flash]);

  // Sheets that depend on state that vanished (e.g. order removed) should not linger.
  const order = state.order;

  if (expired) {
    return <Message title="Session ended" action={<button type="button" className="qr-btn primary" onClick={restart}>Start again</button>}><p>This table session is no longer available.</p></Message>;
  }
  if (state.status === "closed" || order?.status === "completed") {
    return <ThankYou restaurant={info.restaurant} onScanAgain={restart} />;
  }

  const placed = !!order && !isDraft(order);
  const canOrder = info.accepting_orders !== false;

  async function add(line: NewLine) {
    const o = await addLines(secret, [line]);
    applyOrder(o);
    flash("ok", placed ? "Added and sent to the kitchen." : "Added to the table order.");
  }
  async function remove(lineId: string) {
    const o = await removeLine(secret, lineId);
    if (o) applyOrder(o); else refresh();
  }
  async function submit() {
    const o = await submitOrder(secret);
    applyOrder(o);
    flash("ok", "Sent to the kitchen!");
  }

  return (
    <div className="qr-app">
      <Header restaurant={info.restaurant} branch={info.branch} table={info.table} token={token} secret={secret} onNotice={flash} />
      {offline ? <p className="qr-banner warn qr-offline" role="status">Reconnecting… You may be offline. Your order is saved and will update when you’re back.</p> : null}
      {!canOrder ? <p className="qr-banner warn" role="status">This restaurant isn’t accepting orders right now. Please ask staff.</p> : null}
      <Notice notice={notice} onDismiss={() => setNotice(null)} />
      {placed ? <div className="qr-pad"><StatusBanner order={order} /></div> : null}

      <main className="qr-main">
        <Menu categories={info.menu.categories} items={info.menu.items} currency={info.currency} canOrder={canOrder} onPick={(item) => setSheet({ k: "item", item })} />
      </main>

      <CartBar order={order} currency={info.currency} onOpen={() => setSheet({ k: "cart" })} onPay={() => setSheet({ k: "pay" })} />

      {sheet?.k === "item" ? (
        <ItemSheet item={sheet.item} currency={info.currency} placed={placed} onClose={() => setSheet(null)} onAdd={add} />
      ) : null}
      {sheet?.k === "cart" ? (
        <CartSheet
          order={order}
          currency={info.currency}
          taxLabel={info.tax_label}
          acceptingOrders={canOrder}
          onClose={() => setSheet(null)}
          onRemove={remove}
          onSubmit={async () => { await submit(); }}
          onAddMore={() => setSheet(null)}
          onPay={() => setSheet({ k: "pay" })}
        />
      ) : null}
      {sheet?.k === "pay" && order ? (
        <PaySheet secret={secret} order={order} currency={info.currency} taxLabel={info.tax_label} onClose={() => setSheet(null)} onOrder={applyOrder} />
      ) : null}
    </div>
  );
}
