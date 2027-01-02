import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, Cloud, ExternalLink, HardDrive, RefreshCw, Sparkles, Star, Trash2 } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { AssistantProvider } from "../lib/types";
import { Badge, Button, ErrorBox, Field, IconButton, Input, Notice, Select, Switch } from "./ui";
import { tr, locale, srv } from "../lib/i18n";
import { ChatGPTSignIn } from "./ChatGPTSignIn";
import { ExperimentalBadge } from "./Experimental";
import { experimentalOn, useUILevel } from "../lib/uilevel";
import { LocalModels, sameModel } from "./LocalModels";

type ProviderList = { providers: AssistantProvider[]; default: string };
export type ModelInfo = { id: string; name?: string };

const OLLAMA = "http://127.0.0.1:11434/v1";
const newID = () => Array.from(crypto.getRandomValues(new Uint8Array(6)), (b) => b.toString(16).padStart(2, "0")).join("");

/** The models a provider offers, read by the NAS (OpenAI /v1/models, Ollama
 * /api/tags, the ChatGPT catalog). body: a saved provider ({id}) or the one
 * being edited. */
export function useProviderModels(body: Partial<AssistantProvider> | null) {
  return useQuery({
    queryKey: ["assistant-provider-models", body],
    queryFn: () => api.post<{ models: ModelInfo[]; listed: boolean }>("/api/assistant/providers/models", body),
    enabled: !!body,
    retry: false,
    staleTime: 5 * 60000,
  });
}

/** A model list with a "custom model" choice kept for names the list does
 * not have. */
export function ModelPicker({ models, value, onChange, loading, className, ariaLabel }: { models: ModelInfo[] | undefined; value: string; onChange: (v: string) => void; loading?: boolean; className?: string; ariaLabel?: string }) {
  const known = !!models && (value === "" || models.some((m) => m.id === value));
  const [custom, setCustom] = useState(false);
  if (!models || custom || !known) {
    return (
      <div className={`flex gap-2 ${className ?? ""}`}>
        <Input className="mono" aria-label={ariaLabel} value={value} onChange={(e) => onChange(e.target.value)} placeholder={loading ? tr("Loading the models…") : tr("Model name")} />
        {models && models.length > 0 && <Button size="sm" onClick={() => { setCustom(false); if (!models.some((m) => m.id === value)) onChange(models[0].id); }}>{tr("List")}</Button>}
      </div>
    );
  }
  return (
    <Select aria-label={ariaLabel} className={className} value={value} onChange={(e) => (e.target.value === "\u0000custom" ? setCustom(true) : onChange(e.target.value))}>
      {value === "" && <option value="">{tr("Choose a model")}</option>}
      {models.map((m) => <option key={m.id} value={m.id}>{m.name && m.name !== m.id ? `${m.name} — ${m.id}` : m.id}</option>)}
      <option value={"\u0000custom"}>{tr("Custom model…")}</option>
    </Select>
  );
}

/** The configured AI providers of the assistant: several at once (a local
 * Ollama, an OpenAI key, a ChatGPT account…), one of them the default.
 * Saved with PUT /api/assistant/providers (secrets come back masked). */
export function AssistantProvidersCard() {
  const data = useQuery({ queryKey: ["assistant-providers"], queryFn: () => api.get<ProviderList>("/api/assistant/providers") });
  // The ChatGPT account sign-in is experimental.
  const chatgpt = experimentalOn(useUILevel());
  const [list, setList] = useState<AssistantProvider[]>([]);
  const [def, setDef] = useState("");
  const loaded = useRef(false);
  // The server's list: taken whole the first time; later (after a sign-in)
  // merged, so that unsaved edits stay and new accounts appear.
  useEffect(() => {
    const d = data.data;
    if (!d) return;
    if (!loaded.current) { loaded.current = true; setList(d.providers); setDef(d.default); return; }
    setList((cur) => {
      const out = cur.map((p) => {
        const s = d.providers.find((x) => x.id === p.id);
        return s && s.kind === "chatgpt" ? { ...p, chatgptEmail: s.chatgptEmail, chatgptExpires: s.chatgptExpires, chatgptRefresh: s.chatgptRefresh, model: p.model || s.model } : p;
      });
      for (const s of d.providers) if (!out.some((p) => p.id === s.id)) out.push(s);
      return out;
    });
    setDef((cur) => cur || d.default);
  }, [data.data]);
  const save = useAction((next?: { providers: AssistantProvider[]; default: string }) => api.put<ProviderList>("/api/assistant/providers", next ?? { providers: list, default: def }), {
    success: tr("Assistant providers saved"),
    onDone: (r) => { setList(r.providers); setDef(r.default); },
  });
  const update = (id: string, patch: Partial<AssistantProvider>) => setList((l) => l.map((p) => (p.id === id ? { ...p, ...patch } : p)));
  const add = (p: Omit<AssistantProvider, "id">) => {
    const id = newID();
    setList((l) => [...l, { ...p, id }]);
    if (!def) setDef(id);
  };
  const remove = (id: string) => {
    setList((l) => l.filter((p) => p.id !== id));
    if (def === id) setDef(list.find((p) => p.id !== id)?.id ?? "");
  };
  const ollama = list.find((p) => p.kind === "endpoint" && p.url?.includes("11434"));

  return (
    <div className="space-y-4">
      <ErrorBox error={data.error} />
      {list.length === 0 && <Notice tone="warn">{chatgpt ? tr("No AI provider yet: add one below (a local model on the NAS, an API key or a ChatGPT account).") : tr("No AI provider yet: add one below (a local model on the NAS or an API key).")}</Notice>}
      <PresetSetup onAdd={(p) => {
        const id = newID();
        const providers = [...list, { ...p, id }];
        const d = def || id;
        setList(providers); setDef(d);
        save.mutate({ providers, default: d });
      }} />
      {list.map((p) => (
        <ProviderEditor key={p.id} p={p} isDefault={def === p.id} onDefault={() => setDef(p.id)} onChange={(patch) => update(p.id, patch)} onRemove={() => remove(p.id)} saved={data.data?.providers.find((x) => x.id === p.id)} />
      ))}
      <div className="flex flex-wrap gap-2">
        <Button size="sm" icon={<HardDrive size={14} />} onClick={() => add({ name: tr("Local (Ollama)"), kind: "endpoint", url: OLLAMA, model: "" })}>{tr("Add a local model (Ollama)")}</Button>
        {chatgpt && <Button size="sm" icon={<Sparkles size={14} />} onClick={() => add({ name: "ChatGPT", kind: "chatgpt", model: "" })}>{tr("Add a ChatGPT account")}</Button>}
        <Button size="sm" icon={<Cloud size={14} />} onClick={() => add({ name: "OpenAI", kind: "endpoint", url: "https://api.openai.com/v1", model: "" })}>{tr("Add another address by hand")}</Button>
      </div>
      <LocalModels current={ollama?.model} key={ollama?.model} onUse={(name) => (ollama ? update(ollama.id, { model: name }) : add({ name: tr("Local (Ollama)"), kind: "endpoint", url: OLLAMA, model: name }))}
        onRemoved={(removed, switched) => setList((l) => l.map((p) => (p.kind === "endpoint" && p.url?.includes("11434") && p.model && sameModel(p.model, removed) ? { ...p, model: switched } : p)))} />
      <div className="flex justify-end">
        <Button variant="primary" loading={save.isPending} onClick={() => save.mutate(undefined)}>{tr("Save the providers")}</Button>
      </div>
    </div>
  );
}

type Preset = { id: string; name: string; url: string; keyUrl?: string; needsKey: boolean; prefer: string[]; native?: string; noSignIn?: boolean };
type PresetCheck = { ok: boolean; url: string; models: ModelInfo[]; model: string };

/** One click: choose the provider, paste its key; the NAS fills in the
 * address, tests the key by reading the model list and picks a model. */
function PresetSetup({ onAdd }: { onAdd: (p: Omit<AssistantProvider, "id">) => void }) {
  const presets = useQuery({ queryKey: ["assistant-presets"], queryFn: () => api.get<{ presets: Preset[] }>("/api/assistant/presets"), staleTime: Infinity });
  const [sel, setSel] = useState<Preset | null>(null);
  const [key, setKey] = useState("");
  const [checked, setChecked] = useState<PresetCheck | null>(null);
  const [model, setModel] = useState("");
  const check = useAction(() => api.post<PresetCheck>("/api/assistant/presets/check", { preset: sel?.id, key }), {
    onDone: (r) => { setChecked(r); setModel(r.model); },
  });
  const pick = (p: Preset) => { setSel(p); setKey(""); setChecked(null); setModel(""); check.reset(); };
  return (
    <div className="space-y-3 rounded-xl border border-accent/40 bg-accent/5 p-4">
      <div>
        <div className="font-medium">{tr("Add a provider in one click")}</div>
        <p className="text-[12.5px] text-muted">{tr("Choose the provider, paste its API key: the address, the test of the key and the model are done for you.")}</p>
      </div>
      <div className="flex flex-wrap gap-2" role="group" aria-label={tr("Providers")}>
        {(presets.data?.presets ?? []).map((p) => (
          <Button key={p.id} size="sm" variant={sel?.id === p.id ? "primary" : "secondary"} onClick={() => pick(p)}>{p.id === "ollama" ? tr("Local (Ollama)") : p.name}</Button>
        ))}
      </div>
      {sel && (
        <div className="space-y-3">
          {sel.needsKey ? (
            <>
              <Field label={tr("API key of {0}", sel.name)} hint={tr("The key stays on the NAS and is never shown again after saving.")}>
                <Input type="password" autoComplete="off" value={key} onChange={(e) => { setKey(e.target.value); setChecked(null); }} placeholder={tr("Paste the key here")} />
              </Field>
              {sel.keyUrl && <div><a className="inline-flex items-center gap-1 text-[12.5px] text-accent hover:underline" href={sel.keyUrl} target="_blank" rel="noreferrer noopener"><ExternalLink size={13} />{tr("Where do I get a key?")}</a></div>}
              <p className="text-[12.5px] text-muted">{tr("On that page: sign in, create a key, copy it and paste it here. The API is often billed separately from a chat subscription.")}</p>
              {sel.noSignIn && <p className="text-[12.5px] text-muted">{tr("{0} offers no account sign-in for apps like StrataOS: an API key is the way it documents.", sel.name)}</p>}
            </>
          ) : <p className="text-[12.5px] text-muted">{tr("A local model needs no key: Ollama must run on the NAS (install it from the App Center, then download a model below).")}</p>}
          <ErrorBox error={check.error} />
          {checked ? (
            <div className="space-y-3">
              <Notice tone="info"><Check size={14} className="mr-1 inline" />{tr("The key works: {0} models available.", checked.models.length)}</Notice>
              <Field label={tr("Model")}>
                <ModelPicker models={checked.models} value={model} onChange={setModel} ariaLabel={tr("Model")} />
              </Field>
              <Button variant="primary" disabled={!model} onClick={() => { onAdd({ name: sel.id === "ollama" ? tr("Local (Ollama)") : sel.name, kind: "endpoint", url: checked.url, key, model }); setSel(null); setKey(""); setChecked(null); }}>{tr("Add and save")}</Button>
            </div>
          ) : (
            <Button variant="primary" loading={check.isPending} disabled={sel.needsKey && !key.trim()} onClick={() => check.mutate()}>{sel.needsKey ? tr("Test the key") : tr("Look for the models")}</Button>
          )}
        </div>
      )}
    </div>
  );
}

function ProviderEditor({ p, saved, isDefault, onDefault, onChange, onRemove }: { p: AssistantProvider; saved?: AssistantProvider; isDefault: boolean; onDefault: () => void; onChange: (patch: Partial<AssistantProvider>) => void; onRemove: () => void }) {
  // The model list: read once the provider can answer (an address, or a
  // connected account); the key typed or the saved one (masked).
  const query = p.kind === "chatgpt" ? (saved?.chatgptRefresh ? { id: p.id, kind: "chatgpt" as const } : null) : p.url && /^https?:\/\//.test(p.url) ? { id: p.id, kind: "endpoint" as const, url: p.url, key: p.key } : null;
  const [debounced, setDebounced] = useState(query);
  const sig = JSON.stringify(query);
  useEffect(() => { const t = setTimeout(() => setDebounced(query), 600); return () => clearTimeout(t); }, [sig]); // eslint-disable-line react-hooks/exhaustive-deps
  const models = useProviderModels(debounced);
  const cloud = p.kind === "endpoint" && !!p.url && !/\/\/(127\.|localhost|\[::1\])/.test(p.url);
  return (
    <div className="space-y-3 rounded-xl border border-line p-4">
      <div className="flex flex-wrap items-center gap-2">
        {p.kind === "chatgpt" ? <Sparkles size={16} /> : cloud ? <Cloud size={16} /> : <HardDrive size={16} />}
        <Input className="!w-auto flex-1 font-medium" aria-label={tr("Name")} value={p.name} onChange={(e) => onChange({ name: e.target.value })} maxLength={40} />
        {p.kind === "chatgpt" && <ExperimentalBadge />}
        {isDefault ? <Badge tone="accent"><Star size={12} /> {tr("Default")}</Badge> : <Button size="sm" variant="ghost" icon={<Star size={14} />} onClick={onDefault}>{tr("Make default")}</Button>}
        <IconButton title={tr("Remove")} onClick={onRemove}><Trash2 size={15} /></IconButton>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        {p.kind === "endpoint" && (
          <>
            <Field label={tr("API endpoint (OpenAI-compatible)")} className="sm:col-span-2" hint={tr("Base URL of a chat/completions endpoint, e.g. https://api.mistral.ai/v1")}>
              <Input className="mono" value={p.url ?? ""} onChange={(e) => onChange({ url: e.target.value })} placeholder="https://api.openai.com/v1" />
            </Field>
            <Field label={tr("API key")} className="sm:col-span-2" hint={tr("Only cloud APIs need a key. Leave empty with a local model.")}>
              <Input type="password" autoComplete="off" value={p.key ?? ""} onChange={(e) => onChange({ key: e.target.value })} />
            </Field>
          </>
        )}
        {p.kind === "chatgpt" && (
          <div className="sm:col-span-2 space-y-3">
            <Notice tone="warn">{tr("Experimental: this sign-in uses the public client of OpenAI's Codex command-line tool. OpenAI may refuse or block it for other apps at any time; an API key is the supported way.")}</Notice>
            {saved?.chatgptEmail ? (
              <Notice tone="info">{saved.chatgptExpires ? tr("Connected to ChatGPT as {0} until {1}", saved.chatgptEmail, new Date(saved.chatgptExpires).toLocaleDateString(locale)) : tr("Connected to ChatGPT as {0}", saved.chatgptEmail)}</Notice>
            ) : (
              <ChatGPTSignIn provider={p.id} onConnected={() => {}} />
            )}
          </div>
        )}
        <Field label={tr("Model")} className="sm:col-span-2" hint={models.error ? srv((models.error as Error).message) : models.data && !models.data.listed ? tr("The account's list could not be read: the usual models are shown.") : undefined}>
          <div className="flex gap-2">
            <ModelPicker className="flex-1" models={models.data?.models} loading={models.isFetching} value={p.model ?? ""} onChange={(v) => onChange({ model: v })} ariaLabel={tr("Model")} />
            {query && <IconButton title={tr("Refresh")} onClick={() => { setDebounced(query); void models.refetch(); }}><RefreshCw size={15} /></IconButton>}
          </div>
        </Field>
        {p.kind === "endpoint" && (
          <>
            <Field label={tr("Light mode")} hint={tr("A short prompt and only the tools that read the NAS: a small model on the NAS processor answers much sooner. Automatic: on for local models of 4 billion parameters or fewer.")}>
              <Select value={p.light ?? ""} onChange={(e) => onChange({ light: e.target.value })}>
                <option value="">{tr("Automatic")}</option>
                <option value="on">{tr("On")}</option>
                <option value="off">{tr("Off")}</option>
              </Select>
            </Field>
            <div className="self-end"><Switch checked={!!p.think} onChange={(v) => onChange({ think: v })} label={tr("Thinking (reasoning)")} /></div>
          </>
        )}
      </div>
      {saved?.chatgptEmail && p.kind === "chatgpt" && <DisconnectButton id={p.id} />}
    </div>
  );
}

function DisconnectButton({ id }: { id: string }) {
  const off = useAction(() => api.post("/api/assistant/chatgpt/disconnect", { provider: id }), { success: tr("ChatGPT account disconnected") });
  return <Button size="sm" loading={off.isPending} onClick={() => off.mutate()}>{tr("Disconnect")}</Button>;
}

