import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import QRCode from "qrcode";
import { LinkReach } from "../components/LinkReach";
import { useLinkBase } from "../lib/useLinkBase";
import {
  Bell, Bird, Camera, Cat, Check, ChevronLeft, ClipboardList, Copy, Dog, Fish, Globe, Link2, Lock, PawPrint, Pencil, Pill, Plus, Printer,
  Rabbit, Rat, Settings as Cog, Share2, Stethoscope, Syringe, Trash2, Turtle, User, Users, Weight as WeightIcon,
} from "lucide-react";
import { api, errorDetail } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { cx, dateTime } from "../lib/format";
import { lang, srv, tr, trn } from "../lib/i18n";
import {
  SPECIES, ageLabel, dayLabel, daysFrom, dueLabel, isoDay, kg, parseKg, repeatLabel, shareLabel, speciesLabel, weightScale,
  type Due, type Pet, type PetShare, type PetSummary, type Reminder, type Repeat, type ShareMode, type Sheet, type Treatment,
  type Upcoming, type Vaccine, type Visit, type Weight,
} from "../lib/pets";
import type { Me } from "../lib/types";
import { BrowserPush } from "../components/BrowserPush";
import { Badge, Button, Details, Empty, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Select, Spinner, Switch, Tabs, useUI } from "../components/ui";
import { SheetView } from "./PetSheet";
import { useItemIntent } from "../lib/intent";

// Pets: the family's animals with their health book (vaccines, vet visits,
// treatments), food, weight curve, reminders and a pet-sitter sheet shared
// through a guest link (api/h_pets.go). On a phone the page shows one thing
// at a time: the pets, then the chosen pet.

/** Calls the API, then reloads the pets; a refusal shows as a message. */
function usePetCall() {
  const qc = useQueryClient();
  const { toast } = useUI();
  return useMutation({
    mutationFn: ({ method, path, body }: { method: "post" | "put" | "del"; path: string; body?: unknown }) =>
      method === "del" ? api.del(path) : api[method](path, body ?? {}),
    onSettled: () => qc.invalidateQueries({ queryKey: ["pets"] }),
    onError: (e: Error) => toast(srv(e.message), "error", errorDetail(e)),
  });
}

export function speciesIcon(s: string, size = 20) {
  switch (s) {
    case "dog": return <Dog size={size} />;
    case "cat": return <Cat size={size} />;
    case "rabbit": return <Rabbit size={size} />;
    case "rodent": return <Rat size={size} />;
    case "bird": return <Bird size={size} />;
    case "fish": return <Fish size={size} />;
    case "reptile": return <Turtle size={size} />;
  }
  return <PawPrint size={size} />;
}

const dueIcon = (k: Due["kind"], size = 15) => (k === "vaccine" ? <Syringe size={size} /> : k === "treatment" ? <Pill size={size} /> : <Bell size={size} />);
const shareIcon = (m: ShareMode, size = 13) => (m === "private" ? <Lock size={size} /> : m === "all" ? <Globe size={size} /> : m === "group" ? <Users size={size} /> : <User size={size} />);

function Avatar({ id, species, photo, version, size = 44 }: { id: string; species: string; photo: boolean; version?: string; size?: number }) {
  const [broken, setBroken] = useState(false);
  if (photo && !broken) {
    return <img src={`/api/pets/${id}/photo?v=${encodeURIComponent(version ?? "")}`} alt="" onError={() => setBroken(true)} className="shrink-0 rounded-2xl object-cover" style={{ width: size, height: size }} />;
  }
  return <span className="flex shrink-0 items-center justify-center rounded-2xl bg-accent-soft text-accent" style={{ width: size, height: size }}>{speciesIcon(species, Math.round(size / 2))}</span>;
}

export default function Pets({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const [params, setParams] = useSearchParams();
  const selected = params.get("pet");
  const select = (id: string | null) => setParams(id ? { pet: id } : {}, { replace: false });
  // Opened from the global search.
  useItemIntent("pets", select);
  const [creating, setCreating] = useState(false);
  const [settings, setSettings] = useState(false);

  const status = useQuery({ queryKey: ["pets", "settings"], queryFn: () => api.get<{ enabled: boolean }>("/api/pets/settings") });
  const enabled = status.data?.enabled ?? true;
  const pets = useQuery({ queryKey: ["pets", "all"], queryFn: () => api.get<PetSummary[]>("/api/pets"), enabled, refetchInterval: 120_000 });

  const header = (
    <PageHeader
      title={tr("Pets")}
      subtitle={tr("Health book, care reminders and a sheet for the pet-sitter.")}
      icon={<PawPrint size={20} />}
      actions={admin ? <Button icon={<Cog size={15} />} onClick={() => setSettings(true)}>{tr("Settings")}</Button> : undefined}
    />
  );

  if (status.isLoading) return <Spinner />;
  if (!enabled) {
    return (
      <div>
        {header}
        <Empty icon={<PawPrint size={30} />} title={tr("The Pets app is turned off")} text={admin ? tr("Turn it on to let every account keep the health book of their pets.") : tr("An administrator turned it off on this NAS.")}
          action={admin ? <Button variant="primary" onClick={() => setSettings(true)}>{tr("Turn on")}</Button> : undefined} />
        {settings && <SettingsModal enabled={enabled} onClose={() => setSettings(false)} />}
      </div>
    );
  }

  const all = pets.data ?? [];
  const current = selected ? all.find((p) => p.id === selected) : undefined;
  return (
    <div>
      <div className={cx(selected && "hidden lg:block")}>{header}</div>
      <ErrorBox error={pets.error} />
      {pets.isLoading ? <Spinner /> : all.length === 0 ? (
        <Empty icon={<PawPrint size={30} />} title={tr("No pet yet")}
          text={tr("Add your dog, cat or rabbit: their vaccines, treatments and weight in one place, with reminders, shared with the family.")}
          action={<Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreating(true)}>{tr("Add a pet")}</Button>} />
      ) : (
        <div className="grid gap-5 lg:grid-cols-[320px_minmax(0,1fr)]">
          <div className={cx("space-y-5", selected && "hidden lg:block")}>
            <ComingUp onOpen={select} />
            <nav aria-label={tr("Pets")} className="space-y-2">
              {all.map((p) => <PetButton key={p.id} p={p} active={p.id === selected} onClick={() => select(p.id)} />)}
              <Button icon={<Plus size={15} />} className="w-full justify-center" onClick={() => setCreating(true)}>{tr("Add a pet")}</Button>
            </nav>
          </div>
          <div className={cx(!selected && "hidden lg:block")}>
            {selected && current ? <PetView key={selected} id={selected} onBack={() => select(null)} />
              : selected && !pets.isFetching ? <Empty icon={<PawPrint size={28} />} title={tr("This pet is no longer shared with you")} action={<Button onClick={() => select(null)}>{tr("Back to the pets")}</Button>} />
              : <div className="hidden lg:block"><Empty icon={<PawPrint size={28} />} title={tr("Choose a pet")} text={tr("Everyone who has a pet can fill in its health book.")} /></div>}
          </div>
        </div>
      )}
      {creating && <ProfileModal onClose={() => setCreating(false)} onSaved={(id) => { setCreating(false); select(id); }} />}
      {settings && <SettingsModal enabled={enabled} onClose={() => setSettings(false)} />}
    </div>
  );
}

function PetButton({ p, active, onClick }: { p: PetSummary; active: boolean; onClick: () => void }) {
  const next = p.next[0];
  return (
    <button onClick={onClick} aria-current={active ? "page" : undefined}
      className={cx("card flex w-full items-center gap-3 px-3.5 py-3 text-left transition hover:border-accent", active && "border-accent ring-1 ring-accent")}>
      <Avatar id={p.id} species={p.species} photo={p.photo} version={p.updated} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[14.5px] font-medium">{p.name}</span>
        <span className="block truncate text-[12px] text-muted">{[p.breed || speciesLabel(p.species), p.birth ? ageLabel(p.birth) : "", p.mine ? "" : tr("From {0}", p.owner)].filter(Boolean).join(" · ")}</span>
        {next && <span className={cx("mt-0.5 flex items-center gap-1 truncate text-[12px]", daysFrom(next.date) < 0 ? "text-warn" : "text-muted")}>{dueIcon(next.kind, 12)}{next.text} · {dueLabel(next.date)}</span>}
      </span>
      {p.late > 0 && <Badge tone="warn">{trn(p.late, "{0} late", "{0} late", p.late)}</Badge>}
    </button>
  );
}

/** What is planned for my pets in the coming 30 days, and what is late. */
function ComingUp({ onOpen }: { onOpen: (id: string) => void }) {
  const q = useQuery({ queryKey: ["pets", "upcoming"], queryFn: () => api.get<Upcoming[]>("/api/pets/upcoming?days=30"), refetchInterval: 300_000 });
  const items = q.data ?? [];
  if (!items.length) return null;
  return (
    <section className="card p-4" aria-label={tr("Coming up")}>
      <h2 className="mb-2 flex items-center gap-2 text-[14px] font-semibold"><Bell size={16} className="text-accent" />{tr("Coming up")}</h2>
      <ul className="space-y-0.5">
        {items.slice(0, 8).map((u) => (
          <li key={u.pet + u.due.kind + u.due.id}>
            <button className="flex w-full items-center gap-2.5 rounded-lg px-1.5 py-1.5 text-left hover:bg-panel-2" onClick={() => onOpen(u.pet)}>
              <span className={cx(u.late ? "text-warn" : "text-accent")}>{dueIcon(u.due.kind)}</span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13.5px]">{u.petName}: {u.due.text}</span>
                <span className={cx("block text-[12px]", u.late ? "font-medium text-warn" : "text-muted")}>{dueLabel(u.due.date)}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

type TabId = "care" | "vaccines" | "visits" | "weight" | "profile";

function PetView({ id, onBack }: { id: string; onBack: () => void }) {
  const q = useQuery({ queryKey: ["pets", "one", id], queryFn: () => api.get<Pet>(`/api/pets/${id}`) });
  const call = usePetCall();
  const { confirm } = useUI();
  const [tab, setTab] = useState<TabId>("care");
  const [modal, setModal] = useState<"profile" | "share" | "sitter" | "photo" | null>(null);
  if (q.isLoading) return <Spinner />;
  if (!q.data) return <ErrorBox error={q.error} />;
  const p = q.data;
  const remove = async () => {
    if (await confirm({ title: tr("Delete {0}", p.name), text: tr("The whole health book of {0} is deleted for everyone who has it. This cannot be undone.", p.name), confirm: tr("Delete"), danger: true })) {
      call.mutate({ method: "del", path: `/api/pets/${id}` }, { onSuccess: onBack });
    }
  };
  const sex = p.sex === "male" ? tr("Male") : p.sex === "female" ? tr("Female") : "";
  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <IconButton title={tr("Back to the pets")} className="lg:hidden" onClick={onBack}><ChevronLeft size={20} /></IconButton>
        <button type="button" onClick={() => setModal("photo")} title={tr("Change the photo")} className="relative">
          <Avatar id={p.id} species={p.species} photo={p.hasPhoto} version={p.updated} size={64} />
          <span className="absolute -bottom-1 -right-1 rounded-full border border-line bg-panel p-1 text-muted"><Camera size={12} /></span>
        </button>
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-[20px] font-semibold tracking-tight">{p.name}</h2>
          <p className="truncate text-[13px] text-muted">{[speciesLabel(p.species), p.breed, sex, p.birth ? ageLabel(p.birth) : ""].filter(Boolean).join(" · ")}</p>
          <p className="flex items-center gap-1.5 text-[12px] text-muted">{shareIcon(p.share.mode, 12)}{p.mine ? shareLabel(p.share) : tr("Pet of {0}", p.owner)}</p>
        </div>
        <div className="flex flex-wrap gap-1.5">
          <Button size="sm" icon={<ClipboardList size={14} />} onClick={() => setModal("sitter")}>{tr("Pet-sitter sheet")}</Button>
          {p.mine && <Button size="sm" icon={<Share2 size={14} />} onClick={() => setModal("share")}>{tr("Share")}</Button>}
          <IconButton title={tr("Change the profile")} onClick={() => setModal("profile")}><Pencil size={16} /></IconButton>
          {p.mine && <IconButton title={tr("Delete {0}", p.name)} onClick={remove}><Trash2 size={16} /></IconButton>}
        </div>
      </div>

      <Tabs<TabId> value={tab} onChange={setTab} tabs={[
        { id: "care", label: tr("Care") },
        { id: "vaccines", label: tr("Vaccines") },
        { id: "visits", label: tr("Vet visits") },
        { id: "weight", label: tr("Weight") },
        { id: "profile", label: tr("Profile and food") },
      ]} />
      {tab === "care" && <CareTab p={p} />}
      {tab === "vaccines" && <VaccinesTab p={p} />}
      {tab === "visits" && <VisitsTab p={p} />}
      {tab === "weight" && <WeightTab p={p} />}
      {tab === "profile" && <ProfileTab p={p} onEdit={() => setModal("profile")} />}

      {modal === "profile" && <ProfileModal pet={p} onClose={() => setModal(null)} onSaved={() => setModal(null)} />}
      {modal === "share" && <ShareModal pet={p} onClose={() => setModal(null)} />}
      {modal === "sitter" && <SitterModal pet={p} onClose={() => setModal(null)} />}
      {modal === "photo" && <PhotoModal pet={p} onClose={() => setModal(null)} />}
    </div>
  );
}

/* ---------- Care: what is planned, treatments, reminders ---------- */

function CareTab({ p }: { p: Pet }) {
  const call = usePetCall();
  const [edit, setEdit] = useState<{ kind: "treatment"; item: Treatment | null } | { kind: "reminder"; item: Reminder | null } | { kind: "vaccine"; item: Vaccine | null; renew?: boolean } | null>(null);
  const [push, setPush] = useState(false);
  const doIt = (d: Due) => {
    if (d.kind === "treatment") call.mutate({ method: "post", path: `/api/pets/${p.id}/treatments/${d.id}/given` });
    else if (d.kind === "reminder") call.mutate({ method: "post", path: `/api/pets/${p.id}/reminders/${d.id}/done` });
    else setEdit({ kind: "vaccine", item: p.vaccines.find((v) => v.id === d.id) ?? null, renew: true });
  };
  const running = p.treatments.filter((t) => t.next);
  const finished = p.treatments.filter((t) => !t.next);
  const reminders = p.reminders.filter((r) => !r.done);
  return (
    <div className="space-y-5">
      <section className="card p-4">
        <div className="mb-2 flex items-center justify-between gap-2">
          <h3 className="text-[14.5px] font-semibold">{tr("Planned")}</h3>
          <IconButton title={tr("Reminders")} onClick={() => setPush(true)}><Bell size={16} /></IconButton>
        </div>
        {p.due.length === 0 ? <p className="text-[13.5px] text-muted">{tr("Nothing planned. Add a treatment (deworming, flea treatment…) or a reminder below.")}</p> : (
          <ul className="divide-y divide-line">
            {p.due.map((d) => {
              const late = daysFrom(d.date) < 0;
              return (
                <li key={d.kind + d.id} className="flex min-h-[52px] items-center gap-3 py-2">
                  <span className={cx("flex h-9 w-9 shrink-0 items-center justify-center rounded-xl", late ? "bg-warn/10 text-warn" : "bg-accent-soft text-accent")}>{dueIcon(d.kind, 17)}</span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[14px] font-medium">{d.kind === "vaccine" ? tr("Booster: {0}", d.text) : d.text}{d.detail ? ` · ${d.detail}` : ""}</span>
                    <span className={cx("block text-[12px]", late ? "font-medium text-warn" : "text-muted")}>{dueLabel(d.date)} · {dayLabel(d.date)}</span>
                  </span>
                  <Button size="sm" variant={daysFrom(d.date) <= 0 ? "primary" : "secondary"} icon={<Check size={14} />} onClick={() => doIt(d)}>
                    {d.kind === "treatment" ? tr("Given") : d.kind === "reminder" ? tr("Done") : tr("Booster done")}
                  </Button>
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <section className="card p-4">
        <div className="mb-2 flex items-center justify-between gap-2">
          <h3 className="flex items-center gap-2 text-[14.5px] font-semibold"><Pill size={16} className="text-accent" />{tr("Treatments")}</h3>
          <Button size="sm" icon={<Plus size={14} />} onClick={() => setEdit({ kind: "treatment", item: null })}>{tr("Add")}</Button>
        </div>
        {p.treatments.length === 0 ? <p className="text-[13.5px] text-muted">{tr("Deworming, flea treatment, daily pill: the app reminds you when it is due.")}</p> : (
          <ul className="divide-y divide-line">
            {[...running, ...finished].map((t) => (
              <Row key={t.id} onEdit={() => setEdit({ kind: "treatment", item: t })}
                title={<>{t.name}{t.dose ? <span className="text-muted"> · {t.dose}</span> : null}</>}
                sub={[repeatLabel(t.repeat), t.next ? tr("Next time: {0}", dayLabel(t.next)) : tr("Finished"), t.last ? tr("Last given {0} by {1}", dayLabel(t.last), t.lastBy ?? "") : ""].filter(Boolean).join(" · ")}
                muted={!t.next} />
            ))}
          </ul>
        )}
      </section>

      <section className="card p-4">
        <div className="mb-2 flex items-center justify-between gap-2">
          <h3 className="flex items-center gap-2 text-[14.5px] font-semibold"><Bell size={16} className="text-accent" />{tr("Reminders")}</h3>
          <Button size="sm" icon={<Plus size={14} />} onClick={() => setEdit({ kind: "reminder", item: null })}>{tr("Add")}</Button>
        </div>
        {reminders.length === 0 ? <p className="text-[13.5px] text-muted">{tr("Groomer, kibble to buy, insurance to renew…")}</p> : (
          <ul className="divide-y divide-line">
            {reminders.map((r) => <Row key={r.id} onEdit={() => setEdit({ kind: "reminder", item: r })} title={r.text} sub={[dayLabel(r.due), r.repeat.every ? repeatLabel(r.repeat) : ""].filter(Boolean).join(" · ")} />)}
          </ul>
        )}
      </section>

      {edit?.kind === "treatment" && <TreatmentModal pet={p} item={edit.item} onClose={() => setEdit(null)} />}
      {edit?.kind === "reminder" && <ReminderModal pet={p} item={edit.item} onClose={() => setEdit(null)} />}
      {edit?.kind === "vaccine" && <VaccineModal pet={p} item={edit.renew ? null : edit.item} renew={edit.renew ? edit.item : null} onClose={() => setEdit(null)} />}
      {push && (
        <Modal open onClose={() => setPush(false)} title={tr("Reminders")} footer={<Button onClick={() => setPush(false)}>{tr("Close")}</Button>}>
          <p className="mb-4 text-[13.5px]">{tr("On the day of a treatment or a reminder (at 9:00), and a week before a vaccine booster, everyone who has the pet gets a notification on the browsers and phones where notifications are on.")}</p>
          <BrowserPush />
        </Modal>
      )}
    </div>
  );
}

function Row({ title, sub, onEdit, muted }: { title: ReactNode; sub?: ReactNode; onEdit: () => void; muted?: boolean }) {
  return (
    <li className="flex min-h-[52px] items-center gap-3 py-2">
      <button type="button" className="min-w-0 flex-1 text-left" onClick={onEdit}>
        <span className={cx("block break-words text-[14px]", muted && "text-muted")}>{title}</span>
        {sub && <span className="block text-[12px] text-muted">{sub}</span>}
      </button>
      <IconButton title={tr("Change")} onClick={onEdit}><Pencil size={15} /></IconButton>
    </li>
  );
}

/* ---------- Vaccines, visits, weight, profile ---------- */

function VaccinesTab({ p }: { p: Pet }) {
  const [edit, setEdit] = useState<Vaccine | "new" | null>(null);
  const sorted = [...p.vaccines].sort((a, b) => b.date.localeCompare(a.date));
  return (
    <section className="card p-4">
      <div className="mb-2 flex items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-[14.5px] font-semibold"><Syringe size={16} className="text-accent" />{tr("Vaccines")}</h3>
        <Button size="sm" icon={<Plus size={14} />} onClick={() => setEdit("new")}>{tr("Add a vaccine")}</Button>
      </div>
      {sorted.length === 0 ? <p className="text-[13.5px] text-muted">{tr("Copy the vaccines from the health booklet: the app tells you a week before each booster.")}</p> : (
        <ul className="divide-y divide-line">
          {sorted.map((v) => {
            const current = p.currentVaccines.includes(v.id);
            return (
              <Row key={v.id} onEdit={() => setEdit(v)} muted={!current}
                title={<>{v.name}{v.vet ? <span className="text-muted"> · {v.vet}</span> : null}</>}
                sub={[tr("Done on {0}", dayLabel(v.date)), current && v.next ? tr("Booster: {0} ({1})", dayLabel(v.next), dueLabel(v.next)) : "", v.note].filter(Boolean).join(" · ")} />
            );
          })}
        </ul>
      )}
      {edit && <VaccineModal pet={p} item={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
    </section>
  );
}

function VisitsTab({ p }: { p: Pet }) {
  const [edit, setEdit] = useState<Visit | "new" | null>(null);
  const sorted = [...p.visits].sort((a, b) => b.date.localeCompare(a.date));
  return (
    <section className="card p-4">
      <div className="mb-2 flex items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-[14.5px] font-semibold"><Stethoscope size={16} className="text-accent" />{tr("Vet visits")}</h3>
        <Button size="sm" icon={<Plus size={14} />} onClick={() => setEdit("new")}>{tr("Add a visit")}</Button>
      </div>
      {sorted.length === 0 ? <p className="text-[13.5px] text-muted">{tr("Write down each visit: why, what the vet said, what it cost.")}</p> : (
        <ul className="divide-y divide-line">
          {sorted.map((v) => (
            <Row key={v.id} onEdit={() => setEdit(v)} title={<>{v.purpose}{v.cost ? <span className="text-muted"> · {v.cost}</span> : null}</>}
              sub={<>{[dayLabel(v.date), v.vet].filter(Boolean).join(" · ")}{v.notes && <span className="block whitespace-pre-line text-fg/80">{v.notes}</span>}</>} />
          ))}
        </ul>
      )}
      {edit && <VisitModal pet={p} item={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
    </section>
  );
}

function WeightChart({ weights }: { weights: Weight[] }) {
  const W = 600, H = 190, L = 44, T = 12, B = 26, R = 12;
  const { points, min, max } = weightScale(weights, W - L - R, H - T - B);
  if (points.length < 2) return null;
  const pts = points.map((p) => `${p.x + L},${p.y + T}`).join(" ");
  const last = weights[weights.length - 1];
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className="h-auto w-full" role="img" aria-label={tr("Weight curve: from {0} to {1}", kg(weights[0].kg), kg(last.kg))}>
      {[0, 0.5, 1].map((f) => {
        const y = T + (H - T - B) * f;
        return (
          <g key={f}>
            <line x1={L} x2={W - R} y1={y} y2={y} stroke="var(--border)" strokeDasharray="3 4" />
            <text x={L - 6} y={y + 4} textAnchor="end" fontSize="11" fill="var(--muted)">{(max - (max - min) * f).toFixed(max < 10 ? 1 : 0)}</text>
          </g>
        );
      })}
      <polyline points={pts} fill="none" stroke="var(--accent)" strokeWidth="2.5" strokeLinejoin="round" />
      {points.map((p) => <circle key={p.w.date} cx={p.x + L} cy={p.y + T} r="3.5" fill="var(--accent)"><title>{`${dayLabel(p.w.date)}: ${kg(p.w.kg)}`}</title></circle>)}
      <text x={L} y={H - 6} fontSize="11" fill="var(--muted)">{dayLabel(weights[0].date)}</text>
      <text x={W - R} y={H - 6} fontSize="11" fill="var(--muted)" textAnchor="end">{dayLabel(last.date)}</text>
    </svg>
  );
}

function WeightTab({ p }: { p: Pet }) {
  const call = usePetCall();
  const [value, setValue] = useState("");
  const [date, setDate] = useState(isoDay(new Date()));
  const v = parseKg(value);
  const ws = p.weights;
  const last = ws[ws.length - 1];
  const prev = ws[ws.length - 2];
  const add = () => v && call.mutate({ method: "post", path: `/api/pets/${p.id}/weights`, body: { date, kg: v } }, { onSuccess: () => setValue("") });
  return (
    <div className="space-y-5">
      <section className="card p-4">
        <div className="mb-3 flex flex-wrap items-end justify-between gap-3">
          <div>
            <h3 className="flex items-center gap-2 text-[14.5px] font-semibold"><WeightIcon size={16} className="text-accent" />{tr("Weight")}</h3>
            {last && <p className="text-[24px] font-semibold">{kg(last.kg)} <span className="text-[13px] font-normal text-muted">{dayLabel(last.date)}{prev ? ` · ${last.kg >= prev.kg ? "+" : "−"}${kg(Math.abs(last.kg - prev.kg))}` : ""}</span></p>}
          </div>
          <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); add(); }}>
            <Field label={tr("Weight (kg)")}><Input inputMode="decimal" className="w-28" value={value} placeholder="4,2" onChange={(e) => setValue(e.target.value)} /></Field>
            <Field label={tr("Date")}><Input type="date" value={date} max={isoDay(new Date())} onChange={(e) => setDate(e.target.value)} /></Field>
            <Button type="submit" variant="primary" icon={<Plus size={14} />} disabled={!v || !date} loading={call.isPending}>{tr("Add")}</Button>
          </form>
        </div>
        {ws.length >= 2 ? <WeightChart weights={ws} /> : <p className="text-[13.5px] text-muted">{tr("Weigh your pet from time to time: the curve shows after two weighings.")}</p>}
      </section>
      {ws.length > 0 && (
        <Details label={trn(ws.length, "{0} weighing", "{0} weighings", ws.length)}>
          <ul className="divide-y divide-line">
            {[...ws].reverse().map((w) => (
              <li key={w.date} className="flex items-center gap-3 py-1.5 text-[13.5px]">
                <span className="flex-1">{dayLabel(w.date)}</span><b>{kg(w.kg)}</b>
                <IconButton title={tr("Delete")} onClick={() => call.mutate({ method: "del", path: `/api/pets/${p.id}/weights/${w.date}` })}><Trash2 size={14} /></IconButton>
              </li>
            ))}
          </ul>
        </Details>
      )}
    </div>
  );
}

function ProfileTab({ p, onEdit }: { p: Pet; onEdit: () => void }) {
  const line = (label: string, value?: ReactNode) => value ? <div className="flex gap-3 py-1 text-[13.5px]"><span className="w-36 shrink-0 text-muted">{label}</span><span className="min-w-0 whitespace-pre-line break-words">{value}</span></div> : null;
  return (
    <div className="grid gap-5 md:grid-cols-2">
      <section className="card p-4">
        <div className="mb-1 flex items-center justify-between"><h3 className="text-[14.5px] font-semibold">{tr("Identity")}</h3><IconButton title={tr("Change the profile")} onClick={onEdit}><Pencil size={15} /></IconButton></div>
        {line(tr("Kind of animal"), speciesLabel(p.species))}
        {line(tr("Breed"), p.breed)}
        {line(tr("Born on"), p.birth ? `${dayLabel(p.birth)} (${ageLabel(p.birth)})` : "")}
        {line(tr("Color"), p.color)}
        {line(tr("Chip or tattoo"), p.chip)}
        {line(tr("Neutered"), p.neutered ? tr("Yes") : "")}
        {line(tr("Allergies and things to avoid"), p.allergies)}
        {line(tr("Notes"), p.notes)}
      </section>
      <section className="card p-4">
        <div className="mb-1 flex items-center justify-between"><h3 className="text-[14.5px] font-semibold">{tr("Food")}</h3><IconButton title={tr("Change the profile")} onClick={onEdit}><Pencil size={15} /></IconButton></div>
        {!p.food.what && !p.food.amount && !p.food.times.length && !p.food.notes ? <p className="text-[13.5px] text-muted">{tr("Nothing written.")}</p> : <>
          {line(tr("Food"), p.food.what)}
          {line(tr("Per meal"), p.food.amount)}
          {line(tr("Meals"), p.food.times.join(" · "))}
          {line(tr("Notes"), p.food.notes)}
        </>}
        <h3 className="mb-1 mt-4 text-[14.5px] font-semibold">{tr("Vet")}</h3>
        {!p.vet.name && !p.vet.phone && !p.vet.address ? <p className="text-[13.5px] text-muted">{tr("Nothing written.")}</p> : <>
          {line(tr("Name"), p.vet.name)}
          {line(tr("Phone"), p.vet.phone)}
          {line(tr("Address"), p.vet.address)}
        </>}
      </section>
    </div>
  );
}

/* ---------- Forms ---------- */

function RepeatField({ value, onChange, allowOnce = true }: { value: Repeat; onChange: (r: Repeat) => void; allowOnce?: boolean }) {
  return (
    <Field label={tr("Repeat")}>
      <div className="flex gap-2">
        <Select value={value.every ? "yes" : "no"} aria-label={tr("Repeat")} onChange={(e) => onChange(e.target.value === "yes" ? { every: 1, unit: "month" } : { every: 0, unit: "" })}>
          {allowOnce && <option value="no">{tr("Once")}</option>}
          <option value="yes">{tr("Every…")}</option>
        </Select>
        {value.every > 0 && <>
          <Input type="number" min={1} max={365} className="w-20" aria-label={tr("How often")} value={value.every} onChange={(e) => onChange({ ...value, every: Math.max(1, Number(e.target.value) || 1) })} />
          <Select value={value.unit} aria-label={tr("Unit")} onChange={(e) => onChange({ ...value, unit: e.target.value as Repeat["unit"] })}>
            <option value="day">{tr("days")}</option>
            <option value="week">{tr("weeks")}</option>
            <option value="month">{tr("months")}</option>
          </Select>
        </>}
      </div>
    </Field>
  );
}

function FormModal({ title, onClose, onSave, onDelete, saving, disabled, error, children }: { title: string; onClose: () => void; onSave: () => void; onDelete?: () => void; saving: boolean; disabled?: boolean; error: unknown; children: ReactNode }) {
  return (
    <Modal open onClose={onClose} title={title}
      footer={<>
        {onDelete && <Button variant="ghost" icon={<Trash2 size={14} />} className="mr-auto" onClick={onDelete}>{tr("Delete")}</Button>}
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" loading={saving} disabled={disabled} onClick={onSave}>{tr("Save")}</Button>
      </>}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (!disabled) onSave(); }}>
        {children}
        <ErrorBox error={error} />
        <button type="submit" hidden />
      </form>
    </Modal>
  );
}

/** Saves a record (POST when new, PUT otherwise) or deletes it. */
function useRecord(pet: Pet, kind: string, id: string | undefined, onClose: () => void) {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const save = useMutation({
    mutationFn: (body: unknown) => (id ? api.put(`/api/pets/${pet.id}/${kind}/${id}`, body) : api.post(`/api/pets/${pet.id}/${kind}`, body)),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["pets"] }); onClose(); },
  });
  const del = id ? async () => {
    if (await confirm({ title: tr("Delete this entry"), text: tr("It is deleted for everyone who has the pet."), confirm: tr("Delete"), danger: true })) {
      await api.del(`/api/pets/${pet.id}/${kind}/${id}`).catch(() => {});
      qc.invalidateQueries({ queryKey: ["pets"] });
      onClose();
    }
  } : undefined;
  return { save, del };
}

const today = () => isoDay(new Date());
const plusYear = (d: string) => { const x = new Date(d); return isoDay(new Date(x.getFullYear() + 1, x.getMonth(), x.getDate())); };

function VaccineModal({ pet, item, renew, onClose }: { pet: Pet; item: Vaccine | null; renew?: Vaccine | null; onClose: () => void }) {
  const [name, setName] = useState(item?.name ?? renew?.name ?? "");
  const [date, setDate] = useState(item?.date ?? today());
  const [next, setNext] = useState(item?.next ?? (renew ? plusYear(today()) : ""));
  const [vet, setVet] = useState(item?.vet ?? renew?.vet ?? pet.vet.name ?? "");
  const [note, setNote] = useState(item?.note ?? "");
  const { save, del } = useRecord(pet, "vaccines", item?.id, onClose);
  return (
    <FormModal title={item ? tr("Vaccine") : tr("Add a vaccine")} onClose={onClose} onDelete={del} saving={save.isPending} error={save.error}
      disabled={!name.trim() || !date} onSave={() => save.mutate({ name, date, next, vet, note })}>
      <Field label={tr("Vaccine")} hint={tr("As written in the health booklet, e.g. Rabies, CHPPiL, Typhus.")}><Input autoFocus={!renew} value={name} maxLength={120} onChange={(e) => setName(e.target.value)} /></Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Done on")}><Input type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field label={tr("Booster on (optional)")}><Input type="date" value={next} min={date} onChange={(e) => setNext(e.target.value)} /></Field>
      </div>
      <div className="flex flex-wrap gap-1.5">
        {[1, 2, 3].map((y) => <Button key={y} size="sm" variant="ghost" onClick={() => { const d = new Date(date || today()); setNext(isoDay(new Date(d.getFullYear() + y, d.getMonth(), d.getDate()))); }}>{trn(y, "Booster in {0} year", "Booster in {0} years", y)}</Button>)}
      </div>
      <Details label={tr("More details")}>
        <div className="space-y-3">
          <Field label={tr("Vet")}><Input value={vet} maxLength={120} onChange={(e) => setVet(e.target.value)} /></Field>
          <Field label={tr("Note")}><textarea className="input h-16 w-full" maxLength={2000} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        </div>
      </Details>
    </FormModal>
  );
}

function VisitModal({ pet, item, onClose }: { pet: Pet; item: Visit | null; onClose: () => void }) {
  const [date, setDate] = useState(item?.date ?? today());
  const [purpose, setPurpose] = useState(item?.purpose ?? "");
  const [vet, setVet] = useState(item?.vet ?? pet.vet.name ?? "");
  const [notes, setNotes] = useState(item?.notes ?? "");
  const [cost, setCost] = useState(item?.cost ?? "");
  const { save, del } = useRecord(pet, "visits", item?.id, onClose);
  return (
    <FormModal title={item ? tr("Vet visit") : tr("Add a visit")} onClose={onClose} onDelete={del} saving={save.isPending} error={save.error}
      disabled={!purpose.trim() || !date} onSave={() => save.mutate({ date, purpose, vet, notes, cost })}>
      <Field label={tr("Why")}><Input autoFocus value={purpose} maxLength={120} placeholder={tr("Yearly checkup")} onChange={(e) => setPurpose(e.target.value)} /></Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Date")}><Input type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field label={tr("Cost (optional)")}><Input value={cost} maxLength={30} onChange={(e) => setCost(e.target.value)} /></Field>
      </div>
      <Field label={tr("What the vet said")}><textarea className="input h-24 w-full" maxLength={2000} value={notes} onChange={(e) => setNotes(e.target.value)} /></Field>
      <Field label={tr("Vet")}><Input value={vet} maxLength={120} onChange={(e) => setVet(e.target.value)} /></Field>
    </FormModal>
  );
}

function TreatmentModal({ pet, item, onClose }: { pet: Pet; item: Treatment | null; onClose: () => void }) {
  const [name, setName] = useState(item?.name ?? "");
  const [dose, setDose] = useState(item?.dose ?? "");
  const [repeat, setRepeat] = useState<Repeat>(item?.repeat?.every ? item.repeat : item ? { every: 0, unit: "" } : { every: 3, unit: "month" });
  const [next, setNext] = useState(item?.next ?? today());
  const [until, setUntil] = useState(item?.until ?? "");
  const [note, setNote] = useState(item?.note ?? "");
  const { save, del } = useRecord(pet, "treatments", item?.id, onClose);
  return (
    <FormModal title={item ? tr("Treatment") : tr("Add a treatment")} onClose={onClose} onDelete={del} saving={save.isPending} error={save.error}
      disabled={!name.trim()} onSave={() => save.mutate({ name, dose, repeat, next, until: repeat.every ? until : "", note })}>
      <Field label={tr("Treatment")}><Input autoFocus value={name} maxLength={120} placeholder={tr("Deworming")} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label={tr("Dose (optional)")}><Input value={dose} maxLength={120} placeholder={tr("1 tablet")} onChange={(e) => setDose(e.target.value)} /></Field>
      <RepeatField value={repeat} onChange={setRepeat} />
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("Next time")} hint={tr("Empty: finished.")}><Input type="date" value={next} onChange={(e) => setNext(e.target.value)} /></Field>
        {repeat.every > 0 && <Field label={tr("Until (optional)")}><Input type="date" value={until} min={next} onChange={(e) => setUntil(e.target.value)} /></Field>}
      </div>
      <Field label={tr("Note")}><textarea className="input h-16 w-full" maxLength={2000} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
    </FormModal>
  );
}

function ReminderModal({ pet, item, onClose }: { pet: Pet; item: Reminder | null; onClose: () => void }) {
  const [text, setText] = useState(item?.text ?? "");
  const [due, setDue] = useState(item?.due ?? today());
  const [repeat, setRepeat] = useState<Repeat>(item?.repeat ?? { every: 0, unit: "" });
  const { save, del } = useRecord(pet, "reminders", item?.id, onClose);
  return (
    <FormModal title={item ? tr("Reminder") : tr("Add a reminder")} onClose={onClose} onDelete={del} saving={save.isPending} error={save.error}
      disabled={!text.trim() || !due} onSave={() => save.mutate({ text, due, repeat })}>
      <Field label={tr("What")}><Input autoFocus value={text} maxLength={120} placeholder={tr("Groomer")} onChange={(e) => setText(e.target.value)} /></Field>
      <Field label={tr("Day")}><Input type="date" value={due} onChange={(e) => setDue(e.target.value)} /></Field>
      <RepeatField value={repeat} onChange={setRepeat} />
    </FormModal>
  );
}

/** Adding a pet (pet absent) or changing its profile, food, vet. */
function ProfileModal({ pet, onClose, onSaved }: { pet?: Pet; onClose: () => void; onSaved: (id: string) => void }) {
  const qc = useQueryClient();
  const [f, setF] = useState({
    name: pet?.name ?? "", species: pet?.species ?? "dog", breed: pet?.breed ?? "", sex: (pet?.sex ?? "") as "" | "male" | "female", birth: pet?.birth ?? "",
    color: pet?.color ?? "", chip: pet?.chip ?? "", neutered: pet?.neutered ?? false, allergies: pet?.allergies ?? "", notes: pet?.notes ?? "",
  });
  const [vet, setVet] = useState({ name: pet?.vet.name ?? "", phone: pet?.vet.phone ?? "", address: pet?.vet.address ?? "" });
  const [food, setFood] = useState({ what: pet?.food.what ?? "", amount: pet?.food.amount ?? "", times: (pet?.food.times ?? []).join(" "), notes: pet?.food.notes ?? "" });
  const [share, setShare] = useState<PetShare>({ mode: "private" });
  const times = food.times.split(/[\s,;]+/).filter(Boolean).map((t) => (/^\d{1,2}$/.test(t) ? `${t.padStart(2, "0")}:00` : t.replace(/^(\d):/, "0$1:").replace("h", ":")));
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((x) => ({ ...x, [k]: v }));
  const save = useMutation({
    mutationFn: async () => {
      const body = { ...f, vet, food: { ...food, times } };
      if (pet) { await api.put(`/api/pets/${pet.id}`, body); return pet.id; }
      return (await api.post<{ id: string }>("/api/pets", { ...body, share })).id;
    },
    onSuccess: (id) => { qc.invalidateQueries({ queryKey: ["pets"] }); onSaved(id); },
  });
  return (
    <Modal open onClose={onClose} wide title={pet ? tr("Profile of {0}", pet.name) : tr("Add a pet")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" disabled={!f.name.trim()} loading={save.isPending} onClick={() => save.mutate()}>{pet ? tr("Save") : tr("Add")}</Button></>}>
      <div className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Name")}><Input autoFocus value={f.name} maxLength={60} onChange={(e) => set("name", e.target.value)} /></Field>
          <Field label={tr("Kind of animal")}>
            <Select value={f.species} onChange={(e) => set("species", e.target.value as Pet["species"])}>{SPECIES.map((s) => <option key={s} value={s}>{speciesLabel(s)}</option>)}</Select>
          </Field>
          <Field label={tr("Breed (optional)")}><Input value={f.breed} maxLength={120} onChange={(e) => set("breed", e.target.value)} /></Field>
          <Field label={tr("Born on (optional)")}><Input type="date" value={f.birth} max={today()} onChange={(e) => set("birth", e.target.value)} /></Field>
          <Field label={tr("Sex")}>
            <Select value={f.sex} onChange={(e) => set("sex", e.target.value as "" | "male" | "female")}><option value="">—</option><option value="male">{tr("Male")}</option><option value="female">{tr("Female")}</option></Select>
          </Field>
        </div>
        <Field label={tr("Allergies and things to avoid (optional)")} hint={tr("Shown at the top of the pet-sitter sheet.")}><textarea className="input h-16 w-full" maxLength={2000} value={f.allergies} onChange={(e) => set("allergies", e.target.value)} /></Field>
        <Details label={tr("Food")}>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Food")}><Input value={food.what} maxLength={120} placeholder={tr("Kibble, brand…")} onChange={(e) => setFood({ ...food, what: e.target.value })} /></Field>
            <Field label={tr("Per meal")}><Input value={food.amount} maxLength={120} placeholder="80 g" onChange={(e) => setFood({ ...food, amount: e.target.value })} /></Field>
            <Field label={tr("Meal times")} hint={tr("For example: 8:00 19:00")}><Input value={food.times} onChange={(e) => setFood({ ...food, times: e.target.value })} /></Field>
            <Field label={tr("Notes")} className="sm:col-span-2"><textarea className="input h-16 w-full" maxLength={2000} value={food.notes} onChange={(e) => setFood({ ...food, notes: e.target.value })} /></Field>
          </div>
        </Details>
        <Details label={tr("Vet")}>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Name")}><Input value={vet.name} maxLength={120} onChange={(e) => setVet({ ...vet, name: e.target.value })} /></Field>
            <Field label={tr("Phone")}><Input type="tel" value={vet.phone} maxLength={120} onChange={(e) => setVet({ ...vet, phone: e.target.value })} /></Field>
            <Field label={tr("Address")} className="sm:col-span-2"><textarea className="input h-14 w-full" maxLength={2000} value={vet.address} onChange={(e) => setVet({ ...vet, address: e.target.value })} /></Field>
          </div>
        </Details>
        <Details label={tr("More details")}>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("Color")}><Input value={f.color} maxLength={120} onChange={(e) => set("color", e.target.value)} /></Field>
            <Field label={tr("Chip or tattoo")}><Input value={f.chip} maxLength={120} onChange={(e) => set("chip", e.target.value)} /></Field>
            <div className="sm:col-span-2"><Switch checked={f.neutered} onChange={(v) => set("neutered", v)} label={tr("Neutered")} /></div>
            <Field label={tr("Notes")} className="sm:col-span-2"><textarea className="input h-16 w-full" maxLength={2000} value={f.notes} onChange={(e) => set("notes", e.target.value)} /></Field>
          </div>
        </Details>
        {!pet && <ShareChoice value={share} onChange={setShare} />}
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

/** Makes a photo small (at most 800 px, JPEG) before sending it. */
async function shrink(file: File): Promise<Blob> {
  const bmp = await createImageBitmap(file);
  const scale = Math.min(1, 800 / Math.max(bmp.width, bmp.height));
  const c = document.createElement("canvas");
  c.width = Math.round(bmp.width * scale);
  c.height = Math.round(bmp.height * scale);
  c.getContext("2d")!.drawImage(bmp, 0, 0, c.width, c.height);
  bmp.close();
  return new Promise((res, rej) => c.toBlob((b) => (b ? res(b) : rej(new Error(tr("The photo could not be read")))), "image/jpeg", 0.85));
}

function PhotoModal({ pet, onClose }: { pet: Pet; onClose: () => void }) {
  const qc = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const send = useMutation({
    mutationFn: async (file: File) => {
      // A picture the browser cannot redraw is sent as it is (the NAS takes JPEG and PNG).
      const body = await shrink(file).catch(() => file);
      const res = await fetch(`/api/pets/${pet.id}/photo`, { method: "POST", credentials: "same-origin", headers: { "X-Strata": "1", "Accept-Language": lang, "Content-Type": body.type || "application/octet-stream" }, body });
      if (!res.ok) throw new Error((await res.json().catch(() => null))?.error ?? res.statusText);
    },
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["pets"] }); onClose(); },
  });
  const call = usePetCall();
  return (
    <Modal open onClose={onClose} title={tr("Photo of {0}", pet.name)}
      footer={<>
        {pet.hasPhoto && <Button variant="ghost" className="mr-auto" icon={<Trash2 size={14} />} onClick={() => call.mutate({ method: "del", path: `/api/pets/${pet.id}/photo` }, { onSuccess: onClose })}>{tr("Remove the photo")}</Button>}
        <Button onClick={onClose}>{tr("Cancel")}</Button>
        <Button variant="primary" icon={<Camera size={14} />} loading={send.isPending} onClick={() => input.current?.click()}>{tr("Choose a photo")}</Button>
      </>}>
      <div className="flex flex-col items-center gap-3 text-center">
        <Avatar id={pet.id} species={pet.species} photo={pet.hasPhoto} version={pet.updated} size={140} />
        <p className="text-[13px] text-muted">{tr("The photo helps the pet-sitter recognise {0}. It is made smaller before being sent.", pet.name)}</p>
        <input ref={input} type="file" accept="image/*" hidden onChange={(e) => { const f = e.target.files?.[0]; if (f) send.mutate(f); e.target.value = ""; }} />
        <ErrorBox error={send.error ? new Error(srv(send.error.message)) : null} />
      </div>
    </Modal>
  );
}

/* ---------- Pet-sitter sheet and its guest link ---------- */

function SitterModal({ pet, onClose }: { pet: Pet; onClose: () => void }) {
  const qc = useQueryClient();
  const call = usePetCall();
  const { toast, confirm } = useUI();
  const [instructions, setInstructions] = useState(pet.sitter.instructions ?? "");
  const [contacts, setContacts] = useState(pet.sitter.contacts ?? "");
  const [days, setDays] = useState(14);
  const [preview, setPreview] = useState(false);
  const [qr, setQr] = useState("");
  const link = pet.link && !pet.link.expired ? pet.link : undefined;
  const { base, reach } = useLinkBase(true);
  const url = link?.token ? `${base}/pet/${link.token}` : "";
  useEffect(() => { if (url) QRCode.toDataURL(url, { margin: 1, width: 200 }).then(setQr).catch(() => setQr("")); else setQr(""); }, [url]);
  const dirty = instructions !== (pet.sitter.instructions ?? "") || contacts !== (pet.sitter.contacts ?? "");
  const saveText = useMutation({
    mutationFn: () => api.put(`/api/pets/${pet.id}`, { sitter: { instructions, contacts } }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["pets"] }); toast(tr("Saved"), "ok"); },
  });
  const makeLink = () => call.mutate({ method: "post", path: `/api/pets/${pet.id}/link`, body: { days } });
  const removeLink = async () => {
    if (await confirm({ title: tr("Stop the link"), text: tr("The pet-sitter will no longer be able to open the sheet."), confirm: tr("Stop the link"), danger: true })) {
      call.mutate({ method: "del", path: `/api/pets/${pet.id}/link` });
    }
  };
  return (
    <Modal open onClose={onClose} wide title={tr("Pet-sitter sheet: {0}", pet.name)}
      footer={<>
        <Button variant="ghost" className="mr-auto" icon={<Printer size={14} />} onClick={() => setPreview(true)}>{tr("See and print")}</Button>
        <Button onClick={onClose}>{tr("Close")}</Button>
        <Button variant="primary" disabled={!dirty} loading={saveText.isPending} onClick={() => saveText.mutate()}>{tr("Save")}</Button>
      </>}>
      <div className="space-y-4">
        <p className="text-[13.5px] text-muted">{tr("The sheet gathers what someone looking after {0} needs: food, treatments, the vet, your instructions. Visits, notes and weights stay private.", pet.name)}</p>
        <Field label={tr("Instructions")} hint={tr("Walks, habits, fears, where things are…")}><textarea className="input h-28 w-full" maxLength={2000} value={instructions} onChange={(e) => setInstructions(e.target.value)} /></Field>
        <Field label={tr("Who to call")} hint={tr("Your phone number, a neighbour, a relative…")}><textarea className="input h-16 w-full" maxLength={2000} value={contacts} onChange={(e) => setContacts(e.target.value)} /></Field>
        <ErrorBox error={saveText.error} />

        <section className="rounded-2xl border border-line p-4">
          <h3 className="mb-1 flex items-center gap-2 text-[14px] font-semibold"><Link2 size={15} className="text-accent" />{tr("Guest link")}</h3>
          {!pet.mine ? (
            <p className="text-[13px] text-muted">{link ? tr("A guest link is open until {0}.", dateTime(link.expires)) : tr("Only {0}, who owns the pet, can make a guest link.", pet.owner)}</p>
          ) : link && url ? (
            <div className="flex flex-col gap-4 sm:flex-row">
              {qr && <img src={qr} alt={tr("QR code of the link")} className="h-36 w-36 shrink-0 rounded-lg bg-white p-1" />}
              <div className="min-w-0 flex-1 space-y-2">
                <p className="text-[13px]">{tr("Anyone with this link sees the sheet, without an account, until {0}.", dateTime(link.expires))} {trn(link.views, "Opened {0} time.", "Opened {0} times.", link.views)}</p>
                <Input readOnly value={url} onFocus={(e) => e.target.select()} aria-label={tr("Guest link")} />
                <LinkReach reach={reach} />
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" icon={<Copy size={14} />} onClick={async () => toast((await copyText(url)) ? tr("Link copied") : tr("Copy failed: select the link and copy it"), "ok")}>{tr("Copy")}</Button>
                  <a href={url} target="_blank" rel="noopener noreferrer"><Button size="sm">{tr("Open")}</Button></a>
                  <Button size="sm" variant="ghost" icon={<Trash2 size={14} />} onClick={removeLink}>{tr("Stop the link")}</Button>
                </div>
              </div>
            </div>
          ) : (
            <div className="space-y-2">
              <p className="text-[13px] text-muted">{tr("Send a link to the pet-sitter: they open the sheet on their phone without an account. The link stops by itself after the chosen time.")}</p>
              {dirty && <p className="text-[12.5px] text-warn">{tr("Save your changes first: the link shows the saved sheet.")}</p>}
              <div className="flex flex-wrap items-end gap-2">
                <Field label={tr("Valid for")}>
                  <Select value={String(days)} onChange={(e) => setDays(Number(e.target.value))}>
                    {[3, 7, 14, 30, 90].map((d) => <option key={d} value={d}>{trn(d, "{0} day", "{0} days", d)}</option>)}
                  </Select>
                </Field>
                <Button variant="primary" icon={<Link2 size={14} />} loading={call.isPending} onClick={makeLink}>{tr("Make a guest link")}</Button>
              </div>
            </div>
          )}
        </section>
      </div>
      {preview && <SheetPreview pet={pet} onClose={() => setPreview(false)} />}
    </Modal>
  );
}

/** The sheet as the pet-sitter sees it, with printing. */
function SheetPreview({ pet, onClose }: { pet: Pet; onClose: () => void }) {
  const id = pet.id;
  const q = useQuery({ queryKey: ["pets", "sheet", id], queryFn: () => api.get<Sheet>(`/api/pets/${id}/sheet`) });
  const [printing, setPrinting] = useState(false);
  useEffect(() => {
    if (!printing) return;
    document.documentElement.classList.add("pets-printing");
    const t = setTimeout(() => {
      window.print();
      document.documentElement.classList.remove("pets-printing");
      setPrinting(false);
    }, 300);
    return () => { clearTimeout(t); document.documentElement.classList.remove("pets-printing"); };
  }, [printing]);
  const photo = `/api/pets/${pet.id}/photo?v=${encodeURIComponent(pet.updated)}`;
  return (
    <Modal open onClose={onClose} wide="xl" title={tr("Pet-sitter sheet: {0}", pet.name)}
      footer={<><Button onClick={onClose}>{tr("Close")}</Button><Button variant="primary" icon={<Printer size={14} />} disabled={!q.data} onClick={() => setPrinting(true)}>{tr("Print")}</Button></>}>
      {q.data ? <SheetView sheet={q.data} photo={photo} /> : q.isLoading ? <Spinner /> : <ErrorBox error={q.error} />}
      {printing && q.data && createPortal(<div className="pets-print-root bg-white p-6 text-black"><SheetView sheet={q.data} photo={photo} /></div>, document.body)}
    </Modal>
  );
}

/* ---------- Sharing and settings ---------- */

function ShareModal({ pet, onClose }: { pet: Pet; onClose: () => void }) {
  const [share, setShare] = useState<PetShare>(pet.share);
  const call = usePetCall();
  return (
    <Modal open onClose={onClose} title={tr("Share \"{0}\"", pet.name)}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={call.isPending} onClick={() => call.mutate({ method: "put", path: `/api/pets/${pet.id}`, body: { share } }, { onSuccess: onClose })}>{tr("Save")}</Button></>}>
      <ShareChoice value={share} onChange={setShare} />
    </Modal>
  );
}

/** Who has the pet: only me, some people, a group of mine, or every account. */
function ShareChoice({ value, onChange }: { value: PetShare; onChange: (s: PetShare) => void }) {
  const people = useQuery({ queryKey: ["pets", "people"], queryFn: () => api.get<{ people: { name: string; fullName?: string }[]; groups: string[] }>("/api/pets/people") });
  const [typed, setTyped] = useState("");
  const users = value.users ?? [];
  const known = people.data?.people ?? [];
  const extra = users.filter((u) => !known.some((p) => p.name === u));
  const groups = people.data?.groups ?? [];
  const toggle = (n: string) => onChange({ mode: "people", users: users.includes(n) ? users.filter((u) => u !== n) : [...users, n] });
  const addTyped = () => { const t = typed.trim(); if (t && !users.includes(t)) toggle(t); setTyped(""); };
  const opt = (mode: ShareMode, label: string, hint: string, disabled = false) => (
    <label className={cx("flex cursor-pointer items-start gap-3 rounded-xl border p-3", value.mode === mode ? "border-accent bg-accent-soft/40" : "border-line", disabled && "cursor-not-allowed opacity-50")}>
      <input type="radio" name="pet-share" className="mt-1 accent-[var(--accent)]" disabled={disabled} checked={value.mode === mode}
        onChange={() => onChange(mode === "group" ? { mode, group: value.group || groups[0] } : mode === "people" ? { mode, users } : { mode })} />
      <span><span className="flex items-center gap-1.5 text-[13.5px] font-medium">{shareIcon(mode)}{label}</span><span className="block text-[12px] text-muted">{hint}</span></span>
    </label>
  );
  return (
    <div className="space-y-2" role="radiogroup" aria-label={tr("Who has the pet")}>
      <p className="text-[12.5px] font-medium text-muted">{tr("Who has the pet")}</p>
      {opt("private", tr("Only me"), tr("Nobody else sees it, not even an administrator."))}
      {opt("people", tr("Some people"), tr("They see the health book and fill it in (a weighing, a treatment given…)."))}
      {value.mode === "people" && (
        <div className="ml-7 space-y-2">
          {[...known.map((p) => p.name), ...extra].map((n) => (
            <label key={n} className="flex items-center gap-2 text-[13.5px]"><input type="checkbox" className="h-4 w-4 accent-[var(--accent)]" checked={users.includes(n)} onChange={() => toggle(n)} />{n}{known.find((p) => p.name === n)?.fullName && <span className="text-muted">({known.find((p) => p.name === n)?.fullName})</span>}</label>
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
    </div>
  );
}

function SettingsModal({ enabled, onClose }: { enabled: boolean; onClose: () => void }) {
  const [on, setOn] = useState(enabled);
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () => api.put("/api/pets/settings", { enabled: on }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["pets"] }); qc.invalidateQueries({ queryKey: ["ui"] }); qc.invalidateQueries({ queryKey: ["me"] }); onClose(); },
  });
  return (
    <Modal open onClose={onClose} title={tr("Pets settings")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <div className="space-y-3">
        <Switch checked={on} onChange={setOn} label={tr("Pets app turned on")} hint={tr("Off: the app disappears from the menus of the users, nobody can open the health books and the guest links stop (nothing is deleted).")} />
        <p className="text-[12.5px] text-muted">{tr("The health books are kept on the NAS system disk and are part of its system backup. Private pets stay private, administrators included.")}</p>
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}
