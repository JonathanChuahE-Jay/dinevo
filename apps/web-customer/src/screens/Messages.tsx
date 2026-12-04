import { useEffect, useRef, useState, type FormEvent } from "react";
import { api } from "../lib/api";
import { useAuth } from "../lib/auth";
import { useAction, useNow, useQuery } from "../lib/hooks";
import { formatDateTime } from "../lib/format";
import { navigate, useBack } from "../lib/useRoute";
import type { Conversation, Message } from "../lib/types";
import { Badge } from "../components/Badge";
import { BackBar, Empty, Field, LoginPrompt, Notice, QueryState } from "../components/ui";

export function MessageRestaurant({ merchantId, branchId, restaurantName }: { merchantId: string; branchId: string; restaurantName: string }) {
  const { guard } = useAuth();
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState("");
  const { busy, error, run } = useAction();
  async function send(e: FormEvent) {
    e.preventDefault();
    const r = await run(() => guard(() => api.post<{ conversation_id: string }>("/customer/conversations", { merchant_id: merchantId, branch_id: branchId, subject, body: body.trim() })));
    if (r) navigate({ name: "messages", id: r.conversation_id });
  }
  return (
    <form className="grid" onSubmit={send}>
      <Notice kind="info">Ask {restaurantName} about opening hours, parking, dietary needs or bookings. Replies appear in your Messages.</Notice>
      <Field label="Subject (optional)"><input value={subject} onChange={(e) => setSubject(e.target.value)} maxLength={200} /></Field>
      <Field label="Message"><textarea required rows={4} value={body} onChange={(e) => setBody(e.target.value)} maxLength={4000} /></Field>
      {error && <Notice kind="error">{error}</Notice>}
      <button className="primary" disabled={busy || !body.trim()}>{busy ? "Sending…" : "Send message"}</button>
    </form>
  );
}

export function MessagesScreen({ id }: { id?: string }) {
  const { user, requireAuth } = useAuth();
  const q = useQuery<Conversation[]>(() => api.get("/customer/conversations"), [], { auth: true });
  if (id) return <Thread id={id} />;
  return (
    <div className="grid">
      <h1>Messages</h1>
      {!user ? <LoginPrompt what="your messages" onLogin={() => void requireAuth().catch(() => {})} /> : <>
        <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
        {!q.loading && !q.error && ((q.data ?? []).length === 0
          ? <Empty title="No conversations yet">Open a restaurant and tap “Message” to start one.</Empty>
          : (q.data ?? []).map((c) => (
            <button key={c.id} className="card list-row" onClick={() => navigate({ name: "messages", id: c.id })}>
              <strong>{c.restaurant}</strong>
              <span className="muted">{c.subject || "Conversation"} · {formatDateTime(c.last_message_at)}</span>
              {c.unread > 0 && <Badge tone="blue">{c.unread} new</Badge>}
            </button>)))}
      </>}
    </div>
  );
}

function Thread({ id }: { id: string }) {
  const back = useBack({ name: "messages" });
  const q = useQuery<Message[]>(() => api.get(`/customer/conversations/${id}`), [id], { auth: true });
  const now = useNow(8000);
  const [text, setText] = useState("");
  const { busy, error, run } = useAction();
  const end = useRef<HTMLDivElement>(null);
  useEffect(() => { void q.reload(); }, [now]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { end.current?.scrollIntoView?.({ block: "end" }); }, [q.data?.length]);
  async function send(e: FormEvent) {
    e.preventDefault();
    const t = text.trim();
    if (!t) return;
    const ok = await run(async () => { await api.post(`/customer/conversations/${id}/messages`, { body: t }); return true; });
    if (ok) { setText(""); await q.reload(); }
  }
  return (
    <div className="grid">
      <BackBar title="Conversation" onBack={back} />
      <QueryState loading={q.loading && !q.data} error={q.error} onRetry={q.reload} />
      <div className="chat" aria-live="polite">
        {(q.data ?? []).map((m) => <div key={m.id} className={`bubble ${m.sender_kind === "customer" ? "me" : "them"}`}>{m.body}<span className="small muted">{formatDateTime(m.created_at)}</span></div>)}
        <div ref={end} />
      </div>
      <form className="row gap" onSubmit={send}>
        <input value={text} onChange={(e) => setText(e.target.value)} placeholder="Write a message" aria-label="Message" maxLength={4000} style={{ flex: 1 }} />
        <button className="primary" disabled={busy || !text.trim()}>Send</button>
      </form>
      {error && <Notice kind="error">{error}</Notice>}
    </div>
  );
}
