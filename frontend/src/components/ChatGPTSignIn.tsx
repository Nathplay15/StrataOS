import { useEffect, useRef, useState } from "react";
import { Copy, ExternalLink, KeyRound } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { Button, ErrorBox, Field, Input, Notice, Spinner, useUI } from "./ui";
import { tr } from "../lib/i18n";

type Device = { id: string; userCode: string; verification: string; interval: number; expiresIn: number };
type Connected = { done: boolean; provider?: string; email?: string };

/** Checks a pasted callback address before it is sent: "" when it looks
 * right, else what is wrong with it. */
export function callbackProblem(text: string): string {
  const t = text.trim();
  if (!t) return "";
  let u: URL;
  try { u = new URL(t); } catch { return tr("This is not an address: copy the whole line of the address bar, starting with http://localhost:1455/"); }
  if (u.searchParams.get("error")) return tr("OpenAI refused the sign-in: {0}", u.searchParams.get("error_description") || u.searchParams.get("error") || "");
  if (!u.searchParams.get("code") || !u.searchParams.get("state")) return tr("This address carries no sign-in code: copy it after signing in, from the page that does not load.");
  return "";
}

/** Signs a ChatGPT account in for one provider. First choice: a one-time
 * code typed on OpenAI's page (nothing to copy back, the NAS waits for the
 * approval); second choice, step by step: sign in in this browser and paste
 * the address it ends on. */
export function ChatGPTSignIn({ provider, onConnected }: { provider: string; onConnected: (r: Connected) => void }) {
  const { toast } = useUI();
  const [device, setDevice] = useState<Device | null>(null);
  const [pollError, setPollError] = useState<unknown>(null);
  const [manual, setManual] = useState(false);
  const [pasted, setPasted] = useState("");
  const done = useRef(onConnected);
  done.current = onConnected;

  const start = useAction(() => api.post<Device>("/api/assistant/chatgpt/device/start", { provider }), {
    onDone: (d) => { setPollError(null); setDevice(d); },
  });
  // Waits for the approval: one poll per interval, the NAS asks OpenAI.
  useEffect(() => {
    if (!device) return;
    let stop = false;
    const until = Date.now() + device.expiresIn * 1000;
    const tick = async () => {
      if (stop) return;
      if (Date.now() > until) { setDevice(null); setPollError(new Error(tr("The code expired: start again."))); return; }
      try {
        const r = await api.post<Connected>("/api/assistant/chatgpt/device/poll", { id: device.id });
        if (stop) return;
        if (r.done) { setDevice(null); toast(tr("ChatGPT account connected")); done.current(r); return; }
      } catch (e) { if (!stop) { setDevice(null); setPollError(e); } return; }
      setTimeout(tick, Math.max(2, device.interval) * 1000);
    };
    const t = setTimeout(tick, Math.max(2, device.interval) * 1000);
    return () => { stop = true; clearTimeout(t); };
  }, [device, toast]);
  const cancel = () => { if (device) void api.post("/api/assistant/chatgpt/device/cancel", { id: device.id }).catch(() => {}); setDevice(null); };

  const open = useAction(() => api.post<{ url: string }>("/api/assistant/chatgpt/start", { provider }), {
    onDone: (r) => window.open(r.url, "_blank", "noopener"),
  });
  const finish = useAction(() => api.post<Connected>("/api/assistant/chatgpt/finish", { url: pasted.trim() }), {
    success: tr("ChatGPT account connected"),
    onDone: (r) => { setPasted(""); done.current(r); },
  });
  const problem = callbackProblem(pasted);

  return (
    <div className="space-y-3 rounded-xl border border-line p-4">
      <div className="flex items-center gap-2 font-medium text-[13px]"><KeyRound size={15} /> {tr("Connect a ChatGPT account")}</div>
      {device ? (
        <div className="space-y-3">
          <ol className="list-decimal space-y-2 pl-5 text-[13px]">
            <li>
              {tr("Open OpenAI's page on any computer or phone and sign in:")}{" "}
              <a className="inline-flex items-center gap-1 text-accent underline" href={device.verification} target="_blank" rel="noopener noreferrer">{device.verification.replace(/^https:\/\//, "")} <ExternalLink size={12} /></a>
            </li>
            <li>
              {tr("Type this code there:")}
              <div className="mt-1 flex items-center gap-2">
                <span className="mono select-all rounded-lg bg-panel-2 px-3 py-1.5 text-[20px] font-semibold tracking-widest">{device.userCode}</span>
                <Button size="sm" icon={<Copy size={14} />} onClick={() => { navigator.clipboard?.writeText(device.userCode); toast(tr("Code copied")); }}>{tr("Copy")}</Button>
              </div>
            </li>
            <li>{tr("Come back here: the NAS connects by itself once you approve.")}</li>
          </ol>
          <div className="flex items-center gap-3"><Spinner label={tr("Waiting for the approval…")} /><Button size="sm" variant="ghost" onClick={cancel}>{tr("Cancel")}</Button></div>
          <p className="text-[12px] text-muted">{tr("Only type a code that you started here. If OpenAI says that device codes are turned off, turn them on in the security settings of your ChatGPT account, or use the other method below.")}</p>
        </div>
      ) : (
        <div className="space-y-2">
          <p className="text-[12.5px] text-muted">{tr("The NAS shows a code; you type it on OpenAI's page and approve. Nothing has to be copied back.")}</p>
          <Button variant="primary" loading={start.isPending} onClick={() => start.mutate()}>{tr("Sign in with a code")}</Button>
        </div>
      )}
      <ErrorBox error={pollError} />
      <div className="border-t border-line pt-3">
        <button type="button" className="text-[12.5px] text-accent underline" onClick={() => setManual(!manual)}>{manual ? tr("Hide the other method") : tr("Other method: sign in in this browser and paste the address")}</button>
        {manual && (
          <div className="mt-3 space-y-3">
            <ol className="list-decimal space-y-2 pl-5 text-[13px]">
              <li>
                {tr("Open the sign-in page and sign in to ChatGPT.")}{" "}
                <Button size="sm" loading={open.isPending} onClick={() => open.mutate()}>{tr("Open the sign-in page")}</Button>
              </li>
              <li>{tr("The browser then ends on a page that does not load (localhost:1455). This is expected.")}</li>
              <li>{tr("Copy the whole address of that page from the address bar and paste it below.")}</li>
            </ol>
            <Field label={tr("Paste the address")} hint={problem || tr("It starts with http://localhost:1455/auth/callback?code=")}>
              <Input className="mono" value={pasted} onChange={(e) => setPasted(e.target.value)} placeholder="http://localhost:1455/auth/callback?code=…&state=…" aria-invalid={!!problem} />
            </Field>
            {problem && <Notice tone="warn">{problem}</Notice>}
            <Button variant="primary" disabled={!pasted.trim() || !!problem} loading={finish.isPending} onClick={() => finish.mutate()}>{tr("Finish the sign-in")}</Button>
          </div>
        )}
      </div>
    </div>
  );
}
