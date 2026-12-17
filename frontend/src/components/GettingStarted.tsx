import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, Check, DatabaseBackup, FolderInput, HardDrive, Rocket, Share2, ShieldCheck, Users } from "lucide-react";
import type { ReactNode } from "react";
import { api, errorDetail } from "../lib/api";
import { cx } from "../lib/format";
import { tr } from "../lib/i18n";
import { openAccountDialog, postIntent, revealElement } from "../lib/intent";
import type { Me } from "../lib/types";
import { AppLink } from "./AppLink";
import { Button, Progress, useUI } from "./ui";

// The getting-started list of a new NAS (api/h_start.go): five steps, each
// ticked from the real state of the NAS, each a link to the right place.
// Hidden by an administrator once done (or before, after a question); a NAS
// set up before it existed never shows it.

export type StartList = { show: boolean; storage: boolean; share: boolean; user: boolean; backup: boolean; notifications: boolean; done: boolean };

export function useStartList(enabled: boolean) {
  return useQuery({
    queryKey: ["ui-start"],
    queryFn: () => api.get<StartList>("/api/ui/start"),
    enabled,
    staleTime: 10_000,
    // Ticks follow what the administrator does in other windows.
    refetchInterval: (q) => (q.state.data?.show ? 20_000 : false),
  });
}

type Step = { id: keyof Omit<StartList, "show" | "done">; icon: ReactNode; title: string; text: string; to: string; hash?: string; action: string };

const STEPS: Step[] = [
  { id: "storage", icon: <HardDrive size={17} />, title: tr("Create the storage"), text: tr("Choose the disks that keep your files, with protection against a disk failure."), to: "/storage/volumes", action: tr("Create storage") },
  { id: "share", icon: <Share2 size={17} />, title: tr("Create a shared folder"), text: tr("A folder for photos, films or documents, open from your computers and phones."), to: "/shares", action: tr("Add a folder") },
  { id: "user", icon: <Users size={17} />, title: tr("Add the people at home"), text: tr("One account per person: their own password and their own files."), to: "/users", action: tr("Add a user") },
  { id: "backup", icon: <DatabaseBackup size={17} />, title: tr("Back up your files"), text: tr("A copy on a USB disk, another NAS or the cloud: the NAS alone does not protect against theft, fire or a mistake."), to: "/backup", action: tr("Set up a backup") },
  { id: "notifications", icon: <Bell size={17} />, title: tr("Be told when something goes wrong"), text: tr("An e-mail or a message on your phone when a disk fails or a backup stops."), to: "/system/settings", hash: "settings-email", action: tr("Set up alerts") },
];

function useHide() {
  const qc = useQueryClient();
  const { confirm, toast } = useUI();
  return async (done: boolean) => {
    if (!done && !(await confirm({ title: tr("Hide the getting-started list?"), text: tr("Some steps are not done yet. You can show the list again in Settings."), confirm: tr("Hide") }))) return;
    try {
      qc.setQueryData(["ui-start"], await api.put<StartList>("/api/ui/start", { hidden: true }));
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    }
  };
}

/** The card on top of the Overview (administrators). onStorage opens the guided storage dialog. */
export function GettingStartedCard({ onStorage }: { onStorage?: () => void }) {
  const q = useStartList(true);
  const hide = useHide();
  const l = q.data;
  if (!l?.show) return null;
  const count = STEPS.filter((s) => l[s.id]).length;
  return (
    <section aria-label={tr("Getting started")} className="card mb-5 p-5">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Rocket size={20} className="shrink-0 text-accent" />
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{l.done ? tr("Your NAS is ready") : tr("Getting started")}</h2>
          <div className="text-muted text-[12.5px]">{l.done ? tr("Every step is done. You can hide this list.") : tr("{0} of {1} steps done", count, STEPS.length)}</div>
        </div>
        <Button size="sm" variant={l.done ? "primary" : "ghost"} onClick={() => hide(l.done)}>{l.done ? tr("Hide this list") : tr("Hide")}</Button>
      </div>
      <Progress value={(count / STEPS.length) * 100} className="mb-4" />
      <ol className="space-y-2">
        {STEPS.map((s, i) => {
          const ok = l[s.id];
          return (
            <li key={s.id} className={cx("flex flex-wrap items-center gap-3 rounded-xl border px-4 py-3", ok ? "border-line bg-panel-2/40" : "border-line bg-panel-2")}>
              <span className={cx("flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-[12.5px] font-semibold", ok ? "bg-ok/20 text-ok" : "bg-accent-soft text-accent")} aria-hidden>{ok ? <Check size={15} strokeWidth={3} /> : i + 1}</span>
              {/* At least 12rem of text: on a phone the button goes under it. */}
              <div className="min-w-[12rem] flex-1">
                <div className={cx("flex items-center gap-2 text-[13.5px] font-medium", ok && "text-muted")}>{s.icon}{s.title}{ok && <span className="sr-only">{tr("(done)")}</span>}</div>
                {!ok && <div className="mt-0.5 text-muted text-[12.5px]">{s.text}</div>}
              </div>
              {!ok && <div className="ml-auto">{s.id === "storage" && onStorage ? (
                <Button size="sm" variant="primary" onClick={onStorage}>{s.action}</Button>
              ) : (
                <span onClick={() => s.hash && revealElement(s.hash)}><AppLink to={s.to} className="btn inline-flex items-center rounded-[9px] border border-line bg-panel px-3 py-1.5 text-[12.5px] font-medium hover:border-accent/50">{s.action}</AppLink></span>
              )}</div>}
            </li>
          );
        })}
      </ol>
      <ProtectAccount />
      {/* Coming from another NAS is not a step (nothing to tick): a door,
          always there while the list shows, to the Migration page. */}
      <div className="mt-3 flex flex-wrap items-center gap-3 rounded-xl border border-dashed border-line px-4 py-3">
        <FolderInput size={17} className="shrink-0 text-accent" />
        <div className="min-w-[12rem] flex-1">
          <div className="text-[13.5px] font-medium">{tr("Coming from Synology, QNAP, UGREEN or TerraMaster?")}</div>
          <div className="mt-0.5 text-muted text-[12.5px]">{tr("Copy the files of your old NAS (SMB, NFS or rsync) into a shared folder here, at your pace. Nothing is deleted on the old NAS unless you ask for it.")}</div>
        </div>
        <div className="ml-auto flex flex-wrap gap-2">
          <span onClick={() => postIntent({ page: "help", anchor: "autre-nas" })}><AppLink to="/help#autre-nas" className="btn inline-flex items-center rounded-[9px] border border-line bg-panel px-3 py-1.5 text-[12.5px] font-medium hover:border-accent/50">{tr("Where are my apps?")}</AppLink></span>
          <AppLink to="/migration" className="btn inline-flex items-center rounded-[9px] border border-line bg-panel px-3 py-1.5 text-[12.5px] font-medium hover:border-accent/50">{tr("Open Migration")}</AppLink>
        </div>
      </div>
    </section>
  );
}

/** Two-factor authentication, while the account has none: a line of the
 *  list instead of a window at sign-in (TwoFactorPrompt waits for the list). */
function ProtectAccount() {
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), staleTime: 60_000 });
  if (!me.data?.twoFactorPrompt?.show) return null;
  return (
    <div className="mt-3 flex flex-wrap items-center gap-3 rounded-xl border border-line bg-panel-2 px-4 py-3">
      <ShieldCheck size={17} className="shrink-0 text-accent" />
      <div className="min-w-[12rem] flex-1">
        <div className="text-[13.5px] font-medium">{tr("Protect your account")}</div>
        <div className="mt-0.5 text-muted text-[12.5px]">{tr("A second step at sign-in (a code on your phone or a passkey): a stolen password is then no longer enough.")}</div>
      </div>
      <div className="ml-auto"><Button size="sm" onClick={() => openAccountDialog("2fa")}>{tr("Turn it on")}</Button></div>
    </div>
  );
}

/** The steps for the desktop's side panel (null while the list is not shown). */
export function useStartSteps(admin: boolean) {
  const q = useStartList(admin);
  const l = q.data;
  if (!admin || !l?.show) return null;
  return { done: l.done, count: STEPS.filter((s) => l[s.id]).length, steps: STEPS.map((s) => ({ ...s, ok: l[s.id] })) };
}
