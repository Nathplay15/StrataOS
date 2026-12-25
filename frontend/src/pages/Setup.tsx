import { useEffect, useMemo, useState, type ReactNode } from "react";
import { ArrowLeft, ArrowRight, Bell, Check, CheckCircle2, FolderInput, FolderPlus, Globe, HardDrive, Loader2, Server, ShieldCheck, Sparkles } from "lucide-react";
import logo from "../logo.svg";
import { api } from "../lib/api";
import { timeZoneChoices } from "../lib/timezones";
import { cx } from "../lib/format";
import type { Disk, Job, Me, RaidArray, Settings, SetupState, Volume } from "../lib/types";
import { createPlanned, finishArray, freeDisks, plan, StorageChoice, Unfinished, unfinishedArrays, UsbDisks, usbDisks, waitJob, type Layout } from "./storage/StorageAssistant";
import { Button, Checkbox, ErrorBox, Field, Input, Notice, Select, Switch } from "../components/ui";
import { AuthScreen } from "./Auth";
import { lang, languages, setLang, tr } from "../lib/i18n";
import { shareNameOK } from "../lib/shares";
import { recommendedHttpsUrl } from "../lib/webAccess";
import { StyleChoice, type Style } from "../components/StyleChoice";
import { currentUIMode, defaultUIMode, setUIMode } from "../desktop/mode";
import { queueDesktopTour } from "../components/DesktopTour";

// The default shared folders of a new NAS, named in the interface's
// language ("Vidéos" in French). A translation the share name rule refuses
// ("Foto's") loses its apostrophe; English is the last resort.
const folderName = (en: string) => {
  const t = tr(en).replace(/['’]/g, "").trim();
  return shareNameOK(t) ? t : en;
};
const folders = [
  { id: "documents", name: () => folderName("Documents"), label: () => tr("Documents") },
  { id: "photos", name: () => folderName("Photos"), label: () => tr("Photos") },
  { id: "music", name: () => folderName("Music"), label: () => tr("Music") },
  { id: "videos", name: () => folderName("Videos"), label: () => tr("Videos") },
  { id: "backups", name: () => folderName("Backups"), label: () => tr("Backups (Time Machine)") },
];

/** Numbered step indicator: circles joined by a line, a tick on the steps
 *  behind; the labels under them from a tablet up, "Step n of m" on a phone. */
function Steps({ step, labels }: { step: number; labels: string[] }) {
  return (
    <div className="mb-7">
      <ol className="flex items-start" aria-label={tr("Setup steps")}>
        {labels.map((l, i) => (
          <li key={l} className="flex flex-1 flex-col items-center gap-1.5" aria-current={i === step ? "step" : undefined}>
            <div className="flex w-full items-center">
              <span className={cx("h-0.5 flex-1 rounded-full", i === 0 ? "invisible" : i <= step ? "bg-accent" : "bg-fg/15")} />
              <span className={cx("flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-[12px] font-semibold transition",
                i < step ? "bg-accent-fill text-white" : i === step ? "bg-accent-fill text-white ring-4 ring-accent/20" : "bg-field text-muted")}>
                {i < step ? <Check size={14} strokeWidth={3} /> : i + 1}
              </span>
              <span className={cx("h-0.5 flex-1 rounded-full", i === labels.length - 1 ? "invisible" : i < step ? "bg-accent" : "bg-fg/15")} />
            </div>
            <span className={cx("hidden px-1 text-center text-[11.5px] leading-tight sm:block", i === step ? "font-semibold text-fg" : "text-muted")}>{l}</span>
          </li>
        ))}
      </ol>
      <p className="mt-2 text-center text-[12px] text-muted sm:hidden">{tr("Step {0} of {1}: {2}", step + 1, labels.length, labels[step])}</p>
    </div>
  );
}

function Title({ icon, children, sub }: { icon: ReactNode; children: ReactNode; sub?: ReactNode }) {
  return (
    <div className="mb-5 flex items-start gap-3">
      <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[var(--radius-ctl)] bg-accent-soft text-accent" aria-hidden>{icon}</span>
      <div className="min-w-0">
        <h2 className="text-[18px] font-semibold leading-tight">{children}</h2>
        {sub && <p className="text-muted mt-1 text-[13px]">{sub}</p>}
      </div>
    </div>
  );
}

/** Saves where the wizard stands, so a reload or a closed tab comes back to it. */
const saveProgress = (p: Partial<SetupState>) => api.put<SetupState>("/api/setup/progress", p);

/** The first-run wizard. resume and account: the wizard left after the
 *  account was created, opened again at the step it reached. */
export function Setup({ hostname, onDone, resume, account }: { hostname: string; onDone: (m: Me) => void; resume?: SetupState; account?: Me }) {
  const [step, setStep] = useState(resume ? Math.min(Math.max(resume.step, 2), 5) : 0);
  const [me, setMe] = useState<Me | null>(account ?? null);
  const [err, setErr] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState("");
  const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || "Europe/Paris";
  const zones = useMemo(() => { try { return timeZoneChoices(Intl.supportedValuesOf("timeZone"), browserZone); } catch { return timeZoneChoices([], browserZone); } }, [browserZone]);
  const [f, setF] = useState({ username: "", fullName: "", email: "", password: "", confirm: "", hostname, timezone: browserZone });
  const [disks, setDisks] = useState<Disk[] | null>(null);
  const [usb, setUsb] = useState<Disk[]>([]);
  // Arrays whose volume was never made (an interrupted creation).
  const [unfinished, setUnfinished] = useState<RaidArray[]>([]);
  // A data volume exists (made here or elsewhere): the last step says "ready" only then.
  const [hasStorage, setHasStorage] = useState<boolean | null>(null);
  const [chosen, setChosen] = useState<string[]>([]);
  const [layout, setLayout] = useState<Layout>("protect");
  const [volumePath, setVolumePath] = useState<string | null>(resume?.volumePath || null);
  const [shares, setShares] = useState<string[]>(["documents", "photos", "music", "videos"]);
  const [svc, setSvc] = useState({ maintenance: true, webdav: false, sftp: false, ntfyUrl: "", telegramToken: "", telegramChatId: "" });
  const [done, setDone] = useState<string[]>([]);
  // Where the system lives: on its own disk (as installed), mirrored on a
  // second disk, or on the data disks. Mirroring and moving go through a
  // restart, so they are offered once the NAS is set up (System disk card).
  const [sysPlace, setSysPlace] = useState<"own" | "mirror" | "datadisks">("own");
  const [sysNow, setSysNow] = useState<{ placement?: string; mirrored?: boolean } | null>(null);
  // The style of the interface: desktop on a large screen, simple on a phone.
  const [style, setStyle] = useState<Style>(() => { const m = currentUIMode(); return m === "auto" ? defaultUIMode() : m; });
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const labels = [tr("Welcome"), tr("Administrator"), tr("Storage"), tr("Folders"), tr("Services"), tr("Completed")];
  // Opened over plain HTTP, the last step recommends the HTTPS address.
  // A recommendation only: HTTP on the local network stays available and
  // the choice stays the administrator's (Settings → Security).
  const httpsUrl = recommendedHttpsUrl(location.protocol, location.hostname);

  useEffect(() => {
    if (step === 2 && me && !disks) {
      api.get<{ layout: { placement?: string; mirrored?: boolean } }>("/api/system/disk").then((r) => setSysNow(r.layout)).catch(() => setSysNow(null));
      Promise.all([api.get<Disk[]>("/api/storage/disks"), api.get<RaidArray[]>("/api/storage/raid").catch(() => []), api.get<Volume[]>("/api/storage/volumes").catch(() => [])]).then(([d, raids, vols]) => {
        const free = freeDisks(d);
        setDisks(free);
        setUsb(usbDisks(d));
        setUnfinished(unfinishedArrays(raids, vols));
        setChosen(free.map((x) => x.path));
        if (free.length === 0) setLayout("later");
      }).catch(setErr);
    }
  }, [step, me, disks]);

  // The storage job of an earlier visit (tab closed, page reloaded): followed
  // again; when it finished meanwhile the server already moved the wizard on.
  useEffect(() => {
    const id = resume?.storageJob;
    if (!id || step !== 2) return;
    run(async () => {
      setProgress(tr("Creating the storage…"));
      try {
        await waitJob({ id } as Job, setProgress);
      } catch (e) {
        // Failed, or lost with a restart of the NAS: start again from the disks.
        await saveProgress({ storageJob: "" }).catch(() => undefined);
        setDisks(null);
        throw e;
      }
      const m = await api.get<Me>("/api/me");
      const mp = m.setup?.volumePath || "/srv/strata/volume1";
      setVolumePath(mp);
      await saveProgress({ step: 3, volumePath: mp });
      setStep(3);
    });
  }, []);

  useEffect(() => {
    if (step !== 5) return;
    if (volumePath) setHasStorage(true);
    else api.get<Volume[]>("/api/storage/volumes").then((v) => setHasStorage(v.length > 0), () => setHasStorage(false));
  }, [step, volumePath]);

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setErr(null);
    try {
      await fn();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
      setProgress("");
    }
  };

  const createAdmin = () => run(async () => {
    if (f.password !== f.confirm) throw new Error(tr("Passwords do not match"));
    const m = await api.post<Me>("/api/setup", { username: f.username.toLowerCase(), fullName: f.fullName, password: f.password, hostname: f.hostname, timezone: f.timezone });
    if (f.email) {
      const s = await api.get<Settings>("/api/settings");
      await api.put("/api/settings", { ...s, notifyEmail: f.email });
    }
    setMe(m);
    setStep(2);
  });

  // "Set up later": the NAS opens; the Overview offers to finish while
  // there is no data volume.
  const postpone = () => run(async () => {
    const x = await saveProgress({ postponed: true });
    if (me) onDone({ ...me, setup: x });
  });

  const selected = (disks ?? []).filter((d) => chosen.includes(d.path));
  const p = plan(selected, layout);

  const createStorage = () => run(async () => {
    if (!p) {
      await saveProgress({ step: 3, volumePath: "" });
      setStep(3);
      return;
    }
    const mp = await createPlanned(p, selected.map((d) => d.path), "volume1", setProgress, true);
    setVolumePath(mp);
    setDone((d) => [...d, p.label]);
    await saveProgress({ step: 3, volumePath: mp });
    setStep(3);
  });

  const finish = (a: RaidArray) => run(async () => {
    const mp = await finishArray(a, setProgress);
    setVolumePath(mp);
    await saveProgress({ step: 3, volumePath: mp });
    setStep(3);
  });

  const createShares = () => run(async () => {
    if (volumePath && me) {
      const names = shares.map((id) => folders.find((fo) => fo.id === id)!.name());
      for (const id of shares) {
        const name = folders.find((fo) => fo.id === id)!.name();
        setProgress(tr("Folder {0}…", name));
        await api.post("/api/shares", { name, path: `${volumePath}/${name}`, description: "", smb: true, nfs: false, guest: false, browseable: true, recycleBin: true, timeMachine: id === "backups", permissions: { [me.username]: "rw" }, nfsClients: "", nfsOptions: "" });
      }
      if (shares.length) setDone((d) => [...d, tr("Shared folders: {0}", names.join(", "))]);
    }
    await saveProgress({ step: 4 });
    setStep(4);
  });

  const applyServices = () => run(async () => {
    if (svc.maintenance) {
      setProgress(tr("Maintenance plan…"));
      await api.post("/api/schedules/defaults").catch(() => undefined);
      setDone((d) => [...d, tr("Maintenance plan: RAID checks, SMART tests, snapshots")]);
    }
    if (svc.webdav || svc.sftp) {
      await api.put("/api/fileservices", { webdav: svc.webdav, sftp: svc.sftp, ftp: false, ftpRequireTls: true });
      setDone((d) => [...d, [svc.webdav && "WebDAV", svc.sftp && "SFTP"].filter(Boolean).join(" + ")]);
    }
    if (svc.ntfyUrl || (svc.telegramToken && svc.telegramChatId)) {
      const s = await api.get<Settings>("/api/settings");
      await api.put("/api/settings", { ...s, ntfyUrl: svc.ntfyUrl, telegramToken: svc.telegramToken, telegramChatId: svc.telegramChatId });
      setDone((d) => [...d, tr("Notifications: {0}", [svc.ntfyUrl && tr("push"), svc.telegramToken && "Telegram"].filter(Boolean).join(", "))]);
    }
    await saveProgress({ step: 5, done: true });
    setStep(5);
  });

  const nav = (back: boolean, next: ReactNode) => (
    <div className="mt-7 flex flex-wrap items-center gap-2 border-t border-line pt-5">
      {back && <Button type="button" icon={<ArrowLeft size={15} />} disabled={busy} onClick={() => setStep(step - 1)}>{tr("Back")}</Button>}
      {me && step >= 2 && step <= 4 && <Button type="button" variant="ghost" disabled={busy} onClick={postpone}>{tr("Set up later")}</Button>}
      <div className="flex-1" />
      {next}
    </div>
  );

  return (
    <AuthScreen wide top={
      <div className="mb-6 flex items-center justify-center gap-2.5">
        <img src={logo} alt="" className="h-8 w-8" />
        <span className="text-[17px] font-semibold tracking-tight">Strata<span className="text-accent">OS</span></span>
      </div>
    }>
          <Steps step={step} labels={labels} />

          {step === 0 && (
            <>
              <Title icon={<Globe size={18} />} sub={tr("It only takes a few minutes: we will create your account and set up the disks and shared folders.")}>{tr("Welcome to StrataOS")}</Title>
              <div className="space-y-4">
                {/* A group, not a <label>: inside a label the first button would be named after all of them. */}
                <div role="group" aria-labelledby="setup-language">
                  <span id="setup-language" className="mb-1.5 block text-[12.5px] font-medium text-muted">{tr("Language")}</span>
                  <div className="flex flex-wrap gap-2">
                    {languages.map((l) => <Button key={l.id} type="button" size="sm" aria-pressed={l.id === lang} variant={l.id === lang ? "primary" : "secondary"} onClick={() => l.id !== lang && setLang(l.id)}>{l.name}</Button>)}
                  </div>
                </div>
                <div className="flex items-start gap-2 rounded-xl bg-panel-2 px-4 py-3 text-[12.5px]"><FolderInput size={16} className="mt-0.5 shrink-0 text-accent" /><span><b>{tr("Coming from Synology, QNAP, UGREEN or TerraMaster?")}</b> {tr("Copy the files of your old NAS (SMB, NFS or rsync) into a shared folder here, at your pace. Nothing is deleted on the old NAS unless you ask for it.")}</span></div>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label={tr("NAS name")} hint={tr("Visible on the network (SMB, mDNS)")}><Input value={f.hostname} onChange={set("hostname")} /></Field>
                  <Field label={tr("Time zone")}>
                    <Select value={f.timezone} onChange={set("timezone")}>{zones.map((z) => <option key={z}>{z}</option>)}</Select>
                  </Field>
                </div>
              </div>
              {nav(false, <Button variant="primary" icon={<ArrowRight size={15} />} disabled={!f.hostname} onClick={() => setStep(1)}>{tr("Continue")}</Button>)}
            </>
          )}

          {step === 1 && (
            <>
              <Title icon={<ShieldCheck size={18} />} sub={tr("This account administers the NAS. Its password is also used for SMB and SSH.")}>{tr("Administrator account")}</Title>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={tr("Username")} hint={tr("Lowercase letters, digits, - and _")}><Input autoFocus value={f.username} onChange={set("username")} /></Field>
                <Field label={tr("Full name")}><Input value={f.fullName} onChange={set("fullName")} /></Field>
                <Field label={tr("Password")} hint={tr("8 characters minimum")}><Input type="password" autoComplete="new-password" value={f.password} onChange={set("password")} /></Field>
                <Field label={tr("Confirmation")}><Input type="password" autoComplete="new-password" value={f.confirm} onChange={set("confirm")} /></Field>
                <Field label={tr("Email for alerts (optional)")} className="sm:col-span-2"><Input type="email" value={f.email} onChange={set("email")} /></Field>
              </div>
              <ErrorBox error={err} />
              {nav(true, <Button variant="primary" icon={<ArrowRight size={15} />} loading={busy} disabled={!f.username || f.password.length < 8} onClick={createAdmin}>{tr("Create account")}</Button>)}
            </>
          )}

          {step === 2 && (
            <>
              <Title icon={<HardDrive size={18} />} sub={tr("The selected disks will be completely erased. The system disk is never offered.")}>{tr("Storage")}</Title>
              {unfinished.map((a) => <div key={a.name} className="mb-3"><Unfinished a={a} busy={busy} onFinish={() => finish(a)} /></div>)}
              {!disks ? <div className="text-muted flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{tr("Detecting disks…")}</div> : disks.length === 0 ? (
                !unfinished.length && <Notice>{tr("No free disk detected. You can create your volumes later in Storage Manager.")}</Notice>
              ) : (
                <StorageChoice disks={disks} chosen={chosen} setChosen={setChosen} layout={layout} setLayout={setLayout} allowLater />
              )}
              {usb.length > 0 && <div className="mt-3"><UsbDisks disks={usb} /></div>}
              {sysNow && (
                <div className="mt-5 border-t border-line pt-4">
                  <div className="mb-1 flex items-center gap-2 text-[13.5px] font-medium"><Server size={16} className="text-muted" />{tr("Where StrataOS lives")}</div>
                  {sysNow.mirrored ? (
                    <p className="text-muted text-[12.5px]">{sysNow.placement === "datadisks" ? tr("StrataOS is installed on the data disks, mirrored: their data partitions are listed above.") : tr("StrataOS is mirrored on two disks of its own.")}</p>
                  ) : (
                    <>
                      <p className="text-muted mb-2 text-[12.5px]">{tr("StrataOS is on a disk of its own, without redundancy. You can change this now or later in Storage → Disks → System disk (the NAS restarts once):")}</p>
                      <div className="grid gap-2 sm:grid-cols-3">
                        {([["own", tr("Its own disk"), tr("As installed")], ["mirror", tr("Mirrored"), tr("RAID 1 on a second disk")], ["datadisks", tr("On the data disks"), tr("A copy on each data disk")]] as ["own" | "mirror" | "datadisks", string, string][]).map(([id, l, sub]) => (
                          <button key={id} type="button" onClick={() => setSysPlace(id)} className={cx("rounded-xl border px-3 py-2.5 text-left transition", sysPlace === id ? "border-accent bg-accent-soft" : "border-line bg-panel-2 hover:border-accent/40")}>
                            <div className="text-[13px] font-medium">{l}</div><div className="text-muted text-[11.5px]">{sub}</div>
                          </button>
                        ))}
                      </div>
                      {sysPlace === "mirror" && <p className="text-muted mt-2 text-[12px]">{tr("Leave the second disk out of the volume above: it is chosen at the end of the setup.")}</p>}
                      {sysPlace === "datadisks" && <p className="text-muted mt-2 text-[12px]">{tr("Choose “Later” above: the data disks are partitioned when the system moves onto them, then the volume is created on their data partitions.")}</p>}
                    </>
                  )}
                </div>
              )}
              {progress && <div className="text-muted mt-4 flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{progress}</div>}
              <ErrorBox error={err} />
              {nav(false, <Button variant="primary" icon={p ? <Sparkles size={15} /> : <ArrowRight size={15} />} loading={busy} disabled={!disks || (layout !== "later" && selected.length === 0)} onClick={createStorage}>{p ? tr("Erase and create volume") : tr("Continue")}</Button>)}
            </>
          )}

          {step === 3 && (
            <>
              <Title icon={<FolderPlus size={18} />} sub={volumePath ? tr("Created on the new volume, accessible over SMB (Windows, macOS) with the network recycle bin.") : tr("No volume was created: shared folders can be added later.")}>{tr("Shared folders")}</Title>
              {volumePath && (
                <div className="grid gap-2 sm:grid-cols-2">
                  {folders.map((fo) => <Checkbox key={fo.id} checked={shares.includes(fo.id)} onChange={(v) => setShares(v ? [...shares, fo.id] : shares.filter((x) => x !== fo.id))} label={fo.label()} />)}
                </div>
              )}
              {progress && <div className="text-muted mt-4 flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{progress}</div>}
              <ErrorBox error={err} />
              {nav(false, <Button variant="primary" icon={<ArrowRight size={15} />} loading={busy} onClick={createShares}>{tr("Continue")}</Button>)}
            </>
          )}

          {step === 4 && (
            <>
              <Title icon={<Bell size={18} />} sub={tr("Everything can be changed later in Control Panel.")}>{tr("Services and alerts")}</Title>
              <div className="space-y-4">
                <div className="flex items-start gap-2 rounded-xl bg-panel-2 px-4 py-3 text-[12.5px]"><ShieldCheck size={16} className="mt-0.5 shrink-0 text-ok" /><span>{tr("Already on: updates installed automatically at night (StrataOS, security fixes and the system, after a restore point), and addresses that keep guessing passwords blocked for an hour (never your local network).")}</span></div>
                <Switch checked={svc.maintenance} onChange={(v) => setSvc({ ...svc, maintenance: v })} label={tr("Recommended maintenance plan")} hint={tr("Monthly array and volume checks, SMART tests, daily snapshots")} />
                <Switch checked={svc.webdav} onChange={(v) => setSvc({ ...svc, webdav: v })} label={tr("WebDAV")} hint={tr("Network drive over HTTPS, handy from outside your network or on a phone")} />
                <Switch checked={svc.sftp} onChange={(v) => setSvc({ ...svc, sftp: v })} label="SFTP" hint={tr("Encrypted transfers with FileZilla, WinSCP, Cyberduck")} />
                <div className="space-y-3 rounded-xl border border-line p-4">
                  <div className="text-[13px] font-medium">{tr("Phone notifications (optional)")}</div>
                  <Field label={tr("Push notifications (ntfy)")} hint={tr("Install the ntfy app and subscribe to this topic")}>
                    <div className="flex gap-2">
                      <Input className="mono" value={svc.ntfyUrl} onChange={(e) => setSvc({ ...svc, ntfyUrl: e.target.value })} placeholder="https://ntfy.sh/…" />
                      <Button type="button" onClick={() => setSvc({ ...svc, ntfyUrl: `https://ntfy.sh/strata-${Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(36).padStart(2, "0")).join("").slice(0, 20)}` })}>{tr("Generate")}</Button>
                    </div>
                  </Field>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={tr("Telegram bot token")}><Input type="password" autoComplete="off" value={svc.telegramToken} onChange={(e) => setSvc({ ...svc, telegramToken: e.target.value })} /></Field>
                    <Field label={tr("Chat ID")} hint={tr("Can be found later in Settings")}><Input className="mono" value={svc.telegramChatId} onChange={(e) => setSvc({ ...svc, telegramChatId: e.target.value })} /></Field>
                  </div>
                </div>
              </div>
              {progress && <div className="text-muted mt-4 flex items-center gap-2 text-[13px]"><Loader2 size={15} className="animate-spin" />{progress}</div>}
              <ErrorBox error={err} />
              {nav(false, <Button variant="primary" icon={<ArrowRight size={15} />} loading={busy} onClick={applyServices}>{tr("Apply")}</Button>)}
            </>
          )}

          {step === 5 && me && (
            <>
              {hasStorage === false ? (
                <>
                  <Title icon={<HardDrive size={18} />} sub={tr("No storage yet: your files have nowhere to go. Create it now.")}>{tr("Almost done")}</Title>
                  <div className="mb-4"><Button variant="primary" icon={<HardDrive size={15} />} onClick={() => { setDisks(null); setStep(2); }}>{tr("Create the storage")}</Button></div>
                </>
              ) : <Title icon={<CheckCircle2 size={18} />} sub={tr("Your NAS is ready.")}>{tr("All done!")}</Title>}
              <ul className="space-y-2 text-[13px]">
                <li className="flex items-center gap-2"><Check size={15} className="text-ok" />{tr("Administrator account {0}", me.username)}</li>
                <li className="flex items-center gap-2"><Check size={15} className="text-ok" />{tr("Automatic updates and address blocking")}</li>
                {done.map((d) => <li key={d} className="flex items-center gap-2"><Check size={15} className="text-ok" />{d}</li>)}
              </ul>
              <div className="mt-5 border-t border-line pt-4">
                <div className="mb-1 text-[14px] font-semibold">{tr("Choose your style")}</div>
                <p className="mb-3 text-muted text-[12.5px]">{tr("Both show the same things. You can change it later in Appearance (your account menu); it follows your account on every browser.")}</p>
                <StyleChoice value={style} onChange={setStyle} />
              </div>
              <div className="mt-4"><Notice>{tr("Coming from Synology, QNAP, UGREEN or TerraMaster?")} {tr("Copy the files of your old NAS (SMB, NFS or rsync) into a shared folder here, at your pace. Nothing is deleted on the old NAS unless you ask for it.")}</Notice></div>
              <div className="mt-4"><Notice>{tr("From a Windows PC, open \\\\{0} in File Explorer; on a Mac, Finder → Go → smb://{0}.", f.hostname)}</Notice></div>
              {httpsUrl && <div className="mt-4"><Notice>{tr("Recommended: open StrataOS over HTTPS, so your password and session stay encrypted on the network:")} <a className="mono font-medium text-accent underline" href={httpsUrl}>{httpsUrl}</a><span className="mt-1 block">{tr("The browser may warn about the self-signed certificate the first time: that is expected on your own network. Plain HTTP stays available on your local network — the choice is yours, in Settings → Security.")}</span></Notice></div>}
              {sysPlace !== "own" && <div className="mt-3"><Notice>{sysPlace === "mirror" ? tr("Next: mirror the system onto a second disk. The System disk page opens with the disks it can use.") : tr("Next: move the system onto the data disks. The System disk page opens with the disks it can use.")}</Notice></div>}
              {nav(false, <Button variant="primary" icon={<ArrowRight size={15} />} onClick={() => {
                setUIMode(style);
                // The desktop opens with its short tour, once (DesktopTour).
                if (style === "desktop") queueDesktopTour();
                if (sysPlace !== "own") {
                  try { sessionStorage.setItem("strata-sysdisk-wizard", sysPlace); } catch { /* private mode */ }
                  window.history.replaceState(null, "", "/storage/disks");
                }
                onDone({ ...me, setup: undefined });
              }}>{tr("Open StrataOS")}</Button>)}
            </>
          )}
    </AuthScreen>
  );
}
