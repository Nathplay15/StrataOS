// The Recipes app: family recipes (api/h_recipes.go). A grid of recipes
// with search, tags and favourites; a recipe opens with its photos, its
// ingredients scaled to the servings chosen, its steps, a cooking mode in
// large text (tablet, TV) and a button that adds the ingredients to a
// shopping list of the Lists app. On a phone the grid and the recipe take
// the whole screen in turn.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft, ChefHat, ChevronLeft, ChevronRight, Clock, CookingPot, Globe, Hash, ImagePlus, ListChecks, Minus, Pencil, Plus, Search, Settings, Share2,
  ShoppingCart, Star, Timer, Trash2, Users, X,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { bytes, cx } from "../lib/format";
import { lang, locale, srv, tr, trn } from "../lib/i18n";
import { minutes, parseIngredient, safeLink, scaleLine, shoppingItem, splitTags } from "../lib/recipes";
import { Badge, Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";
import { useItemIntent } from "../lib/intent";

interface RecipeSummary {
  id: string;
  title: string;
  description: string;
  servings: number;
  prepMin: number;
  cookMin: number;
  tags: string[];
  owner: string;
  mine: boolean;
  favorite: boolean;
  shared: boolean;
  canEdit: boolean;
  cover: string;
  ingredientCount: number;
  updated: string;
}

interface Photo { id: string; type: string; size: number; added: string; by: string }

interface Recipe extends RecipeSummary {
  ingredients: string[];
  steps: string[];
  notes: string;
  source: string;
  photos: Photo[];
  share: { users: string[]; groups: string[]; edit?: boolean };
  rev: number;
  created: string;
  updatedBy: string;
}

interface RecipeList { recipes: RecipeSummary[]; tags: string[]; canImport: boolean; space: { used: number; limit: number } }
interface RecipesSettings { off: boolean; quotaMb: number; photoMb: number; noImport: boolean; count: number }
interface ShoppingList { id: string; name: string; kind: string; open: number }

type Filter = { kind: "all" | "fav" | "mine" | "shared" } | { kind: "tag"; value: string };

const photoURL = (id: string, pid: string) => `/api/recipes/${id}/photos/${pid}`;

/** Sends a photo (raw body, like the file uploads). */
async function uploadPhoto(id: string, f: File): Promise<Photo> {
  const res = await fetch(`/api/recipes/${id}/photos`, {
    method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": "application/octet-stream" }, body: f,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string }).error || res.statusText);
  return data as Photo;
}

/** Prep and cooking time in one line ("20 min + 45 min"). */
function TimeLine({ r, className }: { r: RecipeSummary; className?: string }) {
  const total = r.prepMin + r.cookMin;
  if (!total && !r.servings) return null;
  return (
    <span className={cx("flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-muted", className)}>
      {total > 0 && <span className="inline-flex items-center gap-1" title={r.prepMin && r.cookMin ? tr("Preparation {0}, cooking {1}", minutes(r.prepMin), minutes(r.cookMin)) : undefined}><Clock size={13} />{minutes(total)}</span>}
      {r.servings > 0 && <span className="inline-flex items-center gap-1"><Users size={13} />{trn(r.servings, "{0} serving", "{0} servings", r.servings)}</span>}
    </span>
  );
}

function Cover({ r, className }: { r: RecipeSummary; className?: string }) {
  return r.cover ? (
    <img src={photoURL(r.id, r.cover)} alt="" loading="lazy" className={cx("object-cover", className)} />
  ) : (
    <div className={cx("flex items-center justify-center bg-gradient-to-br from-orange-300/40 to-orange-600/30 text-orange-700 dark:text-orange-200", className)}><ChefHat size={36} /></div>
  );
}

/* ---------- Editor ---------- */

interface Draft { title: string; description: string; servings: string; prepMin: string; cookMin: string; ingredients: string; steps: string; tags: string; notes: string; source: string }

const toDraft = (r?: Recipe): Draft => ({
  title: r?.title ?? "", description: r?.description ?? "", servings: r?.servings ? String(r.servings) : "",
  prepMin: r?.prepMin ? String(r.prepMin) : "", cookMin: r?.cookMin ? String(r.cookMin) : "",
  ingredients: (r?.ingredients ?? []).join("\n"),
  // One step a line in the editor.
  steps: (r?.steps ?? []).map((s) => s.replace(/\s*\n\s*/g, " ")).join("\n"),
  tags: (r?.tags ?? []).join(", "), notes: r?.notes ?? "", source: r?.source ?? "",
});

const num = (s: string) => Math.max(0, Math.round(Number(s) || 0));

function EditModal({ recipe, onClose, onSaved }: { recipe?: Recipe; onClose: () => void; onSaved: (r: Recipe) => void }) {
  const [d, setD] = useState<Draft>(() => toDraft(recipe));
  const set = (k: keyof Draft) => (e: { target: { value: string } }) => setD({ ...d, [k]: e.target.value });
  const save = useAction(() => {
    const body = {
      title: d.title, description: d.description, servings: num(d.servings), prepMin: num(d.prepMin), cookMin: num(d.cookMin),
      ingredients: d.ingredients.split("\n"), steps: d.steps.split("\n"), tags: splitTags(d.tags), notes: d.notes, source: d.source,
    };
    return recipe ? api.put<Recipe>(`/api/recipes/${recipe.id}`, { ...body, rev: recipe.rev }) : api.post<Recipe>("/api/recipes", body);
  }, { success: tr("Recipe saved"), onDone: onSaved });
  return (
    <Modal open wide="xl" onClose={onClose} title={recipe ? tr("Change the recipe") : tr("New recipe")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!d.title.trim()} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="grid gap-4 md:grid-cols-2">
        <div className="space-y-4">
          <Field label={tr("Name of the recipe")}><Input autoFocus value={d.title} onChange={set("title")} placeholder={tr("Grandma's apple pie")} maxLength={200} /></Field>
          <Field label={tr("Short description (optional)")}><textarea className="input h-20 w-full" value={d.description} onChange={set("description")} maxLength={2000} /></Field>
          <div className="grid grid-cols-3 gap-3">
            <Field label={tr("Servings")}><Input type="number" min={0} max={1000} inputMode="numeric" value={d.servings} onChange={set("servings")} /></Field>
            <Field label={tr("Preparation (min)")}><Input type="number" min={0} inputMode="numeric" value={d.prepMin} onChange={set("prepMin")} /></Field>
            <Field label={tr("Cooking (min)")}><Input type="number" min={0} inputMode="numeric" value={d.cookMin} onChange={set("cookMin")} /></Field>
          </div>
          <Field label={tr("Ingredients")} hint={tr("One per line, the quantity first (\"200 g flour\"): they are recalculated when you change the servings. A line starting with # is a heading.")}>
            <textarea className="input h-48 w-full" value={d.ingredients} onChange={set("ingredients")} placeholder={tr("200 g flour\n3 eggs\n# For the sauce\n20 cl cream")} />
          </Field>
        </div>
        <div className="space-y-4">
          <Field label={tr("Steps")} hint={tr("One step per line. A line starting with # is a heading.")}>
            <textarea className="input h-56 w-full" value={d.steps} onChange={set("steps")} placeholder={tr("Mix the flour and the eggs.\nBake for 30 minutes.")} />
          </Field>
          <Field label={tr("Tags")} hint={tr("Separated by commas: dessert, quick, vegetarian…")}><Input value={d.tags} onChange={set("tags")} /></Field>
          <Field label={tr("Tips (optional)")}><textarea className="input h-20 w-full" value={d.notes} onChange={set("notes")} maxLength={5000} /></Field>
          <Field label={tr("Web page of the recipe (optional)")}><Input type="url" value={d.source} onChange={set("source")} placeholder="https://…" /></Field>
        </div>
      </div>
      <ErrorBox error={save.error} />
    </Modal>
  );
}

/* ---------- Import ---------- */

function ImportModal({ onClose, onDone }: { onClose: () => void; onDone: (r: Recipe) => void }) {
  const [url, setUrl] = useState("");
  const run = useAction(() => api.post<Recipe>("/api/recipes/import", { url: url.trim() }), { success: tr("Recipe imported: check it and complete it if needed."), onDone });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Globe size={16} />{tr("Import a recipe from the web")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!/^https?:\/\/./i.test(url.trim())} loading={run.isPending} onClick={() => run.mutate()}>{tr("Import")}</Button>
    </>}>
      <div className="space-y-3 text-[13.5px]">
        <p className="text-muted">{tr("Paste the address of a recipe page from a cooking site. Its name, ingredients, steps and photo are copied into your recipes (private until you share it).")}</p>
        <Field label={tr("Address of the page")}><Input autoFocus type="url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…" onKeyDown={(e) => { if (e.key === "Enter" && url.trim()) run.mutate(); }} /></Field>
        <p className="text-[12px] text-muted">{tr("Works with most cooking sites. If nothing is found, write the recipe by hand.")}</p>
        <ErrorBox error={run.error} />
      </div>
    </Modal>
  );
}

/* ---------- Sharing and settings ---------- */

function ShareModal({ recipe, onClose }: { recipe: Recipe; onClose: () => void }) {
  const people = useQuery({ queryKey: ["recipes-people"], queryFn: () => api.get<{ users: string[]; groups: string[] }>("/api/recipes/people") });
  const [users, setUsers] = useState<string[]>(recipe.share.users);
  const [groups, setGroups] = useState<string[]>(recipe.share.groups);
  const [edit, setEdit] = useState(!!recipe.share.edit);
  const save = useAction(() => api.put(`/api/recipes/${recipe.id}/share`, { users, groups, edit }), { success: tr("Sharing saved"), onDone: onClose });
  const toggle = (l: string[], setL: (v: string[]) => void, x: string) => setL(l.includes(x) ? l.filter((y) => y !== x) : [...l, x]);
  const none = users.length + groups.length === 0;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Share2 size={16} />{tr("Share \"{0}\"", recipe.title)}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{none ? tr("Keep private") : tr("Share")}</Button>
    </>}>
      {people.isLoading ? <Spinner /> : (
        <div className="space-y-4 text-[13.5px]">
          <p className="text-muted">{tr("Choose who can see this recipe. Only you can delete it or change who has it.")}</p>
          <Field label={tr("People")}>
            {people.data?.users.length ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data.users.map((u) => <Checkbox key={u} checked={users.includes(u)} onChange={() => toggle(users, setUsers, u)} label={u} />)}</div>
            ) : <p className="text-[12.5px] text-muted">{tr("No other account on this NAS yet.")}</p>}
          </Field>
          {(people.data?.groups.length ?? 0) > 0 && (
            <Field label={tr("Groups")}>
              <div className="flex flex-wrap gap-x-4 gap-y-2">{people.data!.groups.map((g) => <Checkbox key={g} checked={groups.includes(g)} onChange={() => toggle(groups, setGroups, g)} label={<span><Users size={12} className="mr-1 inline" />{g}</span>} />)}</div>
            </Field>
          )}
          <Field label={tr("They can")}>
            <Select value={edit ? "edit" : "read"} disabled={none} onChange={(e) => setEdit(e.target.value === "edit")}>
              <option value="read">{tr("Read only")}</option>
              <option value="edit">{tr("Read and change the recipe")}</option>
            </Select>
          </Field>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

function SettingsModal({ onClose }: { onClose: () => void }) {
  const s = useQuery({ queryKey: ["recipes-settings"], queryFn: () => api.get<RecipesSettings>("/api/recipes/settings") });
  const [f, setF] = useState<RecipesSettings | null>(null);
  useEffect(() => { if (s.data && !f) setF(s.data); }, [s.data, f]);
  const save = useAction(() => api.put("/api/recipes/settings", f), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><Settings size={16} />{tr("Recipes settings")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!f} loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      {!f ? <Spinner /> : (
        <div className="space-y-4">
          <Switch checked={!f.off} onChange={(v) => setF({ ...f, off: !v })} label={tr("Recipes app turned on")} hint={tr("Turned off, it leaves everyone's menus; the recipes are kept.")} />
          <Switch checked={!f.noImport} onChange={(v) => setF({ ...f, noImport: !v })} label={tr("Import from cooking sites")} hint={tr("The NAS then reads the web page whose address someone pastes (public sites only).")} />
          <Field label={tr("Space for the recipes of each account (MB)")} hint={tr("Text and photos together.")}>
            <Input type="number" min={1} value={f.quotaMb} onChange={(e) => setF({ ...f, quotaMb: Number(e.target.value) })} />
          </Field>
          <Field label={tr("Largest photo (MB)")}>
            <Input type="number" min={1} max={200} value={f.photoMb} onChange={(e) => setF({ ...f, photoMb: Number(e.target.value) })} />
          </Field>
          <p className="text-[12px] text-muted">{trn(f.count, "{0} recipe on this NAS.", "{0} recipes on this NAS.", f.count)} {tr("They are saved with the configuration backup when it includes the secrets (encrypted), without their photos.")}</p>
          <ErrorBox error={save.error} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Shopping list ---------- */

function ShoppingModal({ recipe, factor, onClose }: { recipe: Recipe; factor: number; onClose: () => void }) {
  const { toast } = useUI();
  const lists = useQuery({ queryKey: ["lists-for-recipes"], queryFn: () => api.get<ShoppingList[]>("/api/lists"), retry: false });
  const shopping = (lists.data ?? []).filter((l) => l.kind === "shopping");
  const items = useMemo(() => recipe.ingredients.map((l) => shoppingItem(l, factor, locale)), [recipe.ingredients, factor]);
  const [picked, setPicked] = useState<boolean[]>(() => items.map((x) => !!x));
  const [list, setList] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  useEffect(() => { if (!list && shopping.length) setList(shopping[0].id); }, [list, shopping]);
  const unavailable = lists.error instanceof ApiError && (lists.error.status === 404 || lists.error.status === 403);
  const add = async () => {
    setBusy(true);
    setErr(null);
    let n = 0;
    try {
      for (let i = 0; i < items.length; i++) {
        const it = items[i];
        if (!it || !picked[i]) continue;
        await api.post(`/api/lists/${list}/items`, it.qty ? { text: it.text, qty: it.qty } : { text: it.text });
        n++;
      }
      toast(trn(n, "{0} ingredient added to \"{1}\"", "{0} ingredients added to \"{1}\"", n, shopping.find((l) => l.id === list)?.name ?? ""));
      onClose();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  const count = picked.filter((p, i) => p && items[i]).length;
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-2"><ShoppingCart size={16} />{tr("Add to the shopping list")}</span>} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!list || !count} loading={busy} onClick={add}>{trn(count, "Add {0} ingredient", "Add {0} ingredients", count)}</Button>
    </>}>
      {lists.isLoading ? <Spinner /> : unavailable ? (
        <p className="text-[13.5px] text-muted">{tr("The shopping lists (Lists app) are not available on this NAS.")}</p>
      ) : lists.error ? <ErrorBox error={lists.error} /> : !shopping.length ? (
        <p className="text-[13.5px] text-muted">{tr("You have no shopping list yet: create one in the Lists app, then come back.")}</p>
      ) : (
        <div className="space-y-4 text-[13.5px]">
          <Field label={tr("Shopping list")}>
            <Select value={list} onChange={(e) => setList(e.target.value)}>{shopping.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}</Select>
          </Field>
          <div className="space-y-1.5">
            <p className="text-[12.5px] text-muted">{tr("Untick what you already have.")}</p>
            {items.map((it, i) => it && (
              <Checkbox key={i} checked={picked[i]} onChange={(v) => setPicked(picked.map((p, j) => (j === i ? v : p)))} label={<span>{it.text}{it.qty && <span className="text-muted"> · {it.qty}</span>}</span>} />
            ))}
          </div>
          <ErrorBox error={err} />
        </div>
      )}
    </Modal>
  );
}

/* ---------- Cooking mode ---------- */

/** "45 min", "1 h", "10 minutes" in a step: the timer it offers. */
function stepMinutes(s: string): number {
  const h = s.match(/(\d+)\s*(?:h|heures?|hours?|hrs?|stunden?|horas?|ore|uur)\b/i);
  const m = s.match(/(\d+)\s*(?:min|minutes?|minuten?|minutos?|minuti|分钟)/i);
  return (h ? +h[1] * 60 : 0) + (m ? +m[1] : 0);
}

function beep() {
  try {
    const AC = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
    const ctx = new AC();
    for (let i = 0; i < 3; i++) {
      const o = ctx.createOscillator();
      o.frequency.value = 880;
      o.connect(ctx.destination);
      o.start(ctx.currentTime + i * 0.4);
      o.stop(ctx.currentTime + i * 0.4 + 0.25);
    }
    navigator.vibrate?.([300, 150, 300, 150, 300]);
  } catch { /* no sound */ }
}

function CookMode({ recipe, factor, onClose }: { recipe: Recipe; factor: number; onClose: () => void }) {
  // The steps, each with the heading it is under.
  const steps = useMemo(() => {
    const out: { text: string; heading: string }[] = [];
    let heading = "";
    for (const s of recipe.steps) {
      if (s.startsWith("#")) heading = s.replace(/^#+\s*/, "");
      else out.push({ text: s, heading });
    }
    return out;
  }, [recipe.steps]);
  const [i, setI] = useState(steps.length ? 0 : -1); // -1: the ingredients
  const [showIng, setShowIng] = useState(!steps.length);
  const [timer, setTimer] = useState<{ end: number; left: number } | null>(null);
  const go = (d: number) => setI((x) => Math.min(steps.length - 1, Math.max(0, x + d)));

  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
      else if (e.key === "ArrowRight" || e.key === "PageDown" || e.key === " ") { e.preventDefault(); go(1); } else if (e.key === "ArrowLeft" || e.key === "PageUp") { e.preventDefault(); go(-1); } else if (e.key === "i") setShowIng((v) => !v);
    };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  });

  // Keeps the screen on while cooking.
  useEffect(() => {
    let lock: { release: () => Promise<void> } | null = null;
    const nav = navigator as unknown as { wakeLock?: { request: (t: string) => Promise<{ release: () => Promise<void> }> } };
    const get = () => nav.wakeLock?.request("screen").then((l) => { lock = l; }).catch(() => {});
    void get();
    const vis = () => { if (document.visibilityState === "visible") void get(); };
    document.addEventListener("visibilitychange", vis);
    return () => { document.removeEventListener("visibilitychange", vis); void lock?.release().catch(() => {}); };
  }, []);

  useEffect(() => {
    if (!timer) return;
    const t = setInterval(() => {
      const left = Math.max(0, Math.round((timer.end - Date.now()) / 1000));
      if (left === 0) { clearInterval(t); beep(); }
      setTimer((x) => (x ? { ...x, left } : x));
    }, 500);
    return () => clearInterval(t);
  }, [timer?.end]); // eslint-disable-line react-hooks/exhaustive-deps

  const step = i >= 0 ? steps[i] : null;
  const mins = step ? stepMinutes(step.text) : 0;
  const mmss = (s: number) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
  return (
    <div role="dialog" aria-modal="true" aria-label={tr("Cooking mode")} className="fixed inset-0 z-[9500] flex flex-col bg-[#14110f] text-[#f7f2ec]">
      <div className="flex items-center gap-3 border-b border-white/10 px-4 py-3">
        <CookingPot size={22} className="shrink-0 text-orange-300" />
        <div className="min-w-0 flex-1 truncate text-[clamp(16px,2.2vw,26px)] font-semibold">{recipe.title}</div>
        {timer && <button type="button" onClick={() => setTimer(null)} className={cx("rounded-full px-4 py-2 font-mono text-[clamp(16px,2.4vw,28px)]", timer.left === 0 ? "animate-pulse bg-orange-500 text-black" : "bg-white/10")} title={tr("Stop the timer")}>{timer.left === 0 ? tr("Time's up!") : mmss(timer.left)}</button>}
        <button type="button" onClick={() => setShowIng((v) => !v)} className={cx("flex items-center gap-2 rounded-xl px-4 py-2 text-[clamp(14px,1.8vw,22px)]", showIng ? "bg-orange-400 text-black" : "bg-white/10")}><ListChecks size={20} />{tr("Ingredients")}</button>
        <button type="button" onClick={onClose} aria-label={tr("Close")} className="rounded-xl bg-white/10 p-2.5"><X size={24} /></button>
      </div>
      <div className="flex min-h-0 flex-1">
        {showIng && (
          <ul className={cx("min-h-0 overflow-y-auto border-white/10 p-5 text-[clamp(18px,2.4vw,32px)] leading-snug", steps.length ? "hidden w-[38%] border-r md:block" : "w-full")}>
            {recipe.ingredients.map((l, k) => {
              const ing = parseIngredient(l);
              return ing.heading ? <li key={k} className="mt-4 mb-1 text-[0.8em] font-semibold text-orange-300 first:mt-0">{ing.name}</li> : <li key={k} className="py-1">{scaleLine(l, factor, locale)}</li>;
            })}
          </ul>
        )}
        {step && (
          <div className={cx("flex min-h-0 flex-1 flex-col overflow-y-auto p-6 md:p-10", showIng && "max-md:hidden")}>
            <div className="text-[clamp(14px,1.8vw,22px)] text-orange-300">{step.heading ? `${step.heading} · ` : ""}{tr("Step {0} of {1}", i + 1, steps.length)}</div>
            <p className="mt-4 whitespace-pre-line text-[clamp(26px,4.2vw,60px)] leading-[1.25] font-medium">{step.text}</p>
            {mins > 0 && mins <= 24 * 60 && (
              <button type="button" onClick={() => setTimer({ end: Date.now() + mins * 60_000, left: mins * 60 })} className="mt-8 flex w-fit items-center gap-2 rounded-xl bg-white/10 px-5 py-3 text-[clamp(16px,2vw,26px)] hover:bg-white/20">
                <Timer size={24} />{tr("Start a timer: {0}", minutes(mins))}
              </button>
            )}
          </div>
        )}
      </div>
      {steps.length > 0 && (
        <div className="flex gap-3 border-t border-white/10 p-3">
          <button type="button" disabled={i <= 0} onClick={() => go(-1)} className="flex flex-1 items-center justify-center gap-2 rounded-2xl bg-white/10 py-4 text-[clamp(18px,2.4vw,30px)] disabled:opacity-30"><ChevronLeft size={30} />{tr("Previous")}</button>
          <button type="button" disabled={i >= steps.length - 1} onClick={() => go(1)} className="flex flex-[2] items-center justify-center gap-2 rounded-2xl bg-orange-400 py-4 text-[clamp(18px,2.4vw,30px)] font-semibold text-black disabled:opacity-30">{tr("Next")}<ChevronRight size={30} /></button>
        </div>
      )}
    </div>
  );
}

/* ---------- One recipe ---------- */

function RecipeView({ id, onBack, onDeleted }: { id: string; onBack: () => void; onDeleted: () => void }) {
  const qc = useQueryClient();
  const { toast, confirm } = useUI();
  const q = useQuery({ queryKey: ["recipe", id], queryFn: () => api.get<Recipe>(`/api/recipes/${id}`) });
  const r = q.data;
  const [servings, setServings] = useState(0);
  const [modal, setModal] = useState<null | "edit" | "share" | "shop" | "cook">(null);
  const [photo, setPhoto] = useState(0);
  const [done, setDone] = useState<Set<number>>(new Set());
  const [uploading, setUploading] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  useEffect(() => { if (r && !servings) setServings(r.servings || 1); }, [r, servings]);
  const refresh = () => { void qc.invalidateQueries({ queryKey: ["recipe", id] }); void qc.invalidateQueries({ queryKey: ["recipes"] }); };
  const fav = useAction((on: boolean) => api.put(`/api/recipes/${id}/favorite`, { favorite: on }));
  if (q.isLoading) return <Spinner />;
  if (q.error || !r) return <div className="p-4"><Button icon={<ArrowLeft size={16} />} onClick={onBack}>{tr("All recipes")}</Button><div className="mt-4"><ErrorBox error={q.error} /></div></div>;

  const base = r.servings || 1;
  const factor = servings / base;
  const shown = r.photos[Math.min(photo, r.photos.length - 1)];
  const addPhotos = async (files: FileList | null) => {
    if (!files?.length) return;
    setUploading(true);
    try {
      for (const f of Array.from(files)) await uploadPhoto(r.id, f);
      toast(tr("Photo added"));
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setUploading(false);
      refresh();
    }
  };
  const del = async () => {
    if (!(await confirm({ title: tr("Delete this recipe?"), text: tr("\"{0}\" and its photos will be deleted for everyone it is shared with.", r.title), confirm: tr("Delete"), danger: true }))) return;
    try {
      await api.del(`/api/recipes/${r.id}`);
      toast(tr("Recipe deleted"));
      onDeleted();
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
  };
  const link = r.source ? safeLink(r.source) : null;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2">
        <Button icon={<ArrowLeft size={16} />} onClick={onBack}>{tr("All recipes")}</Button>
        <div className="flex-1" />
        <IconButton title={r.favorite ? tr("Remove from favourites") : tr("Add to favourites")} onClick={() => fav.mutate(!r.favorite)}>
          <Star size={18} className={r.favorite ? "fill-amber-400 text-amber-400" : ""} />
        </IconButton>
        {r.mine && <IconButton title={tr("Share")} onClick={() => setModal("share")}><Share2 size={17} /></IconButton>}
        {r.canEdit && <IconButton title={tr("Change the recipe")} onClick={() => setModal("edit")}><Pencil size={17} /></IconButton>}
        {r.mine && <IconButton title={tr("Delete")} onClick={del}><Trash2 size={17} /></IconButton>}
      </div>

      <div className="grid gap-5 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
        <div className="space-y-3">
          <div className="card overflow-hidden">
            {shown ? <img src={photoURL(r.id, shown.id)} alt={r.title} className="aspect-[4/3] w-full object-cover" /> : <Cover r={r} className="aspect-[4/3] w-full" />}
          </div>
          {(r.photos.length > 1 || r.canEdit) && (
            <div className="flex flex-wrap items-center gap-2">
              {r.photos.map((p, k) => (
                <div key={p.id} className="group relative">
                  <button type="button" onClick={() => setPhoto(k)} className={cx("block h-16 w-16 overflow-hidden rounded-lg border-2", k === photo ? "border-accent" : "border-transparent")} aria-label={tr("Photo {0}", k + 1)}>
                    <img src={photoURL(r.id, p.id)} alt="" loading="lazy" className="h-full w-full object-cover" />
                  </button>
                  {r.canEdit && k === photo && (
                    <div className="mt-1 flex gap-1">
                      {k > 0 && <button type="button" className="text-[11px] text-accent" onClick={async () => { await api.put(`/api/recipes/${r.id}/cover`, { photo: p.id }); setPhoto(0); refresh(); }}>{tr("Cover")}</button>}
                      <button type="button" className="text-[11px] text-danger" onClick={async () => { await api.del(`/api/recipes/${r.id}/photos/${p.id}`); setPhoto(0); refresh(); }}>{tr("Remove")}</button>
                    </div>
                  )}
                </div>
              ))}
              {r.canEdit && r.photos.length < 12 && (
                <>
                  <input ref={fileRef} type="file" accept="image/jpeg,image/png,image/webp,image/gif" multiple className="hidden" onChange={(e) => { void addPhotos(e.target.files); e.target.value = ""; }} />
                  <Button size="sm" icon={<ImagePlus size={15} />} loading={uploading} onClick={() => fileRef.current?.click()}>{tr("Add a photo")}</Button>
                </>
              )}
            </div>
          )}
        </div>

        <div className="space-y-4">
          <div>
            <h1 className="text-[24px] font-semibold leading-tight">{r.title}</h1>
            {!r.mine && <p className="mt-1 text-[12.5px] text-muted">{tr("Shared by {0}", r.owner)}{!r.canEdit && ` · ${tr("read only")}`}</p>}
            <TimeLine r={r} className="mt-2" />
            {r.description && <p className="mt-3 whitespace-pre-line text-[14px]">{r.description}</p>}
            {r.tags.length > 0 && <div className="mt-3 flex flex-wrap gap-1.5">{r.tags.map((t) => <Badge key={t}>{t}</Badge>)}</div>}
          </div>
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" icon={<CookingPot size={16} />} onClick={() => setModal("cook")}>{tr("Cooking mode")}</Button>
            <Button icon={<ShoppingCart size={16} />} disabled={!r.ingredients.length} onClick={() => setModal("shop")}>{tr("Add to the shopping list")}</Button>
          </div>

          <div className="card p-4">
            <div className="mb-3 flex flex-wrap items-center gap-3">
              <h2 className="flex-1 text-[16px] font-semibold">{tr("Ingredients")}</h2>
              <div className="flex items-center gap-1.5" role="group" aria-label={r.servings ? tr("Servings") : tr("Quantities")}>
                <IconButton title={tr("Fewer")} disabled={servings <= 1} onClick={() => setServings(Math.max(1, servings - 1))}><Minus size={15} /></IconButton>
                <span className="min-w-[90px] text-center text-[13.5px] font-medium">{r.servings ? trn(servings, "{0} serving", "{0} servings", servings) : tr("Quantities ×{0}", servings)}</span>
                <IconButton title={tr("More")} disabled={servings >= 1000} onClick={() => setServings(servings + 1)}><Plus size={15} /></IconButton>
              </div>
            </div>
            {r.ingredients.length ? (
              <ul className="space-y-1.5 text-[14px]">
                {r.ingredients.map((l, k) => {
                  const ing = parseIngredient(l);
                  if (ing.heading) return <li key={k} className="pt-2 text-[12.5px] font-semibold uppercase tracking-wide text-muted">{ing.name}</li>;
                  const on = done.has(k);
                  return (
                    <li key={k}>
                      <label className="flex cursor-pointer items-start gap-2.5">
                        <input type="checkbox" className="mt-1 h-4 w-4 shrink-0 accent-[var(--accent)]" checked={on} onChange={() => { const n = new Set(done); if (on) n.delete(k); else n.add(k); setDone(n); }} />
                        <span className={on ? "text-muted line-through" : ""}>{scaleLine(l, factor, locale)}</span>
                      </label>
                    </li>
                  );
                })}
              </ul>
            ) : <p className="text-[13px] text-muted">{tr("No ingredients written yet.")}</p>}
          </div>
        </div>
      </div>

      <div className="card p-4">
        <h2 className="mb-3 text-[16px] font-semibold">{tr("Steps")}</h2>
        {r.steps.length ? (
          <ol className="space-y-3 text-[14.5px]">
            {(() => {
              let n = 0;
              return r.steps.map((s, k) => s.startsWith("#")
                ? <li key={k} className="pt-2 text-[13px] font-semibold uppercase tracking-wide text-muted">{s.replace(/^#+\s*/, "")}</li>
                : <li key={k} className="flex gap-3"><span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[13px] font-semibold text-accent">{++n}</span><p className="whitespace-pre-line pt-0.5">{s}</p></li>);
            })()}
          </ol>
        ) : <p className="text-[13px] text-muted">{tr("No steps written yet.")}</p>}
        {r.notes && <div className="mt-4 rounded-lg bg-panel-2 p-3 text-[13.5px]"><div className="mb-1 font-medium">{tr("Tips")}</div><p className="whitespace-pre-line">{r.notes}</p></div>}
        {link && <p className="mt-4 text-[12.5px] text-muted">{tr("Source:")} <a href={link} target="_blank" rel="noopener noreferrer nofollow" className="break-all text-accent underline">{new URL(link).hostname}</a></p>}
      </div>

      {modal === "edit" && <EditModal recipe={r} onClose={() => setModal(null)} onSaved={(n) => { qc.setQueryData(["recipe", id], n); setModal(null); }} />}
      {modal === "share" && <ShareModal recipe={r} onClose={() => setModal(null)} />}
      {modal === "shop" && <ShoppingModal recipe={r} factor={factor} onClose={() => setModal(null)} />}
      {modal === "cook" && <CookMode recipe={r} factor={factor} onClose={() => setModal(null)} />}
    </div>
  );
}

/* ---------- The page ---------- */

export default function RecipesPage({ me }: { me: Me }) {
  const qc = useQueryClient();
  const [search, setSearch] = useState("");
  const [debounced, setDebounced] = useState("");
  const [filter, setFilter] = useState<Filter>({ kind: "all" });
  const [open, setOpen] = useState<string | null>(() => new URLSearchParams(location.search).get("r"));
  // Opened from the global search.
  useItemIntent("recipes", setOpen);
  const [modal, setModal] = useState<null | "new" | "import" | "settings">(null);
  useEffect(() => { const t = setTimeout(() => setDebounced(search.trim()), 250); return () => clearTimeout(t); }, [search]);
  const tag = filter.kind === "tag" ? filter.value : "";
  const list = useQuery({
    queryKey: ["recipes", debounced, tag],
    queryFn: () => api.get<RecipeList>(`/api/recipes?${new URLSearchParams({ q: debounced, tag })}`),
    placeholderData: (p) => p,
  });
  const admin = me.role === "admin";

  // The open recipe is in the address (?r=), so a link or a reload opens it.
  useEffect(() => {
    const u = new URL(location.href);
    if (open) u.searchParams.set("r", open); else u.searchParams.delete("r");
    if (u.href !== location.href) history.replaceState(history.state, "", u);
  }, [open]);

  const opened = (r: Recipe) => {
    qc.setQueryData(["recipe", r.id], r);
    void qc.invalidateQueries({ queryKey: ["recipes"] });
    setModal(null);
    setOpen(r.id);
  };

  if (list.error instanceof ApiError && list.error.status === 403) {
    return (
      <div>
        <PageHeader title={tr("Recipes")} icon={<ChefHat size={20} />} />
        <Empty icon={<ChefHat />} title={tr("The Recipes app is turned off")} text={admin ? tr("Turn it on to let everyone keep and share their recipes.") : tr("An administrator turned it off.")}
          action={admin ? <Button variant="primary" onClick={async () => { await api.put("/api/recipes/settings", { off: false }); void qc.invalidateQueries(); }}>{tr("Turn on")}</Button> : undefined} />
      </div>
    );
  }

  const data = list.data;
  if (open) {
    return <RecipeView key={open} id={open} onBack={() => setOpen(null)} onDeleted={() => { setOpen(null); void qc.invalidateQueries({ queryKey: ["recipes"] }); }} />;
  }

  const shown = (data?.recipes ?? []).filter((r) => filter.kind === "fav" ? r.favorite : filter.kind === "mine" ? r.mine : filter.kind === "shared" ? !r.mine : true);
  const chip = (label: ReactNode, f: Filter, icon: ReactNode, key: string) => {
    const on = filter.kind === f.kind && ("value" in f ? "value" in filter && filter.value === f.value : true);
    return <button key={key} type="button" aria-pressed={on} onClick={() => setFilter(on && f.kind === "tag" ? { kind: "all" } : f)} className={cx("flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[13px] whitespace-nowrap", on ? "bg-accent-soft text-accent" : "text-muted hover:bg-panel-2 hover:text-fg")}>{icon}<span>{label}</span></button>;
  };

  return (
    <div className="space-y-4">
      <PageHeader title={tr("Recipes")} subtitle={tr("Your family recipes, ready to cook and to share.")} icon={<ChefHat size={20} />} actions={<>
        {admin && <IconButton title={tr("Recipes settings")} onClick={() => setModal("settings")}><Settings size={17} /></IconButton>}
        {data?.canImport && <Button icon={<Globe size={16} />} onClick={() => setModal("import")}>{tr("Import from the web")}</Button>}
        <Button variant="primary" icon={<Plus size={16} />} onClick={() => setModal("new")}>{tr("New recipe")}</Button>
      </>} />
      <div className="space-y-2">
        <label className="flex max-w-xl items-center gap-2 rounded-lg bg-panel-2 px-2.5">
          <Search size={15} className="text-muted" />
          <input className="h-9 min-w-0 flex-1 bg-transparent text-[13.5px] outline-none" type="search" placeholder={tr("Search a recipe or an ingredient")} aria-label={tr("Search a recipe or an ingredient")} value={search} onChange={(e) => setSearch(e.target.value)} />
        </label>
        <div className="flex gap-1 overflow-x-auto pb-0.5">
          {chip(tr("All"), { kind: "all" }, <ChefHat size={14} />, "all")}
          {chip(tr("Favourites"), { kind: "fav" }, <Star size={14} />, "fav")}
          {chip(tr("Mine"), { kind: "mine" }, <Pencil size={14} />, "mine")}
          {chip(tr("Shared with me"), { kind: "shared" }, <Users size={14} />, "shared")}
          {data?.tags.map((t) => chip(t, { kind: "tag", value: t }, <Hash size={14} />, "t:" + t))}
        </div>
      </div>
      {list.isLoading ? <Spinner /> : list.error ? <ErrorBox error={list.error} /> : !shown.length ? (
        <Empty icon={<ChefHat />} title={debounced || filter.kind !== "all" ? tr("No recipe found") : tr("No recipe yet")}
          text={debounced || filter.kind !== "all" ? tr("Try another word or filter.") : tr("Write your first recipe, or import one from a cooking site.")}
          action={!debounced && filter.kind === "all" ? <Button variant="primary" icon={<Plus size={16} />} onClick={() => setModal("new")}>{tr("New recipe")}</Button> : undefined} />
      ) : (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
          {shown.map((r) => (
            <button key={r.id} type="button" onClick={() => setOpen(r.id)} className="card group overflow-hidden text-left transition hover:ring-2 hover:ring-accent/40">
              <div className="relative">
                <Cover r={r} className="aspect-[16/10] w-full" />
                {r.favorite && <Star size={18} className="absolute top-2 right-2 fill-amber-400 text-amber-400 drop-shadow" aria-label={tr("Favourite")} />}
              </div>
              <div className="space-y-1 p-3">
                <div className="truncate text-[14.5px] font-semibold">{r.title}</div>
                <TimeLine r={r} />
                <div className="flex items-center gap-1.5 text-[12px] text-muted">
                  {!r.mine && <span className="inline-flex items-center gap-1"><Share2 size={12} />{r.owner}</span>}
                  {r.mine && r.shared && <span className="inline-flex items-center gap-1"><Users size={12} />{tr("Shared")}</span>}
                  {r.tags.slice(0, 3).map((t) => <span key={t} className="truncate">#{t}</span>)}
                </div>
              </div>
            </button>
          ))}
        </div>
      )}
      {data && data.space.used > 0 && <p className="text-[11.5px] text-muted">{tr("Space used by your recipes: {0} of {1}", bytes(data.space.used), bytes(data.space.limit))}</p>}
      {modal === "new" && <EditModal onClose={() => setModal(null)} onSaved={opened} />}
      {modal === "import" && <ImportModal onClose={() => setModal(null)} onDone={opened} />}
      {modal === "settings" && <SettingsModal onClose={() => setModal(null)} />}
    </div>
  );
}
