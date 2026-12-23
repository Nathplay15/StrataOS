import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Download, Gamepad2, Keyboard, Package, RefreshCw, Search, ShieldAlert, ShieldCheck, Trash2 } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { srv, tr, trn } from "../lib/i18n";
import { dateTime } from "../lib/format";
import { Badge, Button, Card, ErrorBox, Input, Modal, Notice, Switch, useUI } from "./ui";
import { InstallTools } from "./TvSettings";
import { AppTile, permLabel } from "../pages/tv/TvApps";

/** One app from Flathub (GET /api/system/hdmi/flatpak). */
export interface FlathubApp {
  id: string; name: string; summary: string; license: string; proprietary: boolean; curated: boolean; shelf: string;
  kids: boolean; remote: boolean; gamepad: boolean; color: string; text: string; available: boolean;
  installed: boolean; version: string; origin: string; update: string; busy: string; inRow: boolean;
}
interface FlathubInfo {
  installed: boolean; arch: string; supported: boolean; remote: { present: boolean; verified: boolean; problem: string }; fingerprint: string;
  advanced: boolean; auto: boolean; tv: boolean; checked: string; updated: string; error: string; appstream: string; apps: FlathubApp[];
}
/** What an app's sandbox lets it reach (flatpak.Permissions). */
export interface FlathubPerms { items: string[]; weak: boolean }

export const shelfLabel = (s: string) => ({ video: tr("Video"), music: tr("Music"), games: tr("Games"), web: tr("Web") } as Record<string, string>)[s] ?? s;

const remoteProblem = (p: string) => ({
  missing: tr("Flathub is not set up yet."),
  url: tr("The Flathub address was changed."),
  gpg: tr("The signature check of Flathub is turned off."),
  disabled: tr("Flathub is turned off."),
  key: tr("Flathub's signing key is missing or not the right one."),
} as Record<string, string>)[p] ?? p;

/** The permissions of an app, read from Flathub before installing. */
export function FlathubPermissions({ id, tv }: { id: string; tv?: boolean }) {
  const perms = useQuery({
    queryKey: ["flathub-perms", id],
    queryFn: () => api.get<FlathubPerms>(tv ? `/api/tv/flatpak/${encodeURIComponent(id)}/permissions` : `/api/system/hdmi/flatpak/apps/${encodeURIComponent(id)}/permissions`),
    staleTime: 600_000, retry: false,
  });
  if (perms.isLoading) return <p className="text-[12.5px] text-muted">{tr("Reading what it can access…")}</p>;
  if (perms.error || !perms.data) return <ErrorBox error={perms.error} />;
  const p = perms.data;
  return (
    <div className="space-y-1.5">
      {p.items.length === 0 ? <p className="text-[12.5px]">{tr("Nothing beyond its own window: no Internet, no files.")}</p> : (
        <ul className="list-disc space-y-0.5 pl-5 text-[12.5px]">{p.items.map((i) => <li key={i}>{permLabel(i)}</li>)}</ul>
      )}
      {p.weak && <Notice tone="warn">{tr("Its sandbox is weak: this app can reach much of the system with the rights of the TV account. Install it only if you trust it.")}</Notice>}
    </div>
  );
}

/** Settings → Apps from Flathub: programs for the TV (Kodi, VLC, Moonlight,
 * Steam Link, RetroArch, Spotify…), installed with Flatpak from Flathub,
 * signatures checked. */
export function TvFlathubCard() {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const info = useQuery({
    queryKey: ["flathub"], queryFn: () => api.get<FlathubInfo>("/api/system/hdmi/flatpak"),
    refetchInterval: (q) => (q.state.data?.apps.some((a) => a.busy) ? 3000 : false),
  });
  const [ask, setAsk] = useState<FlathubApp | null>(null);
  const [query, setQuery] = useState("");
  const [searched, setSearched] = useState("");
  const done = () => { void qc.invalidateQueries({ queryKey: ["flathub"] }); void qc.invalidateQueries({ queryKey: ["hdmi-apps"] }); };
  const later = () => { done(); setTimeout(done, 1500); };
  const install = useAction((a: FlathubApp) => api.post(`/api/system/hdmi/flatpak/apps/${encodeURIComponent(a.id)}/install`, { row: true }),
    { success: tr("Installing (see the task). It is added to the TV's apps row once installed."), onDone: () => { setAsk(null); later(); } });
  const update = useAction((id: string) => api.post(`/api/system/hdmi/flatpak/apps/${encodeURIComponent(id)}/update`), { onDone: later });
  const remove = useAction((id: string) => api.del(`/api/system/hdmi/flatpak/apps/${encodeURIComponent(id)}`), { success: tr("Removing (see the task)"), onDone: later });
  const repair = useAction(() => api.post("/api/system/hdmi/flatpak/remote"), { success: tr("Setting up Flathub (see the task)"), onDone: later });
  const settings = useAction((b: { auto?: boolean; tv?: boolean }) => api.put("/api/system/hdmi/flatpak", b), { onDone: done });
  const check = useAction(() => api.post("/api/system/hdmi/flatpak/check"), { onDone: done });
  const updateAll = useAction(() => api.post("/api/system/hdmi/flatpak/update"), { success: tr("The apps from Flathub are being updated (see the task)"), onDone: later });
  const search = useQuery({
    queryKey: ["flathub-search", searched], enabled: !!searched && !!info.data?.advanced,
    queryFn: () => api.get<{ apps: FlathubApp[]; total: number }>(`/api/system/hdmi/flatpak/search?q=${encodeURIComponent(searched)}`),
  });
  const title = <span className="flex items-center gap-2"><Package size={16} /> {tr("Apps from Flathub")}</span>;
  const d = info.data;
  if (!d) return <Card id="settings-tv-flathub" title={title}><ErrorBox error={info.error} /></Card>;
  const curated = d.apps.filter((a) => a.curated && a.available);
  const others = d.apps.filter((a) => !a.curated && a.installed);
  const updates = d.apps.filter((a) => a.update && a.installed);

  const row = (a: FlathubApp) => (
    <div key={a.id} className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2.5">
      <AppTile app={{ name: a.name, color: a.color, text: a.text, kind: "flatpak" }} small />
      <div className="min-w-0 flex-1">
        <div className="text-[13px] font-medium">{a.name}</div>
        <div className="flex flex-wrap items-center gap-1.5 text-[11.5px] text-muted">
          {a.proprietary ? <Badge tone="warn" title={a.license}>{tr("Proprietary")}</Badge> : <Badge title={a.license}>{tr("Free software")}</Badge>}
          {a.kids && <Badge tone="accent">{tr("Suitable for kids profiles")}</Badge>}
          {a.gamepad && <span className="flex items-center gap-1"><Gamepad2 size={12} />{tr("Gamepad")}</span>}
          {a.curated && !a.remote && <span className="flex items-center gap-1"><Keyboard size={12} />{tr("Keyboard and mouse help")}</span>}
          {a.installed && <span>{a.version}</span>}
          {a.installed && a.origin !== "flathub" && <Badge tone="warn">{tr("Not from Flathub: not updated or started by StrataOS")}</Badge>}
          {a.inRow && <Badge tone="ok">{tr("On the TV")}</Badge>}
          {!a.curated && a.summary && <span>{a.summary}</span>}
        </div>
      </div>
      {a.busy ? <Badge><RefreshCw size={12} className="mr-1 inline animate-spin" />{a.busy === "install" ? tr("Installing…") : a.busy === "update" ? tr("Updating…") : tr("Removing…")}</Badge> : a.installed ? (
        <>
          {a.update && <Button size="sm" loading={update.isPending} onClick={() => update.mutate(a.id)}>{tr("Update to {0}", a.update)}</Button>}
          <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />}
            onClick={async () => (await confirm({ title: tr("Remove {0}?", a.name), text: tr("It leaves the TV, with its settings and sign-ins on the TV. Your files on the NAS are not touched."), danger: true, confirm: tr("Remove") })) && remove.mutate(a.id)}>{tr("Remove")}</Button>
        </>
      ) : <Button size="sm" icon={<Download size={14} />} disabled={!d.remote.verified} onClick={() => setAsk(a)}>{tr("Install")}</Button>}
    </div>
  );

  return (
    <Card id="settings-tv-flathub" title={title}>
      <div className="space-y-4">
        <p className="text-[12.5px] text-muted">{tr("Programs for the TV plugged into the NAS: media centres, game streaming, music. They come from Flathub, the app store of Linux, and run in a sandbox, only while they are on the TV. Server apps (Jellyfin, Nextcloud…) stay in the App Center.")}</p>
        {!d.supported ? <Notice tone="warn">{tr("Flathub has no apps for this processor ({0}).", d.arch || "?")}</Notice>
          : !d.installed ? <InstallTools component="flatpak" text={tr("Installs Flatpak and adds Flathub, with its signature checked (small download; each app is then about 100 MB to 1 GB).")} />
          : (
            <>
              {d.remote.verified ? (
                <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
                  <ShieldCheck size={16} className="text-ok" />
                  <span>{tr("Flathub is set up: every app and update is checked against its signing key.")}</span>
                  <span className="mono text-[11px] text-muted" title={tr("Fingerprint of Flathub's signing key")}>{d.fingerprint.replace(/(.{4})/g, "$1 ").trim()}</span>
                </div>
              ) : (
                <div className="flex flex-wrap items-center gap-3 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2">
                  <ShieldAlert size={16} className="text-warn" />
                  <p className="min-w-0 flex-1 text-[12.5px]">{remoteProblem(d.remote.problem)} {tr("Nothing is installed or updated until it is set up again.")}</p>
                  <Button size="sm" loading={repair.isPending} onClick={() => repair.mutate()}>{tr("Set up Flathub")}</Button>
                </div>
              )}
              {(["video", "music", "games", "web"] as const).map((s) => {
                const list = curated.filter((a) => a.shelf === s);
                return list.length ? (
                  <div key={s} className="space-y-2">
                    <h3 className="text-[12px] font-medium uppercase tracking-wide text-muted">{shelfLabel(s)}</h3>
                    {list.map(row)}
                  </div>
                ) : null;
              })}
              {others.length > 0 && (
                <div className="space-y-2">
                  <h3 className="text-[12px] font-medium uppercase tracking-wide text-muted">{tr("Other apps installed")}</h3>
                  {others.map(row)}
                </div>
              )}
              {d.advanced && (
                <div className="space-y-2 rounded-lg border border-line p-3">
                  <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); setSearched(query.trim()); }}>
                    <Search size={15} className="text-muted" />
                    <Input className="w-72" value={query} placeholder={tr("Search all of Flathub")} onChange={(e) => setQuery(e.target.value)} />
                    <Button size="sm" type="submit" disabled={!query.trim()}>{tr("Search")}</Button>
                  </form>
                  <p className="text-[12px] text-muted">{tr("Advanced mode: any app of Flathub can be installed for the TV. Many are made for a mouse and a keyboard; the list above is the one tried with a remote.")}</p>
                  {search.data && (search.data.apps.length ? search.data.apps.map(row) : <p className="text-[12.5px] text-muted">{search.data.total ? tr("No app matches this search.") : tr("Flathub's list of apps is not downloaded yet: it comes with the next daily check.")}</p>)}
                  <ErrorBox error={search.error} />
                </div>
              )}
              <div className="space-y-2 rounded-lg border border-line p-3">
                <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
                  <span className="text-muted">{updates.length ? trn(updates.length, "{0} update available", "{0} updates available", updates.length) : tr("Up to date")}</span>
                  {d.checked && <span className="text-muted">· {tr("last check {0}", dateTime(d.checked))}</span>}
                  <div className="flex-1" />
                  <Button size="sm" variant="ghost" loading={check.isPending} onClick={() => check.mutate()}>{tr("Check now")}</Button>
                  {updates.length > 0 && <Button size="sm" loading={updateAll.isPending} onClick={() => updateAll.mutate()}>{tr("Update now")}</Button>}
                </div>
                {d.error && <Notice tone="warn">{srv(d.error)}</Notice>}
                <Switch checked={d.auto} disabled={settings.isPending} onChange={(v) => settings.mutate({ auto: v })} label={tr("Update the apps from Flathub automatically")}
                  hint={tr("Every day, checked against Flathub's signing key like the first install.")} />
                <Switch checked={d.tv} disabled={settings.isPending} onChange={(v) => settings.mutate({ tv: v })} label={tr("The TV can install apps of this list")}
                  hint={tr("From the TV's store (Add apps), with the remote. Never from a kids profile; never an app outside this list.")} />
              </div>
            </>
          )}
        <ErrorBox error={info.error ?? install.error ?? update.error ?? remove.error ?? repair.error ?? settings.error ?? check.error ?? updateAll.error} />
      </div>
      <Modal open={!!ask} onClose={() => setAsk(null)} title={ask ? tr("Install {0}?", ask.name) : ""} footer={
        <>
          <Button variant="ghost" onClick={() => setAsk(null)}>{tr("Cancel")}</Button>
          <Button variant="primary" icon={<CheckCircle2 size={14} />} loading={install.isPending} onClick={() => ask && install.mutate(ask)}>{tr("Install")}</Button>
        </>
      }>
        {ask && (
          <div className="space-y-3 text-[13px]">
            {ask.summary && <p className="text-muted">{ask.summary}</p>}
            {ask.proprietary && <Notice tone="warn">{tr("Proprietary app: its code is not public and it comes from its publisher under their own terms ({0}).", ask.license.replace(/^LicenseRef-proprietary=?/, "") || tr("see Flathub"))}</Notice>}
            {!ask.curated && <Notice tone="warn">{tr("This app is not in the StrataOS list: it may need a mouse and a keyboard on the TV.")}</Notice>}
            <div>
              <div className="mb-1 font-medium">{tr("What it can access")}</div>
              <FlathubPermissions id={ask.id} />
            </div>
            <p className="text-[12px] text-muted">{tr("It runs as the TV account, never as an administrator, and only while it is on the TV.")}</p>
          </div>
        )}
      </Modal>
    </Card>
  );
}
