import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArchiveRestore, Building2, ChevronRight, Cloud, Copy, Download, Edit3, ExternalLink, History, Mail, Play, Plus, RotateCcw, Trash2, Upload, UserRound } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { ScheduleRun } from "../../lib/types";
import { ago, bytes, cx, dateTime } from "../../lib/format";
import { Badge, Button, Card, Checkbox, ErrorBox, Field, IconButton, Input, Modal, Notice, Select, Spinner, Switch, TechnicalDetails, useUI } from "../../components/ui";
import { SetupSteps } from "../../components/SetupGuide";
import { FolderPicker } from "../../components/FolderPicker";
import { RestoreWizard } from "../../components/RestoreWizard";
import { RunIcon, runTone, StopJobButton } from "../../components/StopJob";
import { tr, srv } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import type { SourceFolder } from "../../lib/shares";
import { ScheduleEditor, describeCron, fromCron, toCron, type Plan } from "./Schedules";
import { HistoryModal, runText } from "../backup/shared";
import { useDatastores } from "./Datastores";
import { dataLabel, defaultName, googleApis, kindOf, type Kind, type SaaSData } from "./saasBackup";

type SaaSUser = { id: string; email: string; name?: string };
export type SaaSAccount = {
  id: string; name: string; provider: "microsoft" | "google"; mode: "user" | "org";
  clientId?: string; tenantId?: string; admin?: string; serviceEmail?: string;
  email?: string; users: SaaSUser[]; allUsers?: boolean; data: SaaSData[];
  folder: string; datastore?: string; keepDays?: number; writeBack?: boolean;
  cron: string; enabled: boolean; history: ScheduleRun[]; lastOk?: string; reconnect?: boolean;
  nextRun?: string | null; running: boolean; jobId?: string; versions: number;
};
type Scopes = { microsoftUser: string[]; microsoftOrg: string[]; googleUser: string[]; googleOrg: string[]; redirect: string };
type ConnectAnswer = { flow: string; status: "device" | "browser" | "done"; userCode?: string; verificationUri?: string; interval?: number; authUrl?: string; users?: SaaSUser[] };
type Entry = { path: string; name: string; dir: boolean; size: number; mtime: string };
type Point = { id: string; time: string; label?: string };

const allData: SaaSData[] = ["mail", "contacts", "calendars", "files"];

/** A fixed text the owner copies (permissions, addresses). */
function CopyText({ text }: { text: string }) {
  const { toast } = useUI();
  return (
    <span className="inline-flex items-center gap-1 rounded bg-panel-2 px-1.5 py-0.5 mono text-[12px]">
      {text}
      <button type="button" className="text-muted hover:text-accent" title={tr("Copy")} aria-label={tr("Copy")} onClick={() => { void navigator.clipboard?.writeText(text); toast(tr("Copied")); }}><Copy size={12} /></button>
    </span>
  );
}

function List({ items }: { items: string[] }) {
  return <span className="mt-1 flex flex-wrap gap-1">{items.map((s) => <CopyText key={s} text={s} />)}</span>;
}

/** How to register the app at the provider, step by step. */
function Guide({ kind, scopes, data }: { kind: Kind; scopes?: Scopes; data: SaaSData[] }) {
  // The address in a translated sentence becomes a link.
  const linked = (text: string, host: string) => {
    const [a, ...b] = text.split(host);
    return <>{a}<a className="text-accent underline" href={`https://${host}`} target="_blank" rel="noreferrer">{host}<ExternalLink size={11} className="ml-0.5 inline" /></a>{b.join(host)}</>;
  };
  const steps: ReactNode[] = [];
  switch (kind) {
    case "ms-user":
      steps.push(
        <span>{linked(tr("Sign in at {0} with any Microsoft account, then open App registrations → New registration.", "entra.microsoft.com"), "entra.microsoft.com")} {tr("With a personal account, Microsoft may first ask you to create a free Azure account: it gives you the place where the app lives. Registering an app costs nothing.")}</span>,
        <span>{tr("Name it “StrataOS backup”. Supported account types: “Accounts in any organizational directory and personal Microsoft accounts”. No redirect address. Register.")}</span>,
        <span>{tr("In Authentication, set “Allow public client flows” to Yes, and save.")}</span>,
        <span>{tr("In API permissions → Add a permission → Microsoft Graph → Delegated permissions, add:")}<List items={scopes?.microsoftUser.filter((s) => s !== "offline_access" && s !== "User.Read") ?? []} /></span>,
        <span>{tr("On the Overview page, copy the “Application (client) ID” and paste it below.")}</span>,
      );
      break;
    case "ms-org":
      steps.push(
        <span>{linked(tr("As an administrator of the organisation, at {0} → App registrations → New registration: name it “StrataOS backup”, for “Accounts in this organizational directory only”.", "entra.microsoft.com"), "entra.microsoft.com")}</span>,
        <span>{tr("In API permissions → Add a permission → Microsoft Graph → Application permissions, add the following, then click “Grant admin consent”:")}<List items={scopes?.microsoftOrg ?? []} /></span>,
        <span>{tr("In Certificates & secrets → New client secret: copy its Value (it is shown only once). Note its end date: the backup stops when it expires.")}</span>,
        <span>{tr("On the Overview page, copy the “Application (client) ID” and the “Directory (tenant) ID”.")}</span>,
      );
      break;
    case "g-user":
      steps.push(
        <span>{linked(tr("Open {0} and create a project (for example “StrataOS backup”).", "console.cloud.google.com"), "console.cloud.google.com")}</span>,
        <span>{tr("In APIs & Services → Library, turn on:")}<List items={googleApis(data, false)} /></span>,
        <span>{tr("In Google Auth Platform (OAuth consent screen): choose External (Internal with Google Workspace), add yourself as a test user, then publish the app (“In production”): otherwise Google withdraws the access after 7 days. Google will say the app is not verified: that is normal for your own app.")}</span>,
        <span>{tr("In Clients → Create client, choose the type “Desktop app”. Copy its client ID and its client secret below.")}</span>,
      );
      break;
    case "g-org":
      steps.push(
        <span>{linked(tr("Open {0} with an administrator account, create a project and turn on these APIs:", "console.cloud.google.com"), "console.cloud.google.com")}<List items={googleApis(data, true)} /></span>,
        <span>{tr("In IAM & Admin → Service accounts, create a service account, then Keys → Add key → JSON: a file is downloaded. Keep it safe: it opens every mailbox of the domain.")}</span>,
        <span>{linked(tr("In {0} → Security → Access and data control → API controls → Domain-wide delegation → Add new: the client ID of the service account, with these scopes:", "admin.google.com"), "admin.google.com")}<List items={[(scopes?.googleOrg ?? []).join(",")]} /></span>,
        <span>{tr("Paste the content of the JSON file below, with the address of an administrator of the domain.")}</span>,
      );
      break;
  }
  return <SetupSteps steps={steps} />;
}

type Settings = { name: string; folder: string; datastore: string; keepDays: number; cron: string; enabled: boolean; users: SaaSUser[]; allUsers: boolean };

/** Where the copy goes, how versions are kept, when it runs. */
function SettingsFields({ s, set, mode, users, volumes }: { s: Settings; set: (s: Settings) => void; mode: "user" | "org"; users?: SaaSUser[]; volumes: SourceFolder[] }) {
  const stores = useDatastores();
  const simple = simpleMode(useUILevel());
  const [plan, setPlan] = useState<Plan>(fromCron(s.cron || "0 2 * * *"));
  const [auto, setAuto] = useState(s.cron !== "");
  useEffect(() => { set({ ...s, cron: auto ? toCron(plan) : "" }); }, [plan, auto]); // eslint-disable-line react-hooks/exhaustive-deps
  const toggleUser = (u: SaaSUser, on: boolean) => set({ ...s, users: on ? [...s.users, u] : s.users.filter((x) => x.id !== u.id) });
  return (
    <div className="space-y-4">
      <Field label={tr("Name")}><Input value={s.name} onChange={(e) => set({ ...s, name: e.target.value })} /></Field>
      {mode === "org" && (
        <div>
          <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Users to back up")}</div>
          <Switch checked={s.allUsers} onChange={(v) => set({ ...s, allUsers: v })} label={tr("Every user, new ones too")} />
          {!s.allUsers && (
            <div className="mt-2 grid max-h-56 gap-1.5 overflow-y-auto sm:grid-cols-2">
              {(users ?? s.users).map((u) => <Checkbox key={u.id} checked={s.users.some((x) => x.id === u.id)} onChange={(v) => toggleUser(u, v)} label={u.name ? `${u.name} (${u.email})` : u.email} />)}
            </div>
          )}
        </div>
      )}
      <Field label={tr("Folder of the copy")} hint={tr("Mail, contacts, calendars and files are kept there as ordinary files (.eml, .vcf, .ics), one folder per account.")}>
        <FolderPicker value={s.folder} onChange={(v) => set({ ...s, folder: v })} suffix="Cloud accounts" quick={volumes} label={tr("Folder of the copy")} />
      </Field>
      {(!simple || !!stores.data?.length) && (
        <Field label={tr("Versions")} hint={s.datastore ? tr("After each run, a snapshot goes into the datastore: only what changed takes space, and earlier days can be restored.") : tr("Mail and files replaced or deleted in the account are kept in the .versions folder of the copy for the number of days below.")}>
          <Select value={s.datastore} onChange={(e) => set({ ...s, datastore: e.target.value })}>
            <option value="">{tr("In the folder of the copy")}</option>
            {stores.data?.map((d) => <option key={d.id} value={d.id}>{tr("Datastore {0} (deduplicated)", d.name)}</option>)}
          </Select>
        </Field>
      )}
      <Field label={tr("Keep versions for (days)")}><Input type="number" min={1} max={3650} className="!w-32" value={s.keepDays || ""} placeholder="30" onChange={(e) => set({ ...s, keepDays: +e.target.value || 0 })} /></Field>
      <Switch checked={auto} onChange={setAuto} label={tr("Run automatically")} hint={auto ? describeCron(toCron(plan)) : tr("Otherwise, only on demand")} />
      {auto && <ScheduleEditor plan={plan} onChange={setPlan} />}
      <Switch checked={s.enabled} onChange={(v) => set({ ...s, enabled: v })} label={tr("Enabled")} />
    </div>
  );
}

/** Connect an account (new, or again for an existing backup). */
function ConnectWizard({ again, volumes, onClose }: { again?: SaaSAccount; volumes: SourceFolder[]; onClose: () => void }) {
  const simple = simpleMode(useUILevel());
  const [kind, setKind] = useState<Kind | null>(again ? kindOf(again) : null);
  const [data, setData] = useState<SaaSData[]>(again?.data ?? ["mail", "contacts", "calendars", "files"]);
  const [writeBack, setWriteBack] = useState(!!again?.writeBack);
  const [f, setF] = useState({ clientId: again?.clientId ?? "", tenantId: again?.tenantId && again.tenantId !== "common" ? again.tenantId : "", clientSecret: "", serviceKey: "", admin: again?.admin ?? "" });
  const [ans, setAns] = useState<ConnectAnswer | null>(null);
  const [email, setEmail] = useState("");
  const [missing, setMissing] = useState<string[]>([]);
  const [back, setBack] = useState("");
  const [settings, setSettings] = useState<Settings>({ name: "", folder: volumes[0] ? `${volumes[0].path}/Cloud accounts` : "", datastore: "", keepDays: 30, cron: "0 2 * * *", enabled: true, users: [], allUsers: true });
  const scopes = useQuery({ queryKey: ["saas-scopes", data.join(","), writeBack], queryFn: () => api.get<Scopes>(`/api/saas/scopes${q({ data: data.join(","), writeBack: writeBack ? "1" : "" })}`) });
  const provider = kind?.startsWith("ms") ? "microsoft" : "google";
  const mode = kind?.endsWith("org") ? "org" : "user";
  const done = ans?.status === "done" && (mode === "org" || !!email);

  const start = useAction(() => api.post<ConnectAnswer>("/api/saas/connect", { provider, mode, ...f, tenantId: f.tenantId || (mode === "user" ? "common" : ""), data, writeBack }), {
    onDone: (r) => { setAns(r); if (r.status === "done") setSettings((s) => ({ ...s, name: s.name || defaultName(kind!, "", f.admin), users: [] })); },
  });
  // Microsoft: wait for the approval of the code.
  useEffect(() => {
    if (ans?.status !== "device" || email) return;
    const t = setInterval(async () => {
      try {
        const r = await api.post<{ status: string; email?: string }>(`/api/saas/connect/${ans.flow}/poll`);
        if (r.status === "done" && r.email) { setEmail(r.email); setSettings((s) => ({ ...s, name: s.name || r.email! })); }
      } catch { /* shown by the next attempt or the expiry */ }
    }, Math.max(ans.interval ?? 5, 3) * 1000);
    return () => clearInterval(t);
  }, [ans, email]);
  const code = useAction(() => api.post<{ status: string; email: string; missing: string[] }>(`/api/saas/connect/${ans!.flow}/code`, { url: back }), {
    onDone: (r) => { setEmail(r.email); setMissing(r.missing ?? []); setSettings((s) => ({ ...s, name: s.name || r.email })); },
  });
  const save = useAction(() => again ? api.post(`/api/saas/${again.id}/reconnect`, { flow: ans!.flow }) : api.post("/api/saas", { flow: ans!.flow, ...settings }), {
    success: again ? tr("Account connected again") : tr("Account backup created"), onDone: onClose,
  });

  const choices: { k: Kind; icon: ReactNode; title: string; text: string }[] = [
    { k: "ms-user", icon: <UserRound size={18} />, title: tr("A Microsoft account"), text: tr("Outlook.com, Hotmail, or one Microsoft 365 account (work or school)") },
    { k: "g-user", icon: <UserRound size={18} />, title: tr("A Google account"), text: tr("Gmail, or one Google Workspace account") },
    { k: "ms-org", icon: <Building2 size={18} />, title: tr("A Microsoft 365 organisation"), text: tr("Every user of a company's tenant (administrator)") },
    { k: "g-org", icon: <Building2 size={18} />, title: tr("A Google Workspace organisation"), text: tr("Every user of a company's domain (administrator)") },
  ];
  const canStart = kind && data.length > 0 && (kind === "g-org" ? f.serviceKey.trim() && f.admin.includes("@") : f.clientId.trim() && (kind === "ms-user" || f.clientSecret.trim()) && (kind !== "ms-org" || f.tenantId.trim()));

  const footer = done
    ? <><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} disabled={!again && (!settings.name || !settings.folder || (mode === "org" && !settings.allUsers && !settings.users.length))} onClick={() => save.mutate()}>{again ? tr("Save") : tr("Create")}</Button></>
    : ans ? <><Button onClick={() => { setAns(null); setEmail(""); }}>{tr("Back")}</Button></>
      : <><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={start.isPending} disabled={!canStart} onClick={() => start.mutate()}>{mode === "org" ? tr("Check and continue") : tr("Sign in")}</Button></>;

  return (
    <Modal open onClose={onClose} wide title={again ? tr("Connect “{0}” again", again.name) : tr("Back up an online account")} footer={footer}>
      <div className="space-y-5">
        {!ans && (<>
          {!again && (
            <div className="grid gap-2 sm:grid-cols-2">
              {choices.map((c) => (
                <button key={c.k} type="button" onClick={() => setKind(c.k)} className={cx("flex items-start gap-3 rounded-xl border p-3 text-left", kind === c.k ? "border-accent bg-accent-soft" : "border-line hover:bg-panel-2")}>
                  <span className="mt-0.5 text-accent">{c.icon}</span>
                  <span><span className="block text-[13px] font-medium">{c.title}</span><span className="block text-muted text-[12px]">{c.text}</span></span>
                </button>
              ))}
            </div>
          )}
          {kind && (<>
            <div>
              <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("What to back up")}</div>
              <div className="flex flex-wrap gap-4">{allData.map((d) => <Checkbox key={d} checked={data.includes(d)} onChange={(v) => setData(v ? allData.filter((x) => x === d || data.includes(x)) : data.filter((x) => x !== d))} label={dataLabel(d, provider)} />)}</div>
            </div>
            <Switch checked={writeBack} onChange={setWriteBack} label={tr("Allow putting files back into the account")} hint={writeBack ? (provider === "google" && data.includes("mail") ? tr("Adds a permission to write: restored files go into a new “Restored by StrataOS” folder of the drive, and messages back into the Gmail inbox.") : tr("Adds a permission to write: restored files go into a new “Restored by StrataOS” folder of the drive.")) : tr("Read-only: nothing in the account can be changed by the NAS. Restores are downloads.")} />
            <div className="rounded-xl border border-line bg-panel-2/50 p-4">
              <div className="mb-2 text-[13px] font-medium">{tr("First, register a free app with your account")}</div>
              <p className="mb-3 text-muted text-[12.5px]">{tr("StrataOS has no app of its own at Microsoft or Google: you register one for yourself, once, so that only your NAS can read your data. It takes about ten minutes.")}</p>
              <Guide kind={kind} scopes={scopes.data} data={data} />
            </div>
            {kind === "g-org" ? (<>
              <Field label={tr("Key file of the service account (JSON)")}><textarea className="input mono min-h-24 w-full text-[12px]" value={f.serviceKey} onChange={(e) => setF({ ...f, serviceKey: e.target.value })} placeholder='{"type": "service_account", …}' /></Field>
              <Field label={tr("Address of an administrator of the domain")}><Input value={f.admin} onChange={(e) => setF({ ...f, admin: e.target.value })} placeholder="admin@example.com" /></Field>
            </>) : (<>
              <Field label={provider === "google" ? tr("Client ID") : tr("Application (client) ID")}><Input className="mono" value={f.clientId} onChange={(e) => setF({ ...f, clientId: e.target.value })} placeholder={provider === "google" ? "1234…apps.googleusercontent.com" : "00000000-0000-…"} /></Field>
              {(kind === "ms-org" || (kind === "ms-user" && !simple)) && <Field label={tr("Directory (tenant) ID")} hint={kind === "ms-user" ? tr("Empty: any account, personal or work.") : undefined}><Input className="mono" value={f.tenantId} onChange={(e) => setF({ ...f, tenantId: e.target.value })} placeholder={kind === "ms-user" ? "common" : "00000000-0000-…"} /></Field>}
              {kind !== "ms-user" && <Field label={tr("Client secret")} hint={again ? tr("Paste it again: it is never shown back.") : undefined}><Input type="password" autoComplete="off" value={f.clientSecret} onChange={(e) => setF({ ...f, clientSecret: e.target.value })} /></Field>}
            </>)}
            <ErrorBox error={start.error} />
          </>)}
        </>)}

        {ans?.status === "device" && !email && (
          <div className="space-y-3 text-center">
            <p className="text-[13px]">{tr("Open the Microsoft page, type this code and approve the access:")}</p>
            <div className="mono text-3xl font-semibold tracking-widest">{ans.userCode}</div>
            <a href={ans.verificationUri} target="_blank" rel="noreferrer"><Button variant="primary" icon={<ExternalLink size={15} />}>{tr("Open the Microsoft page")}</Button></a>
            <Spinner label={tr("Waiting for your approval…")} />
          </div>
        )}
        {ans?.status === "browser" && !email && (
          <div className="space-y-4">
            <SetupSteps steps={[
              <span><a className="text-accent underline" href={ans.authUrl} target="_blank" rel="noreferrer">{tr("Open the Google page")}<ExternalLink size={11} className="ml-0.5 inline" /></a>{". "}{tr("Sign in with the account to back up. Google warns that the app is not verified: click Advanced, then “Go to …” (it is your own app), and allow the access.")}</span>,
              <span>{tr("The browser then opens an address starting with {0} and shows an error (“unable to connect”): that is expected. Copy the whole address from the address bar.", scopes.data?.redirect ?? "http://127.0.0.1")}</span>,
              <span>{tr("Paste it here:")}</span>,
            ]} />
            <Input className="mono" value={back} onChange={(e) => setBack(e.target.value)} placeholder="http://127.0.0.1:53682/?state=…&code=…" />
            <Button variant="primary" loading={code.isPending} disabled={!back.trim()} onClick={() => code.mutate()}>{tr("Continue")}</Button>
            <ErrorBox error={code.error} />
          </div>
        )}
        {done && (<>
          <Notice>{mode === "org" ? tr("Connected: {0} users found.", ans?.users?.length ?? 0) : tr("Connected as {0}.", email)}</Notice>
          {again && mode === "user" && again.email && email.toLowerCase() !== again.email.toLowerCase() && <Notice tone="warn">{tr("You signed in as {0}, but this backup is for {1}.", email, again.email)}</Notice>}
          {missing.length > 0 && <Notice tone="warn">{tr("Some permissions were not granted on Google's page: their data will not be backed up. Start again and tick every box to fix it.")}<TechnicalDetails text={missing.join("\n")} /></Notice>}
          {!again && <SettingsFields s={settings} set={setSettings} mode={mode} users={ans?.users} volumes={volumes} />}
          <ErrorBox error={save.error} />
        </>)}
      </div>
    </Modal>
  );
}

function EditModal({ a, volumes, onClose }: { a: SaaSAccount; volumes: SourceFolder[]; onClose: () => void }) {
  const [s, setS] = useState<Settings>({ name: a.name, folder: a.folder, datastore: a.datastore ?? "", keepDays: a.keepDays ?? 30, cron: a.cron, enabled: a.enabled, users: a.users, allUsers: !!a.allUsers });
  const users = useQuery({ queryKey: ["saas-users", a.id], queryFn: () => api.get<SaaSUser[]>(`/api/saas/${a.id}/users`), enabled: a.mode === "org" });
  const save = useAction(() => api.put(`/api/saas/${a.id}`, s), { success: tr("Saved"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Edit “{0}”", a.name)} footer={<><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" loading={save.isPending} disabled={!s.name || !s.folder} onClick={() => save.mutate()}>{tr("Save")}</Button></>}>
      <SettingsFields s={s} set={setS} mode={a.mode} users={users.data} volumes={volumes} />
      {users.error ? <div className="mt-2"><ErrorBox error={users.error} /></div> : null}
      {a.folder !== s.folder && <div className="mt-3"><Notice tone="warn">{tr("The next run copies everything again into the new folder; the old folder is left as it is.")}</Notice></div>}
      <div className="mt-3"><ErrorBox error={save.error} /></div>
    </Modal>
  );
}

/** Browse a version of the copy: download, mailbox as mbox, put back. */
function RestoreModal({ a, onClose, onWizard }: { a: SaaSAccount; onClose: () => void; onWizard: () => void }) {
  const source = `saas:${a.id}`;
  const points = useQuery({ queryKey: ["saas-points", a.id], queryFn: () => api.get<Point[]>(`/api/restore/points${q({ source })}`) });
  const [point, setPoint] = useState("");
  const [dir, setDir] = useState(a.folder);
  const [sel, setSel] = useState<Entry[]>([]);
  const pt = point || points.data?.[0]?.id || "";
  const list = useQuery({ queryKey: ["saas-browse", a.id, pt, dir], enabled: !!pt, queryFn: () => api.get<{ entries: Entry[] }>(`/api/restore/browse${q({ source, point: pt, path: dir })}`) });
  const put = useAction(() => api.post(`/api/saas/${a.id}/putback`, { point: pt, paths: sel.map((e) => e.path) }));
  useEffect(() => setSel([]), [pt, dir]);
  const rel = dir === a.folder ? [] : dir.slice(a.folder.length + 1).split("/");
  const inMail = rel[1] === "Mail";
  const single = sel.length === 1 ? sel[0] : null;
  const mboxPath = single?.dir && (inMail || single.name === "Mail") ? single.path : !sel.length && inMail ? dir : "";
  return (
    <Modal open onClose={onClose} wide title={tr("Restore from “{0}”", a.name)} footer={<>
      <Button icon={<ArchiveRestore size={15} />} onClick={onWizard}>{tr("Restore to a folder of the NAS…")}</Button>
      <div className="flex-1" />
      {mboxPath && <a href={`/api/saas/${a.id}/mbox${q({ point: pt, path: mboxPath })}`}><Button icon={<Mail size={15} />}>{tr("Download the mailbox (.mbox)")}</Button></a>}
      {single && <a href={`/api/restore/download${q({ source, point: pt, path: single.path })}`}><Button icon={<Download size={15} />}>{single.dir ? tr("Download (.zip)") : tr("Download")}</Button></a>}
      {a.writeBack && sel.length > 0 && rel.length > 0 && <Button variant="primary" icon={<Upload size={15} />} loading={put.isPending} onClick={() => put.mutate()}>{tr("Put back into the account")}</Button>}
    </>}>
      <div className="space-y-3">
        {points.isLoading ? <Spinner /> : !points.data?.length ? <Notice>{tr("Nothing to restore yet: run the backup first.")}</Notice> : (<>
          <Field label={tr("Version")}>
            <Select value={pt} onChange={(e) => setPoint(e.target.value)}>
              {points.data.map((p) => <option key={p.id} value={p.id}>{dateTime(p.time)}{p.label && !/^[0-9a-f]{8}$/.test(p.label) ? ` — ${srv(p.label)}` : ""}</option>)}
            </Select>
          </Field>
          <div className="flex flex-wrap items-center gap-1 text-[12.5px]">
            <button type="button" className="text-accent" onClick={() => setDir(a.folder)}>{a.name}</button>
            {rel.map((n, i) => <span key={i} className="flex items-center gap-1"><ChevronRight size={12} className="text-muted" /><button type="button" className="text-accent" onClick={() => setDir([a.folder, ...rel.slice(0, i + 1)].join("/"))}>{n}</button></span>)}
          </div>
          <ErrorBox error={list.error || points.error} />
          {list.isLoading ? <Spinner /> : (
            <div className="max-h-80 overflow-y-auto rounded-xl border border-line">
              {!list.data?.entries.length ? <div className="p-3 text-muted text-[12.5px]">{tr("Empty folder")}</div> : list.data.entries.map((e) => (
                <div key={e.path} className="flex items-center gap-2 border-b border-line px-3 py-1.5 last:border-0">
                  <Checkbox checked={sel.some((x) => x.path === e.path)} onChange={(v) => setSel(v ? [...sel, e] : sel.filter((x) => x.path !== e.path))} label="" />
                  {e.dir ? <button type="button" className="min-w-0 flex-1 truncate text-left text-[13px] text-accent" onClick={() => setDir(e.path)}>{e.name}/</button> : <span className="min-w-0 flex-1 truncate text-[13px]">{e.name}</span>}
                  {!e.dir && <span className="text-muted text-[11.5px]">{bytes(e.size)}</span>}
                </div>
              ))}
            </div>
          )}
          <p className="text-muted text-[12px]">{tr("Contacts (.vcf) and calendars (.ics) are imported by Outlook, Gmail, phones and the NAS's own Agenda. A mailbox downloaded as .mbox opens in Thunderbird or Apple Mail.")}{a.writeBack ? "" : " " + tr("This account was connected read-only: items can be downloaded, not put back into it.")}</p>
          {a.provider === "microsoft" && a.writeBack && <p className="text-muted text-[12px]">{tr("Microsoft does not let an app put messages back into a mailbox: download them as .mbox instead.")}</p>}
          <ErrorBox error={put.error} />
        </>)}
      </div>
    </Modal>
  );
}

export function SaaSBackupCard({ volumes }: { volumes: SourceFolder[] }) {
  const { confirm } = useUI();
  const simple = simpleMode(useUILevel());
  const { data, error } = useQuery({ queryKey: ["saas"], queryFn: () => api.get<SaaSAccount[]>("/api/saas"), refetchInterval: 8000 });
  const stores = useDatastores();
  const [connect, setConnect] = useState<{ again?: SaaSAccount } | null>(null);
  const [edit, setEdit] = useState<SaaSAccount | null>(null);
  const [restore, setRestore] = useState<SaaSAccount | null>(null);
  const [wizard, setWizard] = useState("");
  const [hist, setHist] = useState<SaaSAccount | null>(null);
  const run = useAction((id: string) => api.post(`/api/saas/${id}/run`));
  const toggle = useAction((a: SaaSAccount) => api.put(`/api/saas/${a.id}`, { ...a, datastore: a.datastore ?? "", enabled: !a.enabled }));
  const del = useAction((id: string) => api.del(`/api/saas/${id}`), { success: tr("Backup deleted (backed-up data is kept)") });
  if (simple && !data?.length && !connect) {
    // Simple mode: one line until there is an account.
    return (
      <Card className="mt-6">
        <div className="flex flex-wrap items-center gap-3">
          <Cloud size={18} className="text-accent" />
          <div className="min-w-0 flex-1"><div className="text-[13px] font-medium">{tr("Mail and files of online accounts")}</div><div className="text-muted text-[12px]">{tr("Keep a copy of a Microsoft (Outlook, OneDrive) or Google (Gmail, Drive) account on the NAS.")}</div></div>
          <Button size="sm" icon={<Plus size={14} />} onClick={() => setConnect({})}>{tr("Back up an account")}</Button>
        </div>
      </Card>
    );
  }
  return (
    <Card className="mt-6" title={<span className="flex items-center gap-2"><Cloud size={16} />{tr("Microsoft 365 and Google accounts")}</span>} actions={<Button size="sm" icon={<Plus size={14} />} onClick={() => setConnect({})}>{tr("Back up an account")}</Button>}>
      <p className="mb-3 text-muted text-[12.5px]">{tr("Copies of the mail, contacts, calendars and files (OneDrive, Google Drive) of online accounts, kept on the NAS with their earlier versions. The NAS only reads the accounts.")}</p>
      <ErrorBox error={error} />
      {!data?.length ? <div className="text-muted text-[13px]">{tr("No account backed up yet.")}</div> : (
        <div className="space-y-3">
          {data.map((a) => {
            const last = a.history[0];
            return (
              <div key={a.id} className={cx("rounded-xl border border-line p-3", !a.enabled && "opacity-70")}>
                <div className="flex flex-wrap items-center gap-2">
                  {a.mode === "org" ? <Building2 size={16} className="text-accent" /> : <UserRound size={16} className="text-accent" />}
                  <div className="font-medium">{a.name}</div>
                  <span className="text-muted text-[12px]">{a.provider === "microsoft" ? "Microsoft" : "Google"} · {a.mode === "org" ? (a.allUsers ? tr("every user") : tr("{0} user(s)", a.users.length)) : a.email}</span>
                  {a.running && <Badge tone="accent" dot>{tr("In progress")}</Badge>}
                  {a.reconnect && <Badge tone="danger">{tr("Sign-in needed")}</Badge>}
                  <div className="flex-1" />
                  <Switch aria-label={tr("Enabled")} checked={a.enabled} onChange={() => toggle.mutate(a)} />
                </div>
                <div className="mt-2 space-y-0.5 text-[12.5px]">
                  <div className="text-muted">{a.data.map((d) => dataLabel(d, a.provider)).join(", ")} → <span className="mono">{a.folder}</span>{a.datastore ? ` · ${tr("Datastore {0}", stores.data?.find((d) => d.id === a.datastore)?.name ?? "?")}` : a.versions ? ` · ${tr("{0} version folder(s)", a.versions)}` : ""}</div>
                  <div className="text-muted">{a.cron ? describeCron(a.cron) : tr("On demand")}{a.enabled && a.nextRun ? tr(" · next {0}", dateTime(a.nextRun)) : ""}{a.lastOk ? ` · ${tr("last copy {0}", ago(a.lastOk))}` : ""}</div>
                </div>
                {a.reconnect && <div className="mt-2"><Notice tone="warn">{tr("The account no longer accepts the NAS's sign-in (permission withdrawn, password changed or access expired). Connect it again to resume the backups.")}</Notice></div>}
                {last && (<>
                  <button onClick={() => setHist(a)} className={cx("mt-2 flex w-full items-start gap-2 rounded-lg px-3 py-2 text-left text-[12.5px]", runTone(last.status))}>
                    <RunIcon status={last.status} />
                    <span className="min-w-0 break-words">{runText(last)}</span>
                  </button>
                  {last.detail && <TechnicalDetails text={last.detail} />}
                </>)}
                <div className="mt-2 flex flex-wrap justify-end gap-1">
                  {a.reconnect && <Button size="sm" variant="primary" onClick={() => setConnect({ again: a })}>{tr("Connect again")}</Button>}
                  {a.running && a.jobId ? <StopJobButton id={a.jobId} /> : <Button size="sm" variant="ghost" icon={<Play size={14} />} disabled={a.running || a.reconnect} onClick={() => run.mutate(a.id)}>{tr("Run")}</Button>}
                  <Button size="sm" variant="ghost" icon={<RotateCcw size={14} />} disabled={!a.lastOk && !a.datastore} onClick={() => setRestore(a)}>{tr("Restore")}</Button>
                  <IconButton title={tr("History")} onClick={() => setHist(a)}><History size={15} /></IconButton>
                  {!a.reconnect && <Button size="sm" variant="ghost" onClick={() => setConnect({ again: a })}>{tr("Sign in again")}</Button>}
                  <IconButton title={tr("Edit")} onClick={() => setEdit(a)}><Edit3 size={15} /></IconButton>
                  <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete \"{0}\"?", a.name), text: tr("The backup stops and the NAS forgets its access to the account. The copy already made stays in its folder."), danger: true })) del.mutate(a.id); }}><Trash2 size={15} /></IconButton>
                </div>
              </div>
            );
          })}
        </div>
      )}
      {connect && <ConnectWizard again={connect.again} volumes={volumes} onClose={() => setConnect(null)} />}
      {edit && <EditModal a={edit} volumes={volumes} onClose={() => setEdit(null)} />}
      {restore && <RestoreModal a={restore} onClose={() => setRestore(null)} onWizard={() => { setWizard(`saas:${restore.id}`); setRestore(null); }} />}
      {wizard && <RestoreWizard initialSource={wizard} onClose={() => setWizard("")} />}
      {hist && <HistoryModal b={data?.find((x) => x.id === hist.id) ?? hist} onClose={() => setHist(null)} />}
    </Card>
  );
}
