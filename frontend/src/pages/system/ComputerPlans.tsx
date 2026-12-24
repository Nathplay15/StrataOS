// Backup plans of the computers (Backup → Computers): what the StrataOS
// app of the accounts' computers backs up, when, how long earlier versions
// stay and what is left out. The app gets its plan at its next report to
// the NAS (within minutes); see backend api/h_computer_plans.go.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, ClipboardList, Lock, Pencil, Plus, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { Group, User } from "../../lib/types";
import { Badge, Button, Card, Checkbox, Field, IconButton, Input, Modal, Notice, Select, Switch, useUI } from "../../components/ui";
import { tr, trn } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";

export type ComputerPlan = {
  id: string; name: string; users?: string[]; groups?: string[]; folders: string[]; exclude?: string[];
  everyMin: number; fromHour?: number; toHour?: number; keepDays: number; keepVersions?: number;
  onBattery?: boolean; locked?: boolean; createFolder?: boolean; rev?: string;
};

export const folderKeys = ["documents", "desktop", "pictures", "music", "videos", "downloads"] as const;
export const folderLabel = (k: string) => ({
  documents: tr("Documents"), desktop: tr("Desktop"), pictures: tr("Pictures"), music: tr("Music"), videos: tr("Videos"), downloads: tr("Downloads"),
} as Record<string, string>)[k] ?? k.replace(/^~\//, "");

export const everyLabel = (m: number) => m >= 1440 ? tr("Once a day") : m >= 360 ? tr("Every 6 hours") : m >= 60 ? tr("Every hour") : tr("Every 15 minutes");
const hourLabel = (h: number) => `${String(h).padStart(2, "0")}:00`;

/** "Every hour · 22:00–06:00 · 30 days" */
export function planSummary(p: ComputerPlan) {
  const parts = [everyLabel(p.everyMin)];
  if ((p.fromHour ?? 0) !== (p.toHour ?? 0)) parts.push(tr("between {0} and {1}", hourLabel(p.fromHour ?? 0), hourLabel(p.toHour ?? 0)));
  parts.push(trn(p.keepDays, "versions kept {0} day", "versions kept {0} days"));
  if (p.keepVersions) parts.push(trn(p.keepVersions, "at most {0} version per file", "at most {0} versions per file"));
  return parts.join(" · ");
}

const blank = (): ComputerPlan => ({ id: "", name: "", folders: ["documents", "desktop", "pictures"], everyMin: 60, keepDays: 30, createFolder: true, exclude: [] });

/** The exclusions offered with one click. */
const suggested = ["*.iso", "*.vhdx", "*.vmdk", "node_modules", "*.tmp"];

function PlanModal({ plan, onClose, onSave, saving }: { plan: ComputerPlan; onClose: () => void; onSave: (p: ComputerPlan) => void; saving: boolean }) {
  const simple = simpleMode(useUILevel());
  const [p, setP] = useState<ComputerPlan>({ ...plan, exclude: plan.exclude ?? [], users: plan.users ?? [], groups: plan.groups ?? [] });
  const [custom, setCustom] = useState(p.folders.filter((f) => f.startsWith("~/")).map((f) => f.slice(2)).join("\n"));
  const [excl, setExcl] = useState((p.exclude ?? []).join("\n"));
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users") });
  const groups = useQuery({ queryKey: ["groups"], queryFn: () => api.get<Group[]>("/api/groups"), enabled: !simple });
  const set = <K extends keyof ComputerPlan>(k: K, v: ComputerPlan[K]) => setP((x) => ({ ...x, [k]: v }));
  const toggle = (list: string[] | undefined, v: string, on: boolean) => on ? [...(list ?? []).filter((x) => x !== v), v] : (list ?? []).filter((x) => x !== v);
  const everyone = !p.users?.length && !p.groups?.length;
  const windowed = (p.fromHour ?? 0) !== (p.toHour ?? 0);
  const lines = (s: string) => s.split("\n").map((x) => x.trim()).filter(Boolean);
  const result = (): ComputerPlan => ({
    ...p,
    folders: [...p.folders.filter((f) => !f.startsWith("~/")), ...lines(custom).map((c) => "~/" + c.replace(/^~?[\\/]*/, ""))],
    exclude: lines(excl),
  });
  return (
    <Modal open onClose={onClose} wide title={plan.id ? tr("Edit the backup plan") : tr("New backup plan")}
      footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={saving} disabled={!p.name.trim() || !result().folders.length} onClick={() => onSave(result())}>{tr("Save")}</Button></>}>
      <div className="space-y-4">
        <Field label={tr("Name")}><Input value={p.name} maxLength={64} placeholder={tr("For example: Office computers")} onChange={(e) => set("name", e.target.value)} /></Field>
        <Field label={tr("For")} hint={tr("A computer follows the first plan that names its account (or one of its groups), else the plan for everyone.")}>
          <div className="space-y-2">
            <Checkbox checked={everyone} onChange={(on) => { if (on) setP((x) => ({ ...x, users: [], groups: [] })); }} label={tr("Every account")} />
            <div className="flex flex-wrap gap-x-4 gap-y-1.5">
              {(users.data ?? []).map((u) => <Checkbox key={u.username} checked={!!p.users?.includes(u.username)} onChange={(on) => set("users", toggle(p.users, u.username, on))} label={u.fullName || u.username} />)}
            </div>
            {!simple && !!groups.data?.filter((g) => !g.system).length && (
              <div className="flex flex-wrap gap-x-4 gap-y-1.5">
                {groups.data.filter((g) => !g.system).map((g) => <Checkbox key={g.name} checked={!!p.groups?.includes(g.name)} onChange={(on) => set("groups", toggle(p.groups, g.name, on))} label={tr("Group {0}", g.name)} />)}
              </div>
            )}
          </div>
        </Field>
        <Field label={tr("Folders to back up")} hint={tr("Found on each computer, Windows, Mac or Linux, in its own language.")}>
          <div className="flex flex-wrap gap-x-4 gap-y-1.5">
            {folderKeys.map((k) => <Checkbox key={k} checked={p.folders.includes(k)} onChange={(on) => set("folders", toggle(p.folders, k, on))} label={folderLabel(k)} />)}
          </div>
        </Field>
        {!simple && (
          <Field label={tr("Other folders of the user's home")} hint={tr("One per line, from the home folder: Projects, or Work/2026.")}>
            <textarea className="input mono min-h-[56px] w-full text-[12.5px]" value={custom} onChange={(e) => setCustom(e.target.value)} />
          </Field>
        )}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("How often")}>
            <Select value={p.everyMin} onChange={(e) => set("everyMin", +e.target.value)}>
              {[15, 60, 360, 1440].map((m) => <option key={m} value={m}>{everyLabel(m)}</option>)}
            </Select>
          </Field>
          <Field label={tr("Keep earlier versions and deleted files")}>
            <Select value={p.keepDays} onChange={(e) => set("keepDays", +e.target.value)}>
              {[7, 30, 90, 365].map((d) => <option key={d} value={d}>{trn(d, "{0} day", "{0} days")}</option>)}
            </Select>
          </Field>
        </div>
        <div className="space-y-2">
          <Switch checked={windowed} onChange={(on) => setP((x) => ({ ...x, fromHour: on ? 20 : 0, toHour: on ? 7 : 0 }))} label={tr("Only at some hours")} hint={tr("Backups start in this window only (computer time), for example at night. “Back up now” still works at any time.")} />
          {windowed && (
            <div className="flex flex-wrap items-center gap-2 pl-12 text-[13px]">
              {tr("From")}
              <Select aria-label={tr("From")} className="!w-28" value={p.fromHour ?? 0} onChange={(e) => set("fromHour", +e.target.value)}>{Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{hourLabel(h)}</option>)}</Select>
              {tr("to")}
              <Select aria-label={tr("to")} className="!w-28" value={p.toHour ?? 0} onChange={(e) => set("toHour", +e.target.value)}>{Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{hourLabel(h)}</option>)}</Select>
            </div>
          )}
        </div>
        {!simple && (
          <>
            <Field label={tr("Versions kept per file")}>
              <Select value={p.keepVersions ?? 0} onChange={(e) => set("keepVersions", +e.target.value)}>
                <option value={0}>{tr("No limit (only the days above)")}</option>
                {[3, 5, 10, 30, 100].map((n) => <option key={n} value={n}>{trn(n, "At most {0} version", "At most {0} versions")}</option>)}
              </Select>
            </Field>
            <Field label={tr("Leave out")} hint={tr("One per line: a name (*.iso, node_modules) or a path inside a folder (Projects/*/build).")}>
              <textarea className="input mono min-h-[70px] w-full text-[12.5px]" value={excl} onChange={(e) => setExcl(e.target.value)} />
              <div className="mt-1.5 flex flex-wrap gap-1">
                {suggested.filter((x) => !lines(excl).includes(x)).map((x) => <button key={x} type="button" className="rounded-md border border-line px-1.5 py-0.5 font-mono text-[11.5px] hover:border-accent" onClick={() => setExcl((e) => [...lines(e), x].join("\n"))}>+ {x}</button>)}
              </div>
            </Field>
          </>
        )}
        <div className="space-y-3">
          <Switch checked={!!p.onBattery} onChange={(v) => set("onBattery", v)} label={tr("Also back up on battery")} hint={tr("Off: a laptop waits for its power cable.")} />
          <Switch checked={!!p.createFolder} onChange={(v) => set("createFolder", v)} label={tr("Create a private folder for accounts that have none")} hint={tr("The backups go to a shared folder of the account that other accounts (except administrators) cannot read, created when it is missing.")} />
          <Switch checked={!!p.locked} onChange={(v) => set("locked", v)} label={tr("Users cannot turn it off or change it")} hint={tr("On the computer, the backup cannot be paused, turned off or given other settings; the user can still add folders and restore.")} />
        </div>
      </div>
    </Modal>
  );
}

/** The plans, in order, with their editor. */
export function PlansCard({ plans }: { plans: ComputerPlan[] }) {
  const { confirm } = useUI();
  const simple = simpleMode(useUILevel());
  const [edit, setEdit] = useState<ComputerPlan | null>(null);
  const save = useAction((list: ComputerPlan[]) => api.put("/api/computers/plans", list), { success: tr("Backup plans saved: the computers get them within a few minutes"), onDone: () => setEdit(null) });
  const put = (p: ComputerPlan) => save.mutate(p.id ? plans.map((x) => (x.id === p.id ? p : x)) : [...plans, p]);
  const move = (i: number, d: number) => {
    const l = [...plans];
    [l[i], l[i + d]] = [l[i + d], l[i]];
    save.mutate(l);
  };
  const who = (p: ComputerPlan) => !p.users?.length && !p.groups?.length ? tr("Every account") : [...(p.users ?? []), ...(p.groups ?? []).map((g) => tr("group {0}", g))].join(", ");
  return (
    <Card className="mb-4" title={tr("Backup plans")} actions={<Button size="sm" icon={<Plus size={14} />} onClick={() => setEdit(blank())}>{tr("New backup plan")}</Button>}>
      {!plans.length ? (
        <div className="flex items-start gap-3 text-[13px]">
          <ClipboardList size={18} className="mt-0.5 shrink-0 text-accent" />
          <p className="text-muted">{tr("Decide here what the computers back up, when and for how long: every computer with the StrataOS app follows its plan, without anything to set up on it.")}</p>
        </div>
      ) : (
        <div className="divide-y divide-line">
          {plans.map((p, i) => (
            <div key={p.id} className="flex flex-wrap items-center gap-3 py-2.5 first:pt-0 last:pb-0">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2 text-[13.5px] font-medium">{p.name}{p.locked && <Badge tone="accent"><Lock size={11} /> {tr("Locked")}</Badge>}</div>
                <div className="text-muted text-[12px]">{who(p)} · {p.folders.map(folderLabel).join(", ")}</div>
                <div className="text-muted text-[12px]">{planSummary(p)}{p.exclude?.length ? ` · ${trn(p.exclude.length, "{0} exclusion", "{0} exclusions")}` : ""}</div>
              </div>
              {!simple && plans.length > 1 && <>
                <IconButton title={tr("Move up")} disabled={i === 0 || save.isPending} onClick={() => move(i, -1)}><ArrowUp size={15} /></IconButton>
                <IconButton title={tr("Move down")} disabled={i === plans.length - 1 || save.isPending} onClick={() => move(i, 1)}><ArrowDown size={15} /></IconButton>
              </>}
              <IconButton title={tr("Edit")} onClick={() => setEdit(p)}><Pencil size={15} /></IconButton>
              <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => {
                if (await confirm({ title: tr("Delete the plan {0}?", p.name), text: tr("The computers keep backing up with the same settings, which their users can then change. Nothing is deleted on the NAS."), danger: true })) save.mutate(plans.filter((x) => x.id !== p.id));
              }}><Trash2 size={15} /></IconButton>
            </div>
          ))}
        </div>
      )}
      {plans.length > 0 && <div className="mt-3"><Notice>{tr("Computers with an up-to-date StrataOS app follow the plans; older apps keep their own settings until they are updated.")}</Notice></div>}
      {edit && <PlanModal plan={edit} saving={save.isPending} onClose={() => setEdit(null)} onSave={put} />}
    </Card>
  );
}
