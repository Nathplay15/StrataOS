import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, Check, DatabaseBackup, FolderInput, Globe, HardDrive, Images, Rocket, Share2, ShieldCheck, Smartphone, Usb, Users } from "lucide-react";
import { lazy, Suspense, useState, type ReactNode } from "react";
import { api, errorDetail } from "../lib/api";
import { cx } from "../lib/format";
import { tr } from "../lib/i18n";
import { openAccountDialog, postIntent, revealElement } from "../lib/intent";
import type { Me } from "../lib/types";
import { AppLink } from "./AppLink";
import { Button, Progress, useUI } from "./ui";

const RemoteAssistant = lazy(() => import("../pages/system/RemoteAssistant").then((m) => ({ default: m.RemoteAssistant })));

// The getting-started list of a new NAS (api/h_start.go): nine steps, each
// ticked from the real state of the NAS, each a link to the right place.
// The last four (phone app, photo backup, USB copy, access from outside)
// can be skipped. The list hides itself once done; an administrator can
// also hide it before (after a question); a NAS set up before it existed
// never shows it.

export type StepId = "storage" | "share" | "user" | "backup" | "notifications" | "phoneApp" | "phoneBackup" | "usbCopy" | "remoteAccess";

export type StartList = { show: boolean; storage: boolean; share: boolean; user: boolean; backup: boolean; notifications: boolean; phoneApp: boolean; phoneBackup: boolean; usbCopy: boolean; remoteAccess: boolean; skipped: string[]; done: boolean };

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

/** What the button of a step does: a page (to, and a place on it), or a window. */
type Step = { id: StepId; icon: ReactNode; title: string; text: string; to?: string; hash?: string; dialog?: "devices" | "remote"; action?: string; optional?: boolean };

const STEPS: Step[] = [
  { id: "storage", icon: <HardDrive size={17} />, title: tr("Create the storage"), text: tr("Choose the disks that keep your files, with protection against a disk failure."), to: "/storage/volumes", action: tr("Create storage") },
  { id: "share", icon: <Share2 size={17} />, title: tr("Create a shared folder"), text: tr("A folder for photos, films or documents, open from your computers and phones."), to: "/shares", action: tr("Add a folder") },
  { id: "user", icon: <Users size={17} />, title: tr("Add the people at home"), text: tr("One account per person: their own password and their own files."), to: "/users", action: tr("Add a user") },
  { id: "backup", icon: <DatabaseBackup size={17} />, title: tr("Back up your files"), text: tr("A copy on a USB disk, another NAS or the cloud: the NAS alone does not protect against theft, fire or a mistake."), to: "/backup", action: tr("Set up a backup") },
  { id: "notifications", icon: <Bell size={17} />, title: tr("Be told when something goes wrong"), text: tr("An e-mail or a message on your phone when a disk fails or a backup stops."), to: "/system/settings", hash: "settings-email", action: tr("Set up alerts") },
  { id: "phoneApp", icon: <Smartphone size={17} />, title: tr("Install the app on your phone"), text: tr("The StrataOS app for Android: your files and the NAS alerts on your phone. Pair it by scanning a QR code."), dialog: "devices", action: tr("Show the QR code"), optional: true },
  { id: "phoneBackup", icon: <Images size={17} />, title: tr("Back up the photos of your phone"), text: tr("In the app, turn on Photo backup: every new photo and video is copied to the NAS, even if the phone is lost."), optional: true },
  { id: "usbCopy", icon: <Usb size={17} />, title: tr("Plug in a USB disk for a second copy"), text: tr("A backup on a USB disk that you can unplug and keep elsewhere: your files survive even if the NAS breaks."), to: "/backup", action: tr("Back up to a USB disk"), optional: true },
  { id: "remoteAccess", icon: <Globe size={17} />, title: tr("Reach the NAS from outside"), text: tr("Open your files away from home, safely, without changing the settings of your Internet box."), dialog: "remote", action: tr("Set it up"), optional: true },
];

/** A step is behind us: done, or skipped (the photo backup goes with the phone app). */
const skippedStep = (l: StartList, id: StepId) => (l.skipped ?? []).includes(id) || (id === "phoneBackup" && (l.skipped ?? []).includes("phoneApp"));
const settled = (l: StartList, id: StepId) => !!l[id] || skippedStep(l, id);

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

/** Skips an optional step (or takes it back). */
function useSkip() {
  const qc = useQueryClient();
  const { toast } = useUI();
  return async (id: StepId, skip: boolean) => {
    try {
      qc.setQueryData(["ui-start"], await api.put<StartList>("/api/ui/start", skip ? { skip: id } : { unskip: id }));
    } catch (e) {
      toast((e as Error).message, "error", errorDetail(e));
    }
  };
}

/** The card on top of the Overview (administrators). onStorage opens the guided storage dialog. */
export function GettingStartedCard({ onStorage }: { onStorage?: () => void }) {
  const q = useStartList(true);
  const hide = useHide();
  const skip = useSkip();
  const [remote, setRemote] = useState(false);
  const l = q.data;
  if (!l?.show) return null;
  const count = STEPS.filter((s) => settled(l, s.id)).length;
  const button = "btn inline-flex items-center rounded-[9px] border border-line bg-panel px-3 py-1.5 text-[12.5px] font-medium hover:border-accent/50";
  return (
    <section aria-label={tr("Getting started")} className="card mb-5 p-5" data-start-list>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Rocket size={20} className="shrink-0 text-accent" />
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{tr("Getting started")}</h2>
          <div className="text-muted text-[12.5px]">{tr("{0} of {1} steps done", count, STEPS.length)}</div>
        </div>
        <Button size="sm" variant="ghost" onClick={() => hide(false)}>{tr("Hide")}</Button>
      </div>
      <Progress value={(count / STEPS.length) * 100} className="mb-4" />
      <ol className="space-y-2">
        {STEPS.map((s, i) => {
          const ok = l[s.id];
          const skipped = !ok && skippedStep(l, s.id);
          const open = !ok && !skipped;
          return (
            <li key={s.id} data-step={s.id} className={cx("flex flex-wrap items-center gap-3 rounded-xl border px-4 py-3", open ? "border-line bg-panel-2" : "border-line bg-panel-2/40")}>
              <span className={cx("flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-[12.5px] font-semibold", ok ? "bg-ok/20 text-ok" : skipped ? "bg-panel text-muted" : "bg-accent-soft text-accent")} aria-hidden>{ok ? <Check size={15} strokeWidth={3} /> : i + 1}</span>
              {/* At least 12rem of text: on a phone the buttons go under it. */}
              <div className="min-w-[12rem] flex-1">
                <div className={cx("flex items-center gap-2 text-[13.5px] font-medium", !open && "text-muted")}>{s.icon}{s.title}{ok && <span className="sr-only">{tr("(done)")}</span>}{skipped && <span className="text-[12px] font-normal">{tr("(skipped)")}</span>}</div>
                {open && <div className="mt-0.5 text-muted text-[12.5px]">{s.text}</div>}
              </div>
              {open && <div className="ml-auto flex flex-wrap items-center gap-2">
                {s.optional && <Button size="sm" variant="ghost" onClick={() => skip(s.id, true)} title={tr("This step is not useful here: count it as done")}>{tr("Not for us")}</Button>}
                {s.id === "storage" && onStorage ? (
                  <Button size="sm" variant="primary" onClick={onStorage}>{s.action}</Button>
                ) : s.dialog ? (
                  <Button size="sm" onClick={() => (s.dialog === "remote" ? setRemote(true) : openAccountDialog("devices"))}>{s.action}</Button>
                ) : s.to && (
                  <span onClick={() => s.hash && revealElement(s.hash)}><AppLink to={s.to} className={button}>{s.action}</AppLink></span>
                )}
              </div>}
              {skipped && !(s.id === "phoneBackup" && skippedStep(l, "phoneApp") && !(l.skipped ?? []).includes("phoneBackup")) && (
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => skip(s.id, false)}>{tr("Undo")}</Button>
              )}
            </li>
          );
        })}
      </ol>
      {remote && <Suspense fallback={null}><RemoteAssistant open onClose={() => setRemote(false)} /></Suspense>}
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
          <span onClick={() => postIntent({ page: "help", anchor: "autre-nas" })}><AppLink to="/help#autre-nas" className={button}>{tr("Where are my apps?")}</AppLink></span>
          <AppLink to="/migration" className={button}>{tr("Open Migration")}</AppLink>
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
  return { done: l.done, count: STEPS.filter((s) => settled(l, s.id)).length, total: STEPS.length, steps: STEPS.filter((s) => !skippedStep(l, s.id) || l[s.id]).map((s) => ({ ...s, ok: l[s.id] })) };
}
