// The family chat (api/h_chat.go): conversations between the accounts of
// the NAS — the whole family, groups, one to one — with photos and files.
// The list of conversations beside the open one; on a phone they take the
// whole screen in turn. New messages arrive at once (Server-Sent Events,
// /api/chat/events); messages are plain text, shown as text. Voice messages
// and the search of messages: ChatExtras.tsx.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft, Bell, BellOff, Download, FileText, Info, LogOut, MessageCircle, MessagesSquare, Paperclip, Pencil, Plus, Search, Send, Settings, Trash2, Users, X,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx, dateTime } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { chatDay, chatParts, hue, initials, onlyEmoji } from "../lib/chatText";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Popover, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { BrowserPush } from "../components/BrowserPush";
import { MicButton, RecordingBar, SearchResults, uploadVoice, useDebounced, useVoiceRecorder, VoiceMessage } from "./ChatExtras";

interface ChatFile { id: string; name: string; type: string; size: number; voice?: boolean; duration?: number }
interface Message { seq: number; from?: string; time: string; text?: string; file?: ChatFile; transcript?: string; deleted?: boolean }
interface Conversation {
  id: string;
  kind: "family" | "group" | "direct";
  title?: string;
  members: string[];
  owner?: string;
  created: string;
  lastSeq: number;
  lastTime?: string;
  lastFrom?: string;
  preview?: string;
  unread: number;
  muted: boolean;
  readBy: Record<string, number>;
}
interface ChatList {
  conversations: Conversation[]; me: string; unread: number; space: { used: number; limit: number }; fileMb: number;
  voiceMaxSec?: number; transcribe?: boolean;
}
interface People { users: string[]; groups: { name: string; members: string[] }[] }
interface ChatSettings { off: boolean; fileMb: number; quotaMb: number; voiceMaxSec: number; conversations: number; used: number }
interface ChatEvent { type: "message" | "updated" | "deleted" | "read" | "conversation" | "removed"; conv: string; message?: Message; user?: string; seq?: number }

const fileURL = (conv: string, fid: string, download = false) => `/api/chat/conversations/${encodeURIComponent(conv)}/files/${fid}${download ? "?download=1" : ""}`;

/** The name of a conversation as the reader sees it. */
function convName(c: Conversation, me: string): string {
  if (c.kind === "family") return tr("Family");
  if (c.kind === "direct") return c.members.find((m) => m !== me) ?? me;
  return c.title || tr("Group");
}

/** Sends a photo or file (raw body, like the file uploads). */
async function uploadFile(conv: string, f: File): Promise<Message> {
  const res = await fetch(`/api/chat/conversations/${encodeURIComponent(conv)}/files?name=${encodeURIComponent(f.name)}`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as Message;
}

function Avatar({ name, size = 36, group }: { name: string; size?: number; group?: "family" | "group" }) {
  const h = hue(name);
  return (
    <span aria-hidden className="inline-flex shrink-0 items-center justify-center rounded-full font-semibold text-white"
      style={{ width: size, height: size, fontSize: size * 0.38, background: `linear-gradient(135deg, hsl(${h} 70% 55%), hsl(${(h + 40) % 360} 70% 42%))` }}>
      {group ? <Users size={size * 0.5} /> : initials(name)}
    </span>
  );
}

const time = (iso: string) => new Date(iso).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" });

function dayLabel(iso: string): string {
  const d = chatDay(iso);
  const now = new Date();
  if (d === chatDay(now.toISOString())) return tr("Today");
  if (d === chatDay(new Date(now.getTime() - 86400000).toISOString())) return tr("Yesterday");
  return new Date(iso).toLocaleDateString(locale, { weekday: "long", day: "numeric", month: "long", year: new Date(iso).getFullYear() === now.getFullYear() ? undefined : "numeric" });
}

function listTime(iso?: string): string {
  if (!iso) return "";
  return chatDay(iso) === chatDay(new Date().toISOString()) ? time(iso) : new Date(iso).toLocaleDateString(locale, { day: "numeric", month: "short" });
}

/* ---------- Live updates ---------- */

/** Listens to /api/chat/events while the page is open; calls onEvent for
 *  each event and onReconnect when the stream comes back after a cut (the
 *  page then reloads what it may have missed). */
function useChatEvents(onEvent: (e: ChatEvent) => void, onReconnect: () => void, enabled: boolean) {
  const ev = useRef(onEvent);
  const rc = useRef(onReconnect);
  ev.current = onEvent;
  rc.current = onReconnect;
  const [live, setLive] = useState(false);
  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") return;
    let first = true;
    const es = new EventSource("/api/chat/events");
    es.addEventListener("hello", () => {
      setLive(true);
      if (!first) rc.current();
      first = false;
    });
    es.onmessage = (m) => {
      try { ev.current(JSON.parse(m.data) as ChatEvent); } catch { /* ignored */ }
    };
    es.onerror = () => setLive(false);
    return () => es.close();
  }, [enabled]);
  return live;
}

/* ---------- One message ---------- */

function FileView({ conv, f, mine }: { conv: string; f: ChatFile; mine: boolean }) {
  const [broken, setBroken] = useState(false);
  if (broken) return <span className="text-[12.5px] italic opacity-80">{tr("This file is no longer available.")}</span>;
  if (/^image\/(png|jpeg|gif|webp)$/.test(f.type)) {
    return (
      <a href={fileURL(conv, f.id)} target="_blank" rel="noopener noreferrer" className="block">
        <img src={fileURL(conv, f.id)} alt={f.name} loading="lazy" onError={() => setBroken(true)} className="max-h-[320px] max-w-full rounded-lg object-contain" />
      </a>
    );
  }
  if (/^video\/(mp4|webm)$/.test(f.type)) return <video src={fileURL(conv, f.id)} controls preload="metadata" className="max-h-[320px] max-w-full rounded-lg" onError={() => setBroken(true)} />;
  if (/^audio\//.test(f.type)) return <audio src={fileURL(conv, f.id)} controls preload="metadata" className="max-w-full" onError={() => setBroken(true)} />;
  return (
    <a href={fileURL(conv, f.id, true)} className={cx("flex items-center gap-2.5 rounded-lg px-2.5 py-2", mine ? "bg-white/15" : "bg-panel")} download={f.name}>
      <FileText size={22} className="shrink-0" />
      <span className="min-w-0">
        <span className="block truncate text-[13px] font-medium">{f.name}</span>
        <span className="block text-[11.5px] opacity-75">{bytes(f.size)}</span>
      </span>
      <Download size={16} className="ml-auto shrink-0 opacity-75" />
    </a>
  );
}

function Text({ text }: { text: string }) {
  const big = onlyEmoji(text);
  return (
    <span className={cx("whitespace-pre-wrap break-words [overflow-wrap:anywhere]", big && "text-[30px] leading-tight")}>
      {chatParts(text).map((p, k) => p.t === "text" ? p.v : <a key={k} href={p.href} target="_blank" rel="noopener noreferrer nofollow" className="underline underline-offset-2">{p.v}</a>)}
    </span>
  );
}

function Bubble({ m, conv, mine, showName, onDelete, canTranscribe, onUpdated, found }: {
  m: Message; conv: string; mine: boolean; showName: boolean; onDelete: () => void;
  canTranscribe: boolean; onUpdated: (m: Message) => void; found?: boolean;
}) {
  const [menu, setMenu] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  if (m.deleted) {
    return (
      <div className={cx("flex", mine ? "justify-end" : "justify-start")}>
        <span className="rounded-2xl border border-dashed border-line px-3 py-1.5 text-[12.5px] italic text-muted">{tr("Message deleted")}</span>
      </div>
    );
  }
  return (
    <div className={cx("group flex items-end gap-2", mine ? "justify-end" : "justify-start")}>
      {!mine && (showName ? <Avatar name={m.from ?? "?"} size={28} /> : <span className="w-7 shrink-0" />)}
      <div className={cx("max-w-[78%] sm:max-w-[65%]", mine && "order-2")}>
        {showName && !mine && <div className="mb-0.5 ml-1 text-[11.5px] font-medium text-muted">{m.from}</div>}
        <div className={cx("rounded-2xl px-3 py-2 text-[14px] leading-snug shadow-sm transition-shadow", mine ? "rounded-br-md bg-accent text-white" : "rounded-bl-md bg-panel-2 text-fg", found && "ring-2 ring-warn ring-offset-2 ring-offset-panel")}>
          {m.file?.voice ? <VoiceMessage conv={conv} m={m} mine={mine} canTranscribe={canTranscribe} onUpdated={onUpdated} />
            : m.file && <FileView conv={conv} f={m.file} mine={mine} />}
          {m.text && <Text text={m.text} />}
          <span className={cx("mt-0.5 block text-right text-[10.5px]", mine ? "text-white/75" : "text-muted")} title={dateTime(m.time)}>{time(m.time)}</span>
        </div>
      </div>
      {mine && (
        <div className="order-1 self-center opacity-100 sm:opacity-0 sm:group-hover:opacity-100 sm:focus-within:opacity-100">
          <span ref={ref} className="inline-flex"><IconButton title={tr("Delete this message")} onClick={() => setMenu(true)}><Trash2 size={14} /></IconButton></span>
          {menu && (
            <Popover anchor={ref} onClose={() => setMenu(false)} align="right" label={tr("Delete this message")}>
              <div className="w-60 p-3 text-[13px]">
                <p>{tr("Delete this message for everyone?")}</p>
                <div className="mt-3 flex justify-end gap-2">
                  <Button size="sm" onClick={() => setMenu(false)}>{tr("Cancel")}</Button>
                  <Button size="sm" variant="danger" onClick={() => { setMenu(false); onDelete(); }}>{tr("Delete")}</Button>
                </div>
              </div>
            </Popover>
          )}
        </div>
      )}
    </div>
  );
}

/* ---------- The open conversation ---------- */

function ConversationView({ conv, me, fileMb, voiceMaxSec, canTranscribe, focus, onBack, onGone, incoming, convName: nameOf }: {
  conv: Conversation; me: string; fileMb: number; voiceMaxSec: number; canTranscribe: boolean;
  // focus: a message to show (a search result), n changes at each request.
  focus: { seq: number; n: number } | null;
  onBack: () => void; onGone: () => void; convName: (id: string) => string;
  incoming: { seq: number; e: ChatEvent | null; reconnect: number };
}) {
  const qc = useQueryClient();
  const { toast, confirm } = useUI();
  const [msgs, setMsgs] = useState<Message[]>([]);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadErr, setLoadErr] = useState<unknown>(null);
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [uploads, setUploads] = useState(0);
  const [menu, setMenu] = useState(false);
  const [edit, setEdit] = useState(false);
  const [push, setPush] = useState(false);
  const menuRef = useRef<HTMLSpanElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const textRef = useRef<HTMLTextAreaElement>(null);
  const stick = useRef(true); // keep the view at the bottom while it is there
  const keepFrom = useRef<number | null>(null); // scroll height before older messages came in
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState("");
  const q = useDebounced(query);
  // The message to bring into view (a search result) and the one lit up.
  const [want, setWant] = useState<number | null>(focus?.seq ?? null);
  const [found, setFound] = useState<number | null>(null);
  useEffect(() => { if (focus) setWant(focus.seq); }, [focus]);

  const lastSeq = msgs.length ? msgs[msgs.length - 1].seq : 0;
  const last = useRef(0);
  last.current = lastSeq;

  const markRead = useCallback((seq: number) => {
    if (seq <= 0 || document.visibilityState !== "visible") return;
    void api.put(`/api/chat/conversations/${encodeURIComponent(conv.id)}/read`, { seq }).then(() => qc.invalidateQueries({ queryKey: ["chat"] })).catch(() => {});
  }, [conv.id, qc]);

  // First page.
  useEffect(() => {
    let off = false;
    setLoading(true);
    setMsgs([]);
    stick.current = want === null;
    api.get<{ messages: Message[]; more: boolean }>(`/api/chat/conversations/${encodeURIComponent(conv.id)}/messages`)
      .then((r) => { if (!off) { setMsgs(r.messages); setMore(r.more); setLoadErr(null); } })
      .catch((e) => { if (!off) { setLoadErr(e); if (e instanceof ApiError && e.status === 404) onGone(); } })
      .finally(() => { if (!off) setLoading(false); });
    return () => { off = true; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conv.id]);

  // Read up to the last message while it is shown.
  useEffect(() => { if (lastSeq > 0 && conv.unread > 0) markRead(lastSeq); }, [lastSeq, conv.unread, markRead]);
  useEffect(() => {
    const f = () => { if (document.visibilityState === "visible") markRead(last.current); };
    document.addEventListener("visibilitychange", f);
    return () => document.removeEventListener("visibilitychange", f);
  }, [markRead]);

  // Live events of this conversation.
  useEffect(() => {
    const e = incoming.e;
    if (!e || e.conv !== conv.id) return;
    if (e.type === "message" && e.message) {
      const m = e.message;
      setMsgs((cur) => cur.some((x) => x.seq === m.seq) ? cur : [...cur, m].sort((a, b) => a.seq - b.seq));
    } else if (e.type === "updated" && e.message) {
      const m = e.message;
      setMsgs((cur) => cur.map((x) => x.seq === m.seq ? m : x));
    } else if (e.type === "deleted" && e.seq) {
      setMsgs((cur) => cur.map((x) => x.seq === e.seq ? { seq: x.seq, from: x.from, time: x.time, deleted: true } : x));
    } else if (e.type === "removed") {
      onGone();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [incoming.seq]);

  // Back after a cut: what came meanwhile.
  useEffect(() => {
    if (!incoming.reconnect) return;
    api.get<{ messages: Message[] }>(`/api/chat/conversations/${encodeURIComponent(conv.id)}/messages?after=${last.current}`)
      .then((r) => setMsgs((cur) => {
        const seen = new Set(cur.map((x) => x.seq));
        return [...cur, ...r.messages.filter((x) => !seen.has(x.seq))].sort((a, b) => a.seq - b.seq);
      }))
      .catch((e) => { if (e instanceof ApiError && e.status === 404) onGone(); });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [incoming.reconnect]);

  // Scrolling: to the bottom for new messages (when it was there), kept in
  // place when older ones are added above.
  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el) return;
    if (keepFrom.current !== null) {
      el.scrollTop = el.scrollHeight - keepFrom.current;
      keepFrom.current = null;
    } else if (stick.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [msgs]);

  const older = async (limit?: number) => {
    if (!msgs.length) return;
    try {
      const r = await api.get<{ messages: Message[]; more: boolean }>(`/api/chat/conversations/${encodeURIComponent(conv.id)}/messages?before=${msgs[0].seq}${limit ? `&limit=${limit}` : ""}`);
      keepFrom.current = scroller.current ? scroller.current.scrollHeight - scroller.current.scrollTop : null;
      setMsgs((cur) => [...r.messages.filter((x) => !cur.some((c) => c.seq === x.seq)), ...cur]);
      setMore(r.more);
    } catch (e) {
      setWant(null);
      toast(srv((e as Error).message), "error");
    }
  };

  // A message to show: earlier pages are loaded until it is there, then it
  // is scrolled to and lit up for a moment.
  const fetching = useRef(false);
  useEffect(() => {
    if (want === null || loading) return;
    if (msgs.some((m) => m.seq === want)) {
      stick.current = false;
      const id = window.requestAnimationFrame(() => {
        document.getElementById(`chat-msg-${want}`)?.scrollIntoView({ block: "center" });
        setFound(want);
        setWant(null);
      });
      return () => window.cancelAnimationFrame(id);
    }
    if (more && msgs.length && msgs[0].seq > want && !fetching.current) {
      fetching.current = true;
      void older(200).finally(() => { fetching.current = false; });
    } else if (!more || !msgs.length || msgs[0].seq <= want) {
      setWant(null); // deleted meanwhile
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [want, msgs, loading, more]);
  useEffect(() => {
    if (found === null) return;
    const id = window.setTimeout(() => setFound(null), 2500);
    return () => window.clearTimeout(id);
  }, [found]);

  const updated = (m: Message) => setMsgs((cur) => cur.map((x) => x.seq === m.seq ? m : x));

  const voice = useVoiceRecorder(voiceMaxSec, (blob, seconds) => {
    setUploads((n) => n + 1);
    void uploadVoice(conv.id, blob, seconds)
      .then((m) => {
        stick.current = true;
        setMsgs((cur) => cur.some((x) => x.seq === m.seq) ? cur : [...cur, m as Message].sort((a, b) => a.seq - b.seq));
        void qc.invalidateQueries({ queryKey: ["chat"] });
      })
      .catch((e) => toast(srv((e as Error).message), "error"))
      .finally(() => setUploads((n) => n - 1));
  }, (msg) => toast(msg, "error"));

  const send = async () => {
    const t = text.trim();
    if (!t || sending) return;
    setSending(true);
    try {
      const m = await api.post<Message>(`/api/chat/conversations/${encodeURIComponent(conv.id)}/messages`, { text: t });
      stick.current = true;
      setMsgs((cur) => cur.some((x) => x.seq === m.seq) ? cur : [...cur, m].sort((a, b) => a.seq - b.seq));
      setText("");
      void qc.invalidateQueries({ queryKey: ["chat"] });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setSending(false);
      textRef.current?.focus();
    }
  };

  const sendFiles = async (files: File[]) => {
    for (const f of files) {
      if (f.size > fileMb * 1024 * 1024) {
        toast(tr("{0} is too large ({1} MB at most).", f.name, fileMb), "error");
        continue;
      }
      setUploads((n) => n + 1);
      try {
        const m = await uploadFile(conv.id, f);
        stick.current = true;
        setMsgs((cur) => cur.some((x) => x.seq === m.seq) ? cur : [...cur, m].sort((a, b) => a.seq - b.seq));
      } catch (e) {
        toast(`${f.name}: ${srv((e as Error).message)}`, "error");
      } finally {
        setUploads((n) => n - 1);
      }
    }
    void qc.invalidateQueries({ queryKey: ["chat"] });
  };

  const del = async (seq: number) => {
    try {
      await api.del(`/api/chat/conversations/${encodeURIComponent(conv.id)}/messages/${seq}`);
      setMsgs((cur) => cur.map((x) => x.seq === seq ? { seq: x.seq, from: x.from, time: x.time, deleted: true } : x));
      void qc.invalidateQueries({ queryKey: ["chat"] });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };

  const mute = async (muted: boolean) => {
    setMenu(false);
    try {
      await api.put(`/api/chat/conversations/${encodeURIComponent(conv.id)}/mute`, { muted });
      toast(muted ? tr("Notifications turned off for this conversation") : tr("Notifications turned on for this conversation"));
      void qc.invalidateQueries({ queryKey: ["chat"] });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };

  const leave = async () => {
    setMenu(false);
    if (!(await confirm({ title: tr("Leave the conversation"), text: tr("You will no longer receive its messages. The others keep the conversation."), confirm: tr("Leave"), danger: true }))) return;
    try {
      await api.post(`/api/chat/conversations/${encodeURIComponent(conv.id)}/leave`);
      onGone();
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };

  const remove = async () => {
    setMenu(false);
    if (!(await confirm({ title: tr("Delete the conversation"), text: tr("Its messages, photos and files are deleted for everyone. This cannot be undone."), confirm: tr("Delete"), danger: true }))) return;
    try {
      await api.del(`/api/chat/conversations/${encodeURIComponent(conv.id)}`);
      onGone();
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };

  // "Seen": under my last message, who read up to it.
  const myLast = [...msgs].reverse().find((m) => m.from === me && !m.deleted);
  const seenBy = myLast ? Object.entries(conv.readBy).filter(([, s]) => s >= myLast.seq).map(([u]) => u) : [];
  const name = convName(conv, me);
  const owner = conv.kind === "group" && conv.owner === me;
  const coarse = typeof window !== "undefined" && window.matchMedia?.("(pointer: coarse)").matches;

  const items: ReactNode[] = [];
  let day = "";
  msgs.forEach((m, i) => {
    const d = chatDay(m.time);
    if (d !== day) {
      day = d;
      items.push(<div key={"d" + d} className="my-3 flex justify-center"><span className="rounded-full bg-panel-2 px-3 py-1 text-[11.5px] text-muted first-letter:uppercase">{dayLabel(m.time)}</span></div>);
    }
    const prev = msgs[i - 1];
    const showName = conv.kind !== "direct" && (!prev || prev.from !== m.from || chatDay(prev.time) !== d || prev.deleted === true);
    items.push(<div key={m.seq} id={`chat-msg-${m.seq}`} className={cx(prev && prev.from === m.from ? "mt-0.5" : "mt-2.5")}><Bubble m={m} conv={conv.id} mine={m.from === me} showName={showName} onDelete={() => del(m.seq)} canTranscribe={canTranscribe} onUpdated={updated} found={found === m.seq} /></div>);
    if (myLast && m.seq === myLast.seq && seenBy.length > 0) {
      items.push(<div key="seen" className="mt-0.5 text-right text-[11px] text-muted">{conv.kind === "direct" ? tr("Seen") : tr("Seen by {0}", seenBy.join(", "))}</div>);
    }
  });

  return (
    <div className="flex min-h-0 flex-1 flex-col"
      onDragOver={(e) => { if (e.dataTransfer.types.includes("Files")) e.preventDefault(); }}
      onDrop={(e) => { if (e.dataTransfer.files.length) { e.preventDefault(); void sendFiles([...e.dataTransfer.files]); } }}>
      <div className="flex items-center gap-2 border-b border-line px-2 py-2 sm:px-3">
        <IconButton title={tr("Back to the conversations")} className="lg:hidden" onClick={onBack}><ArrowLeft size={18} /></IconButton>
        <Avatar name={name} size={34} group={conv.kind === "direct" ? undefined : conv.kind} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 truncate text-[14.5px] font-semibold">{name}{conv.muted && <BellOff size={13} className="text-muted" aria-label={tr("Notifications off")} />}</div>
          <div className="truncate text-[12px] text-muted">{conv.kind === "direct" ? tr("Private conversation") : trn(conv.members.length, "{0} person", "{0} people", conv.members.length) + " · " + conv.members.join(", ")}</div>
        </div>
        <IconButton title={tr("Search in this conversation")} aria-pressed={searching} onClick={() => { setSearching((v) => !v); setQuery(""); }}><Search size={18} /></IconButton>
        <span ref={menuRef} className="inline-flex"><IconButton title={tr("Conversation options")} onClick={() => setMenu(true)}><Info size={18} /></IconButton></span>
        {menu && (
          <Popover anchor={menuRef} onClose={() => setMenu(false)} align="right" label={tr("Conversation options")}>
            <div className="w-64 py-1 text-[13.5px]">
              {conv.muted
                ? <button type="button" role="menuitem" className="flex w-full items-center gap-2 px-3 py-2 hover:bg-panel-2" onClick={() => mute(false)}><Bell size={15} />{tr("Turn notifications on")}</button>
                : <button type="button" role="menuitem" className="flex w-full items-center gap-2 px-3 py-2 hover:bg-panel-2" onClick={() => mute(true)}><BellOff size={15} />{tr("Turn notifications off")}</button>}
              <button type="button" role="menuitem" className="flex w-full items-center gap-2 px-3 py-2 hover:bg-panel-2" onClick={() => { setMenu(false); setPush(true); }}><Bell size={15} />{tr("Notifications on this device")}</button>
              {owner && <button type="button" role="menuitem" className="flex w-full items-center gap-2 px-3 py-2 hover:bg-panel-2" onClick={() => { setMenu(false); setEdit(true); }}><Pencil size={15} />{tr("Name and people")}</button>}
              {conv.kind === "group" && <button type="button" role="menuitem" className="flex w-full items-center gap-2 px-3 py-2 hover:bg-panel-2" onClick={leave}><LogOut size={15} />{tr("Leave the conversation")}</button>}
              {owner && <button type="button" role="menuitem" className="flex w-full items-center gap-2 px-3 py-2 text-danger hover:bg-panel-2" onClick={remove}><Trash2 size={15} />{tr("Delete the conversation")}</button>}
            </div>
          </Popover>
        )}
      </div>

      {searching && (
        <div className="border-b border-line">
          <div className="flex items-center gap-2 px-2 py-2 sm:px-3">
            <Search size={16} className="shrink-0 text-muted" aria-hidden />
            <input autoFocus type="search" value={query} maxLength={200} aria-label={tr("Search in this conversation")} placeholder={tr("Search in this conversation")}
              className="min-w-0 flex-1 bg-transparent text-[14px] outline-none" onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Escape") { setSearching(false); setQuery(""); } }} />
            <IconButton title={tr("Close the search")} onClick={() => { setSearching(false); setQuery(""); }}><X size={16} /></IconButton>
          </div>
          {q.trim() && (
            <div className="max-h-[40vh] overflow-y-auto border-t border-line/60">
              <SearchResults q={q} conv={conv.id} me={me} convName={nameOf} onOpen={(_, seq) => { setSearching(false); setQuery(""); setWant(seq); }} />
            </div>
          )}
        </div>
      )}

      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto px-2 py-2 sm:px-4" role="log" aria-live="polite" aria-label={tr("Messages")}
        onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
        {loading ? <Spinner /> : loadErr ? <ErrorBox error={loadErr} /> : (
          <>
            {more && <div className="my-2 flex justify-center"><Button size="sm" onClick={() => void older()}>{tr("Earlier messages")}</Button></div>}
            {msgs.length === 0 && (
              <Empty icon={<MessageCircle />} title={tr("No message yet")} text={conv.kind === "family" ? tr("Everyone with an account on the NAS reads this conversation. Say hello!") : tr("Write the first message below.")} />
            )}
            {items}
          </>
        )}
      </div>

      <div className="border-t border-line p-2 pb-[max(0.5rem,env(safe-area-inset-bottom))]">
        {uploads > 0 && <div className="mb-1.5 flex items-center gap-2 px-1 text-[12px] text-muted"><Spinner />{trn(uploads, "Sending {0} file…", "Sending {0} files…", uploads)}</div>}
        {voice.recording ? (
          <RecordingBar elapsed={voice.elapsed} maxSec={voiceMaxSec} onCancel={() => voice.stop(false)} onSend={() => voice.stop(true)} />
        ) : (
        <div className="flex items-end gap-1.5">
          <input ref={fileInput} type="file" multiple hidden onChange={(e) => { const fs = [...(e.target.files ?? [])]; e.target.value = ""; void sendFiles(fs); }} />
          <IconButton title={tr("Send a photo or file")} onClick={() => fileInput.current?.click()}><Paperclip size={18} /></IconButton>
          <textarea ref={textRef} rows={1} value={text} maxLength={4000} aria-label={tr("Your message")} placeholder={tr("Write a message")}
            className="max-h-40 min-h-[40px] flex-1 resize-none rounded-2xl border border-line bg-panel-2 px-3.5 py-2 text-[14px] outline-none focus:border-accent"
            style={{ height: Math.min(160, 40 + Math.max(0, text.split("\n").length - 1) * 20) }}
            onChange={(e) => setText(e.target.value)}
            onPaste={(e) => { const fs = [...e.clipboardData.files]; if (fs.length) { e.preventDefault(); void sendFiles(fs); } }}
            onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey && !coarse && !e.nativeEvent.isComposing) { e.preventDefault(); void send(); } }} />
          {text.trim() || sending
            ? <Button variant="primary" className="h-10 rounded-full px-3" aria-label={tr("Send")} title={tr("Send")} loading={sending} disabled={!text.trim()} onClick={send}><Send size={17} /></Button>
            : <MicButton onClick={() => void voice.start()} />}
        </div>
        )}
      </div>

      {edit && <GroupModal me={me} conv={conv} onClose={() => setEdit(false)} onDone={() => { setEdit(false); void qc.invalidateQueries({ queryKey: ["chat"] }); }} />}
      {push && (
        <Modal open onClose={() => setPush(false)} title={tr("Notifications on this device")} footer={<Button onClick={() => setPush(false)}>{tr("Close")}</Button>}>
          <p className="mb-3 text-[13px] text-muted">{tr("Turned on, this browser shows a notification for new messages while the chat is closed. On a phone, add StrataOS to the home screen first.")}</p>
          <BrowserPush />
        </Modal>
      )}
    </div>
  );
}

/* ---------- New conversation / group members ---------- */

function PeoplePicker({ people, value, onChange }: { people: People; value: string[]; onChange: (v: string[]) => void }) {
  const toggle = (u: string, on: boolean) => onChange(on ? [...new Set([...value, u])] : value.filter((x) => x !== u));
  return (
    <div className="space-y-3">
      {people.groups.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {people.groups.map((g) => (
            <Button key={g.name} size="sm" icon={<Users size={14} />} onClick={() => onChange([...new Set([...value, ...g.members])])}>{tr("Add the group {0}", g.name)}</Button>
          ))}
        </div>
      )}
      <div className="max-h-64 space-y-1 overflow-y-auto rounded-lg border border-line p-2">
        {people.users.length === 0 ? <p className="p-2 text-[13px] text-muted">{tr("There is no other account on the NAS yet.")}</p> : people.users.map((u) => (
          <div key={u} className="flex items-center gap-2"><Avatar name={u} size={24} /><Checkbox checked={value.includes(u)} onChange={(on) => toggle(u, on)} label={u} /></div>
        ))}
      </div>
    </div>
  );
}

function GroupModal({ me, conv, onClose, onDone }: { me: string; conv?: Conversation; onClose: () => void; onDone: (c: Conversation) => void }) {
  const people = useQuery({ queryKey: ["chat-people"], queryFn: () => api.get<People>("/api/chat/people") });
  const [title, setTitle] = useState(conv?.title ?? "");
  const [members, setMembers] = useState<string[]>(conv ? conv.members.filter((m) => m !== me) : []);
  const save = useAction(() => conv
    ? api.put<Conversation>(`/api/chat/conversations/${encodeURIComponent(conv.id)}`, { title, members })
    : api.post<Conversation>("/api/chat/conversations", { title, members }), { onDone });
  return (
    <Modal open onClose={onClose} title={conv ? tr("Name and people") : tr("New group")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!title.trim() || members.length === 0} onClick={() => save.mutate()}>{conv ? tr("Save") : tr("Create")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Name of the conversation")}><Input value={title} maxLength={80} placeholder={tr("For example: Cousins, Holidays 2027")} onChange={(e) => setTitle(e.target.value)} autoFocus /></Field>
        <Field label={tr("People")}>{people.data ? <PeoplePicker people={people.data} value={members} onChange={setMembers} /> : <ErrorBox error={people.error} />}</Field>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

function NewModal({ me, onClose, onOpen }: { me: string; onClose: () => void; onOpen: (c: Conversation) => void }) {
  const [tab, setTab] = useState<"direct" | "group">("direct");
  const people = useQuery({ queryKey: ["chat-people"], queryFn: () => api.get<People>("/api/chat/people") });
  const direct = useAction((user: string) => api.post<Conversation>("/api/chat/direct", { user }), { onDone: onOpen });
  if (tab === "group") return <GroupModal me={me} onClose={onClose} onDone={onOpen} />;
  return (
    <Modal open onClose={onClose} title={tr("New conversation")} footer={<Button onClick={onClose}>{tr("Cancel")}</Button>}>
      <Tabs tabs={[{ id: "direct", label: tr("With one person") }, { id: "group", label: tr("Group") }]} value={tab} onChange={setTab} />
      <div className="mt-3 space-y-1">
        {!people.data ? (people.error ? <ErrorBox error={people.error} /> : <Spinner />) : people.data.users.length === 0 ? (
          <p className="text-[13px] text-muted">{tr("There is no other account on the NAS yet.")}</p>
        ) : people.data.users.map((u) => (
          <button key={u} type="button" disabled={direct.isPending} onClick={() => direct.mutate(u)} className="flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left hover:bg-panel-2">
            <Avatar name={u} size={32} /><span className="text-[14px]">{u}</span>
          </button>
        ))}
        <ErrorBox error={direct.error} />
      </div>
    </Modal>
  );
}

/* ---------- Administrator settings ---------- */

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["chat-settings"], queryFn: () => api.get<ChatSettings>("/api/chat/settings") });
  const [f, setF] = useState<ChatSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/chat/settings", { off: f!.off, fileMb: f!.fileMb, quotaMb: f!.quotaMb, voiceMaxSec: f!.voiceMaxSec }), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Chat settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("Chat turned on")} hint={tr("Turned off, it leaves everyone's menus; the conversations are kept.")} />
          <Field label={tr("Largest photo or file (MB)")}>
            <Input type="number" min={1} max={2048} value={f.fileMb} onChange={(e) => setF({ ...f, fileMb: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Space for the photos and files each account sends (MB)")}>
            <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Longest voice message (minutes)")} hint={tr("Voice messages count in the space of the person who sends them.")}>
            <Input type="number" min={1} max={30} step={1} value={Math.max(1, Math.round(f.voiceMaxSec / 60))} onChange={(e) => setF({ ...f, voiceMaxSec: Math.min(30, Math.max(1, Math.round(Number(e.target.value) || 1))) * 60 })} />
          </Field>
          <p className="text-[12px] text-muted">
            {trn(f.conversations, "{0} conversation on this NAS", "{0} conversations on this NAS", f.conversations)} · {tr("{0} of photos and files", bytes(f.used))}.{" "}
            {tr("Administrators do not see the conversations they are not part of.")}{" "}
            {tr("The messages (not the photos and files) are saved with the configuration backup when it includes the secrets (encrypted).")}
          </p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Page ---------- */

export default function ChatPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const admin = me.role === "admin";
  const [open, setOpen] = useState<string | null>(() => new URLSearchParams(location.search).get("c"));
  const [creating, setCreating] = useState(false);
  const [settings, setSettings] = useState(false);
  const [incoming, setIncoming] = useState<{ seq: number; e: ChatEvent | null; reconnect: number }>({ seq: 0, e: null, reconnect: 0 });
  const [query, setQuery] = useState("");
  const q = useDebounced(query);
  const [focus, setFocus] = useState<{ seq: number; n: number } | null>(null);
  const list = useQuery({ queryKey: ["chat"], queryFn: () => api.get<ChatList>("/api/chat"), refetchInterval: 60_000 });
  const off = list.error instanceof ApiError && list.error.status === 403;

  const live = useChatEvents((e) => {
    setIncoming((cur) => ({ ...cur, seq: cur.seq + 1, e }));
    if (e.type === "read" || e.type === "message" || e.type === "conversation" || e.type === "removed" || e.type === "deleted") void qc.invalidateQueries({ queryKey: ["chat"] });
    if (e.type === "message" || e.type === "updated" || e.type === "deleted") void qc.invalidateQueries({ queryKey: ["chat-search"] });
    if (e.type === "removed" && e.conv === open) setOpen(null);
  }, () => {
    setIncoming((cur) => ({ ...cur, reconnect: cur.reconnect + 1 }));
    void qc.invalidateQueries({ queryKey: ["chat"] });
  }, !off && list.isSuccess);

  // The open conversation is in the address (?c=), so a notification opens it.
  useEffect(() => {
    const u = new URL(location.href);
    if (open) u.searchParams.set("c", open); else u.searchParams.delete("c");
    if (u.href !== location.href) history.replaceState(history.state, "", u);
  }, [open]);

  // The page title counts the unread messages.
  const unread = list.data?.unread ?? 0;
  useEffect(() => {
    const base = document.title.replace(/^\(\d+\) /, "");
    document.title = unread > 0 ? `(${unread}) ${base}` : base;
    return () => { document.title = document.title.replace(/^\(\d+\) /, ""); };
  }, [unread]);

  const data = list.data;
  const meName = data?.me ?? me.username;
  const conv = useMemo(() => data?.conversations.find((c) => c.id === open), [data, open]);
  const nameOf = (id: string) => {
    const c = data?.conversations.find((x) => x.id === id);
    return c ? convName(c, meName) : tr("Conversation");
  };

  if (off) {
    return (
      <div>
        <PageHeader title={tr("Chat")} icon={<MessagesSquare size={20} />} />
        <Empty icon={<MessagesSquare />} title={tr("The chat is turned off")} text={admin ? tr("Turn it on to let the family write to each other.") : tr("An administrator turned it off.")}
          action={admin ? <Button variant="primary" onClick={async () => { await api.put("/api/chat/settings", { off: false }); void qc.invalidateQueries(); }}>{tr("Turn on")}</Button> : undefined} />
      </div>
    );
  }

  return (
    <div className="flex h-[calc(100dvh-11rem)] min-h-[480px] flex-col lg:h-[calc(100dvh-7rem)]">
      <div className={cx(open ? "hidden lg:block" : "")}>
        <PageHeader title={tr("Chat")} subtitle={tr("Write to your family, send photos and files. Everything stays on the NAS.")} icon={<MessagesSquare size={20} />} actions={<>
          {admin && <IconButton title={tr("Chat settings")} onClick={() => setSettings(true)}><Settings size={17} /></IconButton>}
          <Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>{tr("New conversation")}</Button>
        </>} />
      </div>
      <div className="card flex min-h-0 flex-1 overflow-hidden">
        <div className={cx("flex min-h-0 w-full flex-col border-line lg:w-[320px] lg:shrink-0 lg:border-r", open ? "hidden lg:flex" : "flex")}>
          {data && (
            <div className="flex items-center gap-2 border-b border-line px-3 py-2">
              <Search size={15} className="shrink-0 text-muted" aria-hidden />
              <input type="search" value={query} maxLength={200} aria-label={tr("Search the messages")} placeholder={tr("Search the messages")}
                className="min-w-0 flex-1 bg-transparent text-[13.5px] outline-none" onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => { if (e.key === "Escape") setQuery(""); }} />
              {query && <IconButton title={tr("Close the search")} onClick={() => setQuery("")}><X size={15} /></IconButton>}
            </div>
          )}
          <div className="min-h-0 flex-1 overflow-y-auto">
            {q.trim() && query.trim() && data ? (
              <SearchResults q={q} me={meName} convName={nameOf} onOpen={(c, seq) => { setFocus((f) => ({ seq, n: (f?.n ?? 0) + 1 })); setOpen(c); setQuery(""); }} />
            ) : list.isLoading ? <Spinner /> : list.error ? <div className="p-3"><ErrorBox error={list.error} /></div> : (
              <ul>
                {data!.conversations.map((c) => {
                  const name = convName(c, meName);
                  const prev = c.preview ? (c.lastFrom && c.kind !== "direct" ? `${c.lastFrom === meName ? tr("You") : c.lastFrom}: ` : c.lastFrom === meName ? `${tr("You")}: ` : "") + c.preview : c.lastSeq > 0 ? tr("Message deleted") : c.kind === "family" ? tr("Everyone with an account on the NAS") : tr("No message yet");
                  return (
                    <li key={c.id}>
                      <button type="button" onClick={() => { setFocus(null); setOpen(c.id); }} aria-current={c.id === open ? "true" : undefined}
                        className={cx("flex w-full items-center gap-3 border-b border-line/60 px-3 py-2.5 text-left", c.id === open ? "bg-accent-soft" : "hover:bg-panel-2")}>
                        <Avatar name={name} size={40} group={c.kind === "direct" ? undefined : c.kind} />
                        <span className="min-w-0 flex-1">
                          <span className="flex items-baseline gap-2">
                            <span className={cx("truncate text-[14px]", c.unread > 0 ? "font-semibold" : "font-medium")}>{name}</span>
                            {c.muted && <BellOff size={12} className="shrink-0 text-muted" aria-label={tr("Notifications off")} />}
                            <span className="ml-auto shrink-0 text-[11.5px] text-muted">{listTime(c.lastTime)}</span>
                          </span>
                          <span className="mt-0.5 flex items-center gap-2">
                            <span className={cx("truncate text-[12.5px]", c.unread > 0 ? "text-fg" : "text-muted")}>{prev}</span>
                            {c.unread > 0 && <span className="ml-auto shrink-0"><Badge tone="accent">{c.unread > 99 ? "99+" : c.unread}</Badge></span>}
                          </span>
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
          {data && (
            <div className="flex items-center gap-2 border-t border-line px-3 py-2 text-[11.5px] text-muted">
              <span className={cx("h-2 w-2 rounded-full", live ? "bg-ok" : "bg-warn")} aria-hidden />
              <span className="truncate">{live ? tr("Up to date") : tr("Reconnecting…")} · {tr("{0} of {1} used by your files", bytes(data.space.used), bytes(data.space.limit))}</span>
            </div>
          )}
        </div>
        <div className={cx("min-h-0 flex-1 flex-col", open ? "flex" : "hidden lg:flex")}>
          {conv && data ? (
            <ConversationView key={conv.id} conv={conv} me={meName} fileMb={data.fileMb} incoming={incoming}
              voiceMaxSec={data.voiceMaxSec || 300} canTranscribe={!!data.transcribe} focus={focus} convName={nameOf}
              onBack={() => setOpen(null)} onGone={() => { setOpen(null); void qc.invalidateQueries({ queryKey: ["chat"] }); }} />
          ) : open && list.isSuccess ? (
            <Empty icon={<MessageCircle />} title={tr("Conversation not found")} text={tr("It was deleted, or you are no longer part of it.")} action={<Button icon={<ArrowLeft size={16} />} onClick={() => setOpen(null)}>{tr("Back to the conversations")}</Button>} />
          ) : (
            <div className="flex flex-1 items-center justify-center p-6">
              <Empty icon={<MessagesSquare />} title={tr("Choose a conversation")}
                text={tr("Messages are kept on the NAS and only the people in a conversation can read it, administrators included. They are not end-to-end encrypted: whoever manages the NAS's disks could read them.")} />
            </div>
          )}
        </div>
      </div>
      {creating && <NewModal me={meName} onClose={() => setCreating(false)} onOpen={(c) => { setCreating(false); void qc.invalidateQueries({ queryKey: ["chat"] }); setOpen(c.id); }} />}
      {settings && <SettingsModal onClose={() => setSettings(false)} />}
    </div>
  );
}


