import { useEffect, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Bell, Phone, Pill, Printer, Stethoscope, Syringe, Utensils, X } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { tr } from "../lib/i18n";
import { ageLabel, dayLabel, dueLabel, kg, repeatLabel, speciesLabel, type Sheet } from "../lib/pets";
import { Button, Card, Empty, Spinner } from "../components/ui";
import { LangSwitch } from "../components/LangSwitch";
import { dateTime } from "../lib/format";
import logo from "../logo.svg";

// The pet-sitter sheet: what someone looking after the pet needs (food,
// treatments still running, the vet, the instructions and who to call).
// Opened without an account at /pet/<token> (guest link made by the owner,
// api/h_pets.go), and previewed or printed from the Pets page.

function Section({ icon, title, children }: { icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <section className="pet-sheet-section break-inside-avoid rounded-2xl border border-line p-4">
      <h2 className="mb-2 flex items-center gap-2 text-[14.5px] font-semibold"><span className="text-accent">{icon}</span>{title}</h2>
      {children}
    </section>
  );
}

const Line = ({ label, value }: { label: string; value?: ReactNode }) =>
  value ? <div className="flex gap-2 text-[13.5px]"><span className="w-32 shrink-0 text-muted">{label}</span><span className="min-w-0 break-words">{value}</span></div> : null;

/** The sheet itself; photo is the address of the pet's photo, if any. */
export function SheetView({ sheet: s, photo }: { sheet: Sheet; photo?: string }) {
  const sex = s.sex === "male" ? tr("Male") : s.sex === "female" ? tr("Female") : "";
  return (
    <div className="pet-sheet space-y-4">
      <div className="flex items-center gap-4">
        {photo && s.photo ? <img src={photo} alt="" className="h-24 w-24 shrink-0 rounded-2xl object-cover" /> : null}
        <div className="min-w-0">
          <h1 className="text-[24px] font-semibold tracking-tight">{s.name}</h1>
          <p className="text-[14px] text-muted">{[speciesLabel(s.species), s.breed, sex, s.birth ? ageLabel(s.birth) : ""].filter(Boolean).join(" · ")}</p>
        </div>
      </div>
      {s.allergies && (
        <div className="flex items-start gap-2 rounded-2xl border border-warn/40 bg-warn/10 p-3 text-[14px]">
          <AlertTriangle size={18} className="mt-0.5 shrink-0 text-warn" />
          <div><b>{tr("Allergies and things to avoid")}</b><p className="whitespace-pre-line">{s.allergies}</p></div>
        </div>
      )}
      <div className="grid gap-4 md:grid-cols-2">
        {s.instructions && (
          <Section icon={<Bell size={16} />} title={tr("Instructions")}>
            <p className="whitespace-pre-line text-[14px]">{s.instructions}</p>
          </Section>
        )}
        <Section icon={<Utensils size={16} />} title={tr("Food")}>
          {!s.food.what && !s.food.amount && !s.food.times.length && !s.food.notes ? <p className="text-[13.5px] text-muted">{tr("Nothing written.")}</p> : (
            <div className="space-y-1">
              <Line label={tr("Food")} value={s.food.what} />
              <Line label={tr("Per meal")} value={s.food.amount} />
              <Line label={tr("Meals")} value={s.food.times.join(" · ")} />
              {s.food.notes && <p className="whitespace-pre-line pt-1 text-[13.5px]">{s.food.notes}</p>}
            </div>
          )}
        </Section>
        <Section icon={<Pill size={16} />} title={tr("Treatments")}>
          {s.treatments.length === 0 ? <p className="text-[13.5px] text-muted">{tr("No treatment running.")}</p> : (
            <ul className="space-y-2">
              {s.treatments.map((t, i) => (
                <li key={i} className="text-[13.5px]">
                  <b>{t.name}</b>{t.dose ? ` · ${t.dose}` : ""}
                  <span className="block text-muted">{repeatLabel(t.repeat)}{t.next ? ` · ${tr("Next time: {0}", dayLabel(t.next))}` : ""}{t.until ? ` · ${tr("Until {0}", dayLabel(t.until))}` : ""}</span>
                  {t.note && <span className="block whitespace-pre-line">{t.note}</span>}
                </li>
              ))}
            </ul>
          )}
        </Section>
        {s.reminders.length > 0 && (
          <Section icon={<Bell size={16} />} title={tr("Coming up")}>
            <ul className="space-y-1 text-[13.5px]">{s.reminders.map((r, i) => <li key={i}><b>{r.text}</b> · {dueLabel(r.due)}</li>)}</ul>
          </Section>
        )}
        <Section icon={<Stethoscope size={16} />} title={tr("Vet")}>
          {!s.vet.name && !s.vet.phone && !s.vet.address ? <p className="text-[13.5px] text-muted">{tr("Nothing written.")}</p> : (
            <div className="space-y-1 text-[13.5px]">
              {s.vet.name && <b className="block">{s.vet.name}</b>}
              {s.vet.phone && <a className="flex items-center gap-1.5 text-accent" href={`tel:${s.vet.phone.replace(/[^\d+]/g, "")}`}><Phone size={14} />{s.vet.phone}</a>}
              {s.vet.address && <p className="whitespace-pre-line">{s.vet.address}</p>}
            </div>
          )}
        </Section>
        {s.contacts && (
          <Section icon={<Phone size={16} />} title={tr("Who to call")}>
            <p className="whitespace-pre-line text-[14px]">{s.contacts}</p>
          </Section>
        )}
        <Section icon={<Syringe size={16} />} title={tr("Identity and vaccines")}>
          <div className="space-y-1">
            <Line label={tr("Color")} value={s.color} />
            <Line label={tr("Chip or tattoo")} value={s.chip} />
            <Line label={tr("Neutered")} value={s.neutered ? tr("Yes") : ""} />
            <Line label={tr("Weight")} value={s.weight ? `${kg(s.weight.kg)} (${dayLabel(s.weight.date)})` : ""} />
            {s.vaccines.map((v, i) => <Line key={i} label={v.name} value={tr("Done on {0}", dayLabel(v.date)) + (v.next ? ` · ${tr("booster {0}", dayLabel(v.next))}` : "")} />)}
          </div>
        </Section>
      </div>
    </div>
  );
}

/** The page opened by the guest link (no account). */
export default function PublicPetSheet({ token }: { token: string }) {
  const q = useQuery({ queryKey: ["pet-sheet", token], queryFn: () => api.get<Sheet>(`/api/pet-sheet/${token}`), retry: false });
  useEffect(() => { if (q.data?.name) document.title = q.data.name; }, [q.data?.name]);
  const s = q.data;
  return (
    <div className="min-h-screen bg-bg">
      <header className="flex items-center gap-3 border-b border-line px-5 py-3 print:hidden">
        <img src={logo} alt="" className="h-7 w-7" />
        <div className="min-w-0 flex-1">
          <div className="truncate font-semibold">{s ? tr("Pet-sitter sheet: {0}", s.name) : "StrataOS"}</div>
          {s && <div className="text-muted text-[12px]">{tr("Shared by {0}", s.owner)}{s.expires ? ` · ${tr("until {0}", dateTime(s.expires))}` : ""}</div>}
        </div>
        {s && <Button size="sm" icon={<Printer size={14} />} onClick={() => window.print()}>{tr("Print")}</Button>}
        <LangSwitch className="flex items-center gap-1.5 text-muted text-[12.5px]" />
      </header>
      <main className="mx-auto max-w-4xl p-4 sm:p-6">
        {q.isLoading ? <Spinner /> : !s ? (
          <Card><Empty icon={<X />} title={q.error instanceof ApiError && q.error.status === 410 ? tr("This link has expired or been deleted") : tr("Link not found")} text={tr("Ask the person who sent it to you for a new link.")} /></Card>
        ) : <SheetView sheet={s} photo={`/api/pet-sheet/${token}/photo`} />}
      </main>
    </div>
  );
}
