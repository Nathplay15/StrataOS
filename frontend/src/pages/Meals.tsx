// Meal planning (api/h_meals.go): the family's meals of the week, from the
// recipes of the Recipes app or written freely, with the number of
// servings of each. A meal is dragged to another day (or moved with its
// "Move" fields on a phone); the week's recipes make the shopping list of
// the Lists app (scaled to the servings, the same products added up).
// On a phone the days are one under the other.
import { useMemo, useState, type DragEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  BookOpen, CalendarRange, ChefHat, ChevronLeft, ChevronRight, Copy, Eraser, Globe, Lock, Minus, Pencil, Plus, Settings as Cog, Share2, ShoppingCart, Trash2, User, Users, UtensilsCrossed,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useAction } from "../lib/hooks";
import type { Me } from "../lib/types";
import { cx } from "../lib/format";
import { locale, srv, tr, trn } from "../lib/i18n";
import { scaleLine } from "../lib/recipes";
import { ALL_SLOTS, addDays, isoDay, mergeShopping, parseDay, weekDays, weekStart, type ShoppingLine, type Slot } from "../lib/meals";
import { Button, Checkbox, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, PageHeader, Select, Spinner, Switch, useUI } from "../components/ui";

type ShareMode = "private" | "people" | "group" | "all";
interface PlanShare { mode: ShareMode; users?: string[]; group?: string }
interface Plan { id: string; name: string; owner: string; mine: boolean; share: PlanShare; servings: number; slots: Slot[]; rev: number }
interface Meal {
  id: string; day: string; slot: Slot; recipe?: string; title: string; servings: number; note?: string; addedBy?: string;
  recipeOk: boolean; cover: string; recipeServings: number;
}
interface PlanList { plans: Plan[]; recipes: boolean; today: string }
interface Week { plan: Plan; from: string; to: string; meals: Meal[] }
interface RecipeSummary { id: string; title: string; servings: number; cover: string; tags: string[] }
interface RecipeFull { id: string; title: string; servings: number; ingredients: string[]; steps: string[]; photos: { id: string }[] }
interface Ingredients {
  meals: { id: string; title: string; servings: number; recipeServings: number; ingredients: string[] }[];
  others: { id: string; day: string; title: string; why: "text" | "hidden" }[];
}
interface ShoppingList { id: string; name: string; kind: string }

const slotLabel = (s: Slot) => ({ breakfast: tr("Breakfast"), lunch: tr("Lunch"), snack: tr("Snack"), dinner: tr("Dinner") })[s];
const dayLong = (d: string) => parseDay(d).toLocaleDateString(locale, { weekday: "long", day: "numeric", month: "long" });
const dayShort = (d: string) => parseDay(d).toLocaleDateString(locale, { day: "numeric", month: "short" });
const weekday = (d: string) => parseDay(d).toLocaleDateString(locale, { weekday: "long" });
const coverURL = (m: { recipe?: string; cover: string }) => `/api/recipes/${m.recipe}/photos/${m.cover}`;
const servingsLabel = (n: number) => trn(n, "{0} serving", "{0} servings", n);
const shareIcon = (m: ShareMode, size = 13) => (m === "private" ? <Lock size={size} /> : m === "all" ? <Globe size={size} /> : m === "group" ? <Users size={size} /> : <User size={size} />);
const MEAL_TYPE = "application/x-strata-meal";

export default function Meals({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const [planId, setPlanId] = useState<string>(() => localStorage.getItem("strata-meals-plan") ?? "");
  const [from, setFrom] = useState(() => weekStart(isoDay(new Date())));
  const [modal, setModal] = useState<null | "new" | "plan" | "shop" | "settings">(null);
  const [adding, setAdding] = useState<{ day: string; slot: Slot } | null>(null);
  const [editing, setEditing] = useState<Meal | null>(null);
  const [peek, setPeek] = useState<Meal | null>(null);

  const plans = useQuery({ queryKey: ["meals"], queryFn: () => api.get<PlanList>("/api/meals"), retry: false });
  const all = plans.data?.plans ?? [];
  const plan = all.find((p) => p.id === planId) ?? all[0];
  const choose = (id: string) => { setPlanId(id); localStorage.setItem("strata-meals-plan", id); };

  const header = (
    <PageHeader title={tr("Meal planning")} subtitle={tr("The week's meals from the family's recipes, and the shopping list that goes with them.")} icon={<UtensilsCrossed size={20} />}
      actions={<>
        {plan?.mine && <Button icon={<Share2 size={15} />} onClick={() => setModal("plan")}>{tr("Plan and sharing")}</Button>}
        {all.length > 0 && <Button icon={<Plus size={15} />} onClick={() => setModal("new")}>{tr("New plan")}</Button>}
        {admin && <Button icon={<Cog size={15} />} onClick={() => setModal("settings")}>{tr("Settings")}</Button>}
      </>} />
  );

  const off = plans.error instanceof ApiError && plans.error.status === 403;
  if (plans.isLoading) return <Spinner />;
  if (off) {
    return (
      <div>
        {header}
        <Empty icon={<UtensilsCrossed size={30} />} title={tr("The Meal planning app is turned off")} text={admin ? tr("Turn it on to let every account plan the family's meals.") : tr("An administrator turned it off on this NAS.")}
          action={admin ? <Button variant="primary" onClick={() => setModal("settings")}>{tr("Turn on")}</Button> : undefined} />
        {modal === "settings" && <SettingsModal off onClose={() => setModal(null)} />}
      </div>
    );
  }

  return (
    <div>
      {header}
      <ErrorBox error={plans.error} />
      {!plan ? (
        <Empty icon={<CalendarRange size={30} />} title={tr("Plan the family's meals")} text={tr("Choose the meals of each day from your recipes or write them freely, then make the shopping list in one click.")}
          action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setModal("new")}>{tr("Start a meal plan")}</Button>} />
      ) : (
        <PlanWeek plan={plan} plans={all} recipesOn={plans.data?.recipes ?? false} today={plans.data?.today ?? isoDay(new Date())} from={from} setFrom={setFrom} choose={choose}
          onAdd={(day, slot) => setAdding({ day, slot })} onEdit={setEditing} onPeek={setPeek} onShop={() => setModal("shop")} />
      )}
      {modal === "new" && <PlanModal plan={null} onClose={() => setModal(null)} onSaved={(p) => { choose(p.id); setModal(null); }} />}
      {modal === "plan" && plan && <PlanModal plan={plan} onClose={() => setModal(null)} onSaved={() => setModal(null)} />}
      {modal === "shop" && plan && <ShoppingModal plan={plan} from={from} onClose={() => setModal(null)} />}
      {modal === "settings" && <SettingsModal off={false} onClose={() => setModal(null)} />}
      {adding && plan && <MealModal plan={plan} meal={null} day={adding.day} slot={adding.slot} recipesOn={plans.data?.recipes ?? false} onClose={() => setAdding(null)} />}
      {editing && plan && <MealModal plan={plan} meal={editing} day={editing.day} slot={editing.slot} recipesOn={plans.data?.recipes ?? false} onClose={() => setEditing(null)} />}
      {peek && <RecipePeek meal={peek} onClose={() => setPeek(null)} />}
    </div>
  );
}

/* ---------- The week ---------- */

function PlanWeek({ plan, plans, recipesOn, today, from, setFrom, choose, onAdd, onEdit, onPeek, onShop }: {
  plan: Plan; plans: Plan[]; recipesOn: boolean; today: string; from: string; setFrom: (d: string) => void; choose: (id: string) => void;
  onAdd: (day: string, slot: Slot) => void; onEdit: (m: Meal) => void; onPeek: (m: Meal) => void; onShop: () => void;
}) {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  const week = useQuery({ queryKey: ["meals", plan.id, from], queryFn: () => api.get<Week>(`/api/meals/${plan.id}?from=${from}&days=7`), refetchInterval: 60_000 });
  const days = weekDays(from);
  const meals = week.data?.meals ?? [];
  const [over, setOver] = useState("");
  const refresh = () => qc.invalidateQueries({ queryKey: ["meals"] });

  const move = async (id: string, day: string, slot: Slot) => {
    const m = meals.find((x) => x.id === id);
    if (!m || (m.day === day && m.slot === slot)) return;
    // Shown at once; the server's answer follows.
    qc.setQueryData<Week>(["meals", plan.id, from], (w) => (w ? { ...w, meals: w.meals.map((x) => (x.id === id ? { ...x, day, slot } : x)) } : w));
    try {
      await api.put(`/api/meals/${plan.id}/meals/${id}`, { day, slot });
    } catch (e) {
      toast(srv((e as Error).message), "error");
    }
    void refresh();
  };
  const servings = async (m: Meal, n: number) => {
    if (n < 1 || n > 50) return;
    qc.setQueryData<Week>(["meals", plan.id, from], (w) => (w ? { ...w, meals: w.meals.map((x) => (x.id === m.id ? { ...x, servings: n } : x)) } : w));
    try {
      await api.put(`/api/meals/${plan.id}/meals/${m.id}`, { servings: n });
    } catch (e) {
      toast(srv((e as Error).message), "error");
      void refresh();
    }
  };
  const copy = useAction(() => api.post<{ copied: number }>(`/api/meals/${plan.id}/copy`, { from: addDays(from, -7), to: from, days: 7 }), {
    success: (r) => (r.copied ? trn(r.copied, "{0} meal copied from last week", "{0} meals copied from last week", r.copied) : tr("Nothing to copy: last week is empty or already here.")),
  });
  const clear = useAction(() => api.post(`/api/meals/${plan.id}/clear?from=${from}&days=7`), { success: tr("The week is empty") });

  const drop = (e: DragEvent, day: string, slot: Slot) => {
    e.preventDefault();
    setOver("");
    const id = e.dataTransfer.getData(MEAL_TYPE);
    if (id) void move(id, day, slot);
  };
  const thisWeek = weekStart(today);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        {plans.length > 1 && (
          <Select value={plan.id} aria-label={tr("Meal plan")} onChange={(e) => choose(e.target.value)} className="w-auto">
            {plans.map((p) => <option key={p.id} value={p.id}>{p.name}{p.mine ? "" : ` (${p.owner})`}</option>)}
          </Select>
        )}
        <div className="flex items-center gap-1">
          <IconButton title={tr("Previous week")} onClick={() => setFrom(addDays(from, -7))}><ChevronLeft size={18} /></IconButton>
          <span className="min-w-[11rem] text-center text-[14px] font-medium">{tr("Week of {0}", dayShort(from))}</span>
          <IconButton title={tr("Next week")} onClick={() => setFrom(addDays(from, 7))}><ChevronRight size={18} /></IconButton>
        </div>
        {from !== thisWeek && <Button size="sm" onClick={() => setFrom(thisWeek)}>{tr("This week")}</Button>}
        <span className="flex items-center gap-1 text-[12px] text-muted">{shareIcon(plan.share.mode)}{plan.mine ? "" : tr("Shared by {0}", plan.owner)}</span>
        <div className="ml-auto flex flex-wrap gap-2">
          <Button icon={<Copy size={15} />} loading={copy.isPending} onClick={() => copy.mutate()}>{tr("Copy last week")}</Button>
          {meals.length > 0 && <Button icon={<Eraser size={15} />} onClick={async () => { if (await confirm({ title: tr("Empty this week?"), text: tr("The meals of this week are removed from the plan (the recipes stay)."), danger: true, confirm: tr("Empty") })) clear.mutate(); }}>{tr("Empty the week")}</Button>}
          <Button variant="primary" icon={<ShoppingCart size={15} />} disabled={!meals.length} onClick={onShop}>{tr("Shopping list")}</Button>
        </div>
      </div>
      <ErrorBox error={week.error} />
      {!recipesOn && <Notice>{tr("The Recipes app is turned off: write the meals freely.")}</Notice>}
      {week.isLoading ? <Spinner /> : (
        <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-4 2xl:grid-cols-7">
          {days.map((day) => (
            <section key={day} aria-label={dayLong(day)} className={cx("rounded-2xl border bg-panel p-2.5", day === today ? "border-accent" : "border-line")}>
              <h3 className="mb-2 flex items-baseline justify-between px-1">
                <span className="text-[14px] font-semibold capitalize">{weekday(day)}</span>
                <span className={cx("text-[12px]", day === today ? "font-medium text-accent" : "text-muted")}>{day === today ? tr("Today") : dayShort(day)}</span>
              </h3>
              <div className="space-y-2">
                {plan.slots.map((slot) => {
                  const key = `${day}/${slot}`;
                  const here = meals.filter((m) => m.day === day && m.slot === slot);
                  return (
                    <div key={slot} onDragOver={(e) => { if (e.dataTransfer.types.includes(MEAL_TYPE)) { e.preventDefault(); setOver(key); } }}
                      onDragLeave={() => setOver((o) => (o === key ? "" : o))} onDrop={(e) => drop(e, day, slot)}
                      className={cx("rounded-xl border border-dashed p-1.5 transition-colors", over === key ? "border-accent bg-accent-soft/40" : "border-transparent")}>
                      <div className="flex items-center justify-between px-1">
                        <span className="text-[11.5px] font-medium uppercase tracking-wide text-muted">{slotLabel(slot)}</span>
                        <button type="button" className="rounded-md p-1 text-muted hover:bg-hover hover:text-fg" title={tr("Add a meal")} aria-label={tr("Add a meal for {0}, {1}", slotLabel(slot), dayLong(day))} onClick={() => onAdd(day, slot)}><Plus size={15} /></button>
                      </div>
                      {here.map((m) => <MealCard key={m.id} m={m} onEdit={() => onEdit(m)} onPeek={() => onPeek(m)} onServings={(n) => void servings(m, n)} />)}
                    </div>
                  );
                })}
              </div>
            </section>
          ))}
        </div>
      )}
      <p className="text-[12px] text-muted">{tr("Drag a meal to another day to move it, or open it to change its day.")}</p>
    </div>
  );
}

function MealCard({ m, onEdit, onPeek, onServings }: { m: Meal; onEdit: () => void; onPeek: () => void; onServings: (n: number) => void }) {
  return (
    <div draggable onDragStart={(e) => { e.dataTransfer.setData(MEAL_TYPE, m.id); e.dataTransfer.effectAllowed = "move"; }}
      className="group mt-1 cursor-grab rounded-lg border border-line bg-bg p-2 active:cursor-grabbing">
      <div className="flex items-start gap-2">
        {m.recipeOk && m.cover && <img src={coverURL(m)} alt="" loading="lazy" className="h-9 w-9 shrink-0 rounded-md object-cover" />}
        <button type="button" className="min-w-0 flex-1 text-left text-[13.5px] font-medium leading-snug hover:underline" onClick={m.recipeOk ? onPeek : onEdit}>
          {m.recipeOk && <ChefHat size={12} className="mr-1 inline text-accent" aria-label={tr("Recipe")} />}{m.title}
        </button>
        <IconButton title={tr("Change")} className="-m-1 opacity-60 group-hover:opacity-100" onClick={onEdit}><Pencil size={13} /></IconButton>
      </div>
      {m.note && <p className="mt-1 text-[12px] text-muted">{m.note}</p>}
      <div className="mt-1.5 flex items-center gap-1 text-[12px] text-muted">
        <button type="button" className="rounded p-0.5 hover:bg-hover disabled:opacity-40" disabled={m.servings <= 1} aria-label={tr("One serving less")} onClick={() => onServings(m.servings - 1)}><Minus size={12} /></button>
        <span>{servingsLabel(m.servings)}</span>
        <button type="button" className="rounded p-0.5 hover:bg-hover disabled:opacity-40" disabled={m.servings >= 50} aria-label={tr("One serving more")} onClick={() => onServings(m.servings + 1)}><Plus size={12} /></button>
      </div>
    </div>
  );
}

/* ---------- A meal ---------- */

function MealModal({ plan, meal, day, slot, recipesOn, onClose }: { plan: Plan; meal: Meal | null; day: string; slot: Slot; recipesOn: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [kind, setKind] = useState<"recipe" | "text">(meal ? (meal.recipe ? "recipe" : "text") : recipesOn ? "recipe" : "text");
  const [q, setQ] = useState("");
  const [recipe, setRecipe] = useState<{ id: string; title: string } | null>(meal?.recipe ? { id: meal.recipe, title: meal.title } : null);
  const [title, setTitle] = useState(meal && !meal.recipe ? meal.title : "");
  const [f, setF] = useState({ day, slot, servings: meal?.servings ?? plan.servings, note: meal?.note ?? "" });
  const lockedRecipe = !!meal?.recipe && !meal.recipeOk;
  const found = useQuery({
    queryKey: ["meals-recipes", q], enabled: recipesOn && kind === "recipe" && !lockedRecipe,
    queryFn: () => api.get<{ recipes: RecipeSummary[] }>(`/api/recipes?q=${encodeURIComponent(q)}`), retry: false,
  });
  const close = () => { void qc.invalidateQueries({ queryKey: ["meals"] }); onClose(); };
  const body = () => {
    const b: Record<string, unknown> = { day: f.day, slot: f.slot, servings: f.servings, note: f.note };
    if (lockedRecipe) return b;
    if (kind === "recipe") b.recipe = recipe?.id ?? "";
    else { b.recipe = ""; b.title = title; }
    return b;
  };
  const save = useAction(() => (meal ? api.put(`/api/meals/${plan.id}/meals/${meal.id}`, body()) : api.post(`/api/meals/${plan.id}/meals`, body())), {
    success: meal ? tr("Meal saved") : tr("Meal added"), onDone: close,
  });
  const del = useAction(() => api.del(`/api/meals/${plan.id}/meals/${meal!.id}`), { success: tr("Meal removed"), onDone: close });
  const valid = f.day !== "" && (lockedRecipe || (kind === "recipe" ? !!recipe : title.trim() !== ""));
  const days = weekDays(weekStart(f.day || day));

  return (
    <Modal open onClose={onClose} title={meal ? tr("Change the meal") : tr("Add a meal")}
      footer={<>
        {meal && <Button variant="danger" icon={<Trash2 size={15} />} loading={del.isPending} onClick={() => del.mutate()} className="mr-auto">{tr("Remove")}</Button>}
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>{meal ? tr("Save") : tr("Add")}</Button>
      </>}>
      <div className="space-y-4">
        {lockedRecipe ? (
          <Notice>{tr("\"{0}\" is a recipe that is not shared with you: you can move it or change its servings.", meal!.title)}</Notice>
        ) : (
          <>
            {recipesOn && (
              <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label={tr("What is on the menu")}>
                {(["recipe", "text"] as const).map((k) => (
                  <button key={k} type="button" role="radio" aria-checked={kind === k} onClick={() => setKind(k)}
                    className={cx("flex items-center justify-center gap-2 rounded-xl border p-2.5 text-[13.5px]", kind === k ? "border-accent bg-accent-soft/40 font-medium" : "border-line")}>
                    {k === "recipe" ? <><ChefHat size={15} />{tr("A recipe")}</> : <><Pencil size={15} />{tr("Something else")}</>}
                  </button>
                ))}
              </div>
            )}
            {kind === "recipe" ? (
              <div className="space-y-2">
                {recipe && <p className="text-[13.5px]">{tr("Chosen: {0}", recipe.title)}</p>}
                <Input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder={tr("Search a recipe by name, tag or ingredient")} aria-label={tr("Search a recipe")} />
                <ErrorBox error={found.error} />
                <div className="max-h-60 space-y-1 overflow-y-auto">
                  {(found.data?.recipes ?? []).slice(0, 50).map((r) => (
                    <button key={r.id} type="button" onClick={() => setRecipe({ id: r.id, title: r.title })}
                      className={cx("flex w-full items-center gap-2 rounded-lg border p-2 text-left text-[13.5px]", recipe?.id === r.id ? "border-accent bg-accent-soft/40" : "border-line hover:bg-hover")}>
                      {r.cover ? <img src={`/api/recipes/${r.id}/photos/${r.cover}`} alt="" loading="lazy" className="h-8 w-8 rounded object-cover" /> : <ChefHat size={16} className="m-2 text-muted" />}
                      <span className="flex-1">{r.title}</span>
                      {r.servings > 0 && <span className="text-[12px] text-muted">{servingsLabel(r.servings)}</span>}
                    </button>
                  ))}
                  {found.isSuccess && !found.data.recipes.length && <p className="p-2 text-[13px] text-muted">{q ? tr("No recipe found.") : tr("No recipe yet: add some in the Recipes app, or choose \"Something else\".")}</p>}
                </div>
              </div>
            ) : (
              <Field label={tr("Meal")}><Input autoFocus value={title} maxLength={120} placeholder={tr("For example: pizza night, leftovers, at grandma's")} onChange={(e) => setTitle(e.target.value)} /></Field>
            )}
          </>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field label={tr("Day")}>
            <Select value={f.day} onChange={(e) => setF({ ...f, day: e.target.value })}>
              {days.map((d) => <option key={d} value={d}>{dayLong(d)}</option>)}
            </Select>
          </Field>
          <Field label={tr("Moment")}>
            <Select value={f.slot} onChange={(e) => setF({ ...f, slot: e.target.value as Slot })}>
              {ALL_SLOTS.map((s) => <option key={s} value={s}>{slotLabel(s)}</option>)}
            </Select>
          </Field>
          <Field label={tr("Servings")}><Input type="number" min={1} max={50} value={f.servings} onChange={(e) => setF({ ...f, servings: Math.max(1, Math.min(50, Number(e.target.value) || 1)) })} /></Field>
          <Field label={tr("Or another date")}><Input type="date" value={f.day} onChange={(e) => e.target.value && setF({ ...f, day: e.target.value })} /></Field>
        </div>
        <Field label={tr("Note (optional)")}><Input value={f.note} maxLength={300} placeholder={tr("For example: double portion for the lunch boxes")} onChange={(e) => setF({ ...f, note: e.target.value })} /></Field>
      </div>
    </Modal>
  );
}

/** A planned recipe, its quantities for the servings of the meal. */
function RecipePeek({ meal, onClose }: { meal: Meal; onClose: () => void }) {
  const r = useQuery({ queryKey: ["meals-recipe", meal.recipe], queryFn: () => api.get<RecipeFull>(`/api/recipes/${meal.recipe}`), retry: false });
  const factor = r.data && r.data.servings > 0 ? meal.servings / r.data.servings : 1;
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><ChefHat size={16} />{meal.title}</span>}
      footer={<><Link to="/recipes" className="mr-auto inline-flex items-center gap-1.5 text-[13px] text-accent hover:underline"><BookOpen size={14} />{tr("Open the Recipes app")}</Link><Button onClick={onClose}>{tr("Close")}</Button></>}>
      {r.isLoading ? <Spinner /> : r.error ? <ErrorBox error={r.error} /> : r.data && (
        <div className="grid gap-5 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <div>
            <h4 className="mb-2 text-[13px] font-semibold">{tr("Ingredients for {0}", servingsLabel(meal.servings))}</h4>
            {r.data.servings > 0 && r.data.servings !== meal.servings && <p className="mb-2 text-[12px] text-muted">{tr("The recipe is written for {0}: the quantities are recalculated.", servingsLabel(r.data.servings))}</p>}
            <ul className="space-y-1 text-[13.5px]">
              {r.data.ingredients.map((l, i) => (l.startsWith("#") ? <li key={i} className="pt-2 font-medium">{l.replace(/^#+\s*/, "")}</li> : <li key={i}>{scaleLine(l, factor, locale)}</li>))}
            </ul>
          </div>
          <ol className="list-decimal space-y-2 pl-5 text-[13.5px]">
            {r.data.steps.map((s, i) => (s.startsWith("#") ? <li key={i} className="list-none font-medium">{s.replace(/^#+\s*/, "")}</li> : <li key={i}>{s}</li>))}
          </ol>
        </div>
      )}
    </Modal>
  );
}

/* ---------- Shopping list ---------- */

function ShoppingModal({ plan, from, onClose }: { plan: Plan; from: string; onClose: () => void }) {
  const qc = useQueryClient();
  const { toast } = useUI();
  const ing = useQuery({ queryKey: ["meals", plan.id, "ingredients", from], queryFn: () => api.get<Ingredients>(`/api/meals/${plan.id}/ingredients?from=${from}&days=7`) });
  const lists = useQuery({ queryKey: ["lists-for-meals"], queryFn: () => api.get<ShoppingList[]>("/api/lists"), retry: false });
  const shopping = (lists.data ?? []).filter((l) => l.kind === "shopping");
  const listsOff = lists.error instanceof ApiError && (lists.error.status === 403 || lists.error.status === 404);
  const lines = useMemo<ShoppingLine[]>(() => mergeShopping(ing.data?.meals ?? [], locale), [ing.data]);
  const [skip, setSkip] = useState<Set<string>>(new Set());
  const [list, setList] = useState("");
  const [busy, setBusy] = useState(false);
  const target = list || shopping[0]?.id || "";
  const chosen = lines.filter((l) => !skip.has(l.text));

  const add = async () => {
    setBusy(true);
    try {
      let id = target;
      let name = shopping.find((l) => l.id === id)?.name ?? tr("Shopping");
      if (!id) {
        id = (await api.post<{ id: string }>("/api/lists", { name, kind: "shopping", share: { mode: "private" } })).id;
      }
      let n = 0;
      for (const it of chosen) {
        await api.post(`/api/lists/${id}/items`, it.qty ? { text: it.text, qty: it.qty } : { text: it.text });
        n++;
      }
      void qc.invalidateQueries({ queryKey: ["lists"] });
      void qc.invalidateQueries({ queryKey: ["lists-for-meals"] });
      toast(trn(n, "{0} product added to \"{1}\"", "{0} products added to \"{1}\"", n, name));
      onClose();
    } catch (e) {
      toast(srv((e as Error).message), "error");
    } finally {
      setBusy(false);
    }
  };

  const hidden = (ing.data?.others ?? []).filter((o) => o.why === "hidden");
  const texts = (ing.data?.others ?? []).filter((o) => o.why === "text");
  return (
    <Modal open wide onClose={onClose} title={<span className="flex items-center gap-2"><ShoppingCart size={16} />{tr("Shopping list for the week of {0}", dayShort(from))}</span>}
      footer={<>
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        {!listsOff && <Button variant="primary" icon={<ShoppingCart size={15} />} disabled={!chosen.length || lists.isLoading} loading={busy} onClick={() => void add()}>
          {trn(chosen.length, "Add {0} product", "Add {0} products", chosen.length)}
        </Button>}
      </>}>
      {ing.isLoading ? <Spinner /> : ing.error ? <ErrorBox error={ing.error} /> : (
        <div className="space-y-4">
          {listsOff ? <Notice tone="warn">{tr("The shopping lists (Lists app) are not available on this NAS.")}</Notice> : lists.error ? <ErrorBox error={lists.error} /> : (
            <Field label={tr("Add to the list")} hint={!shopping.length ? tr("You have no shopping list yet: a list \"{0}\" is created for you.", tr("Shopping")) : undefined}>
              {shopping.length > 0 && <Select value={target} onChange={(e) => setList(e.target.value)}>{shopping.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}</Select>}
            </Field>
          )}
          {lines.length === 0 ? (
            <p className="text-[13.5px] text-muted">{tr("No recipe this week: the meals written freely have no ingredients to add.")}</p>
          ) : (
            <>
              <p className="text-[12.5px] text-muted">{tr("The quantities are for the servings planned. Untick what you already have at home.")}</p>
              <div className="grid gap-1 sm:grid-cols-2">
                {lines.map((l) => (
                  <div key={l.text} className="flex items-start gap-2 rounded-lg border border-line p-2" title={l.recipes.join(", ")}>
                    <Checkbox checked={!skip.has(l.text)} onChange={(v) => setSkip((s) => { const n = new Set(s); if (v) n.delete(l.text); else n.add(l.text); return n; })}
                      label={<span className="text-[13.5px]">{l.qty && <span className="font-medium">{l.qty} </span>}{l.text}</span>} />
                  </div>
                ))}
              </div>
            </>
          )}
          {texts.length > 0 && <p className="text-[12.5px] text-muted">{tr("Without a recipe, not counted: {0}.", texts.map((o) => o.title).join(", "))}</p>}
          {hidden.length > 0 && <p className="text-[12.5px] text-muted">{tr("Recipes not shared with you, not counted: {0}.", hidden.map((o) => o.title).join(", "))}</p>}
        </div>
      )}
    </Modal>
  );
}

/* ---------- Plan, sharing, settings ---------- */

function PlanModal({ plan, onClose, onSaved }: { plan: Plan | null; onClose: () => void; onSaved: (p: Plan) => void }) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const [name, setName] = useState(plan?.name ?? tr("Family meals"));
  const [servings, setServings] = useState(plan?.servings ?? 4);
  const [slots, setSlots] = useState<Slot[]>(plan?.slots ?? ["lunch", "dinner"]);
  const [share, setShare] = useState<PlanShare>(plan?.share ?? { mode: "private" });
  const save = useAction(() => {
    const b = { name, servings, slots, share };
    return plan ? api.put<Plan>(`/api/meals/${plan.id}`, b) : api.post<Plan>("/api/meals", b);
  }, { success: plan ? tr("Plan saved") : tr("Meal plan created"), onDone: (p) => { void qc.invalidateQueries({ queryKey: ["meals"] }); onSaved(p); } });
  const del = useAction(() => api.del(`/api/meals/${plan!.id}`), { success: tr("Meal plan deleted"), onDone: () => { void qc.invalidateQueries({ queryKey: ["meals"] }); onClose(); } });
  const toggle = (s: Slot, on: boolean) => setSlots((x) => (on ? ALL_SLOTS.filter((y) => y === s || x.includes(y)) : x.filter((y) => y !== s)));
  return (
    <Modal open onClose={onClose} title={plan ? tr("Plan and sharing") : tr("New meal plan")}
      footer={<>
        {plan && <Button variant="danger" icon={<Trash2 size={15} />} className="mr-auto" loading={del.isPending}
          onClick={async () => { if (await confirm({ title: tr("Delete \"{0}\"?", plan.name), text: tr("All its meals are deleted, for everyone who has the plan. The recipes stay."), danger: true, confirm: tr("Delete") })) del.mutate(); }}>{tr("Delete")}</Button>}
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" disabled={!name.trim() || !slots.length} loading={save.isPending} onClick={() => save.mutate()}>{plan ? tr("Save") : tr("Create")}</Button>
      </>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input autoFocus value={name} maxLength={80} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label={tr("Servings of a new meal")} hint={tr("Usually the number of people at the table.")}>
          <Input type="number" min={1} max={50} value={servings} onChange={(e) => setServings(Math.max(1, Math.min(50, Number(e.target.value) || 1)))} />
        </Field>
        <div>
          <p className="mb-1.5 text-[12.5px] font-medium text-muted">{tr("Meals shown each day")}</p>
          <div className="flex flex-wrap gap-x-4 gap-y-2">{ALL_SLOTS.map((s) => <Checkbox key={s} checked={slots.includes(s)} onChange={(v) => toggle(s, v)} label={slotLabel(s)} />)}</div>
        </div>
        <ShareChoice value={share} onChange={setShare} />
      </div>
    </Modal>
  );
}

/** Who has the plan: only me, some people, a group of mine, or every account. */
function ShareChoice({ value, onChange }: { value: PlanShare; onChange: (s: PlanShare) => void }) {
  const people = useQuery({ queryKey: ["meals", "people"], queryFn: () => api.get<{ people: { name: string; fullName?: string }[]; groups: string[] }>("/api/meals/people") });
  const [typed, setTyped] = useState("");
  const users = value.users ?? [];
  const known = people.data?.people ?? [];
  const groups = people.data?.groups ?? [];
  const extra = users.filter((u) => !known.some((p) => p.name === u));
  const toggle = (n: string) => onChange({ mode: "people", users: users.includes(n) ? users.filter((u) => u !== n) : [...users, n] });
  const addTyped = () => { const t = typed.trim(); if (t && !users.includes(t)) toggle(t); setTyped(""); };
  const opt = (mode: ShareMode, label: string, hint: string, disabled = false) => (
    <label className={cx("flex cursor-pointer items-start gap-3 rounded-xl border p-3", value.mode === mode ? "border-accent bg-accent-soft/40" : "border-line", disabled && "cursor-not-allowed opacity-50")}>
      <input type="radio" name="meals-share" className="mt-1 accent-[var(--accent)]" disabled={disabled} checked={value.mode === mode}
        onChange={() => onChange(mode === "group" ? { mode, group: value.group || groups[0] } : mode === "people" ? { mode, users } : { mode })} />
      <span><span className="flex items-center gap-1.5 text-[13.5px] font-medium">{shareIcon(mode)}{label}</span><span className="block text-[12px] text-muted">{hint}</span></span>
    </label>
  );
  return (
    <div className="space-y-2" role="radiogroup" aria-label={tr("Who has the plan")}>
      <p className="text-[12.5px] font-medium text-muted">{tr("Who has the plan")}</p>
      {opt("private", tr("Only me"), tr("Nobody else sees it, not even an administrator."))}
      {opt("people", tr("Some people"), tr("They see the meals, add and move them."))}
      {value.mode === "people" && (
        <div className="ml-7 space-y-2">
          {[...known.map((p) => p.name), ...extra].map((n) => (
            <label key={n} className="flex items-center gap-2 text-[13.5px]"><input type="checkbox" className="h-4 w-4 accent-[var(--accent)]" checked={users.includes(n)} onChange={() => toggle(n)} />{n}</label>
          ))}
          <div className="flex gap-2">
            <Input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={tr("Another account name")} aria-label={tr("Another account name")}
              onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); addTyped(); } }} />
            <Button onClick={addTyped}>{tr("Add")}</Button>
          </div>
        </div>
      )}
      {opt("group", tr("A group"), groups.length > 0 ? tr("Every member of the group, now and later.") : tr("You are not a member of any group."), groups.length === 0)}
      {value.mode === "group" && groups.length > 0 && (
        <div className="ml-7"><Select value={value.group ?? ""} aria-label={tr("Group")} onChange={(e) => onChange({ mode: "group", group: e.target.value })}>{groups.map((g) => <option key={g} value={g}>{g}</option>)}</Select></div>
      )}
      {opt("all", tr("Everyone on this NAS"), tr("Every account of the NAS, now and later."))}
      <p className="text-[12px] text-muted">{tr("The recipes are not shared by the plan: someone who cannot read a recipe sees only its name.")}</p>
    </div>
  );
}

function SettingsModal({ off, onClose }: { off: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const settings = useQuery({ queryKey: ["meals", "settings"], queryFn: () => api.get<{ off: boolean; count: number }>("/api/meals/settings") });
  const [on, setOn] = useState<boolean | null>(null);
  const value = on ?? !(settings.data?.off ?? off);
  const save = useAction(() => api.put("/api/meals/settings", { off: !value }), {
    success: tr("Settings saved"), onDone: () => { void qc.invalidateQueries({ queryKey: ["meals"] }); void qc.invalidateQueries({ queryKey: ["ui"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={tr("Meal planning settings")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <div className="space-y-3">
        <Switch checked={value} onChange={setOn} label={tr("Meal planning app turned on")} hint={tr("Off: the app disappears from the menus of the users and nobody can open their plans (nothing is deleted).")} />
        {settings.data && <p className="text-[12.5px] text-muted">{trn(settings.data.count, "{0} meal plan on this NAS.", "{0} meal plans on this NAS.", settings.data.count)} {tr("Private plans stay private, administrators included.")}</p>}
        <ErrorBox error={settings.error} />
        <p className="text-[12.5px] text-muted">{tr("The plans are kept on the NAS system disk, in its system backup and in the encrypted part of the configuration backup.")}</p>
      </div>
    </Modal>
  );
}
