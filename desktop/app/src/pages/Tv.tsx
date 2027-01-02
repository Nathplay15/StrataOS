// The TV plugged into the NAS (HDMI menu, NAS 0.16+; its apps, NAS 0.17+):
// what it shows and for whom, its remote, and for administrators the apps
// of its home screen (added from the TV catalog, shown per account,
// reordered by dragging), protected video, Kodi, RetroArch and Android.
// The settings cards of the NAS web interface are shared as they are
// (HDMI output, TV remote buttons, accessories, screen saver).
import { useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Check, CheckCircle2, GripVertical, House, LayoutGrid, Play, Plus, Search, ShieldCheck, Trash2, Tv, XCircle } from "lucide-react";
import { Badge, Button, Card, Empty, ErrorBox, Field, IconButton, Input, Modal, Notice, Spinner, Switch, Tabs, useUI } from "@nas/components/ui";
import { useAction } from "@nas/lib/hooks";
import { cx, dateTime } from "@nas/lib/format";
import { srv, trn } from "@nas/lib/i18n";
import { HDMIOutputCard, TvRemotePad } from "@nas/components/ApplianceConsole";
import { TvAccessoriesCard, TvCecCard, TvScreensaverCard } from "@nas/components/TvSettings";
import { AppTile, appNotes, groupLabel, tvGroups, type TvApp } from "@nas/pages/tv/TvApps";
import { ApiError, api } from "../lib/nasapi";
import { useApp } from "../lib/state";
import { t } from "../lib/i18n";
import { PageHeader, Section, WebButton } from "../components/kit";

type Tab = "remote" | "apps" | "settings";
type Now = { connected: boolean; app: string; volume?: string };
type WaydroidCheck = { id: string; ok: boolean; detail?: string };
/** GET /api/system/hdmi/apps (NAS 0.17). */
interface TvAppsAdmin {
  row: TvApp[]; catalog: TvApp[];
  widevine: { installed: boolean; version: string; method: string }; arch: string;
  xdotool: boolean; browser: string;
  updates?: {
    auto: boolean; source: string; updated?: string; checked?: string; error: string; apps: number;
    widevine?: { checked?: string; error: string };
  };
  android: { enabled: boolean; checks: WaydroidCheck[]; ready: boolean; hardware: boolean; refusal: string };
}
export type RowEntry = { id: string; hidden: string[]; server: string };

/** The NAS answers 404: it is older than the route. */
export const tooOld = (e: unknown) => e instanceof ApiError && e.status === 404;

/** Moves an entry of the row from one place to another. */
export function moveEntry<T>(row: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= row.length || to >= row.length) return row;
  const r = [...row];
  const [x] = r.splice(from, 1);
  r.splice(to, 0, x);
  return r;
}

export function TvPage() {
  const { isAdmin } = useApp();
  const [tab, setTab] = useState<Tab>("remote");
  return (
    <>
      <PageHeader title={t("TV")} subtitle={t("The TV plugged into the NAS: its menu, its apps and its remote.")}
        actions={<WebButton path={isAdmin ? "/system/settings#settings-tv-apps" : "/tv-remote"} title={t("TV")} />} />
      <TvStatus />
      {isAdmin && (
        <div className="mt-5">
          <Tabs value={tab} onChange={setTab} tabs={[
            { id: "remote", label: t("Remote control") }, { id: "apps", label: t("Apps on the TV") }, { id: "settings", label: t("Settings") },
          ]} />
        </div>
      )}
      <div className="mt-4">
        {tab === "remote" || !isAdmin ? <RemoteTab /> : tab === "apps" ? <AppsTab /> : <SettingsTab />}
      </div>
    </>
  );
}

/** What the TV does now, and (administrators) how it is set up. */
function TvStatus() {
  const { isAdmin } = useApp();
  const info = useQuery({ queryKey: ["hdmi-settings"], queryFn: () => api.get<{ enabled: boolean; active: boolean; display: { connector: string; mode: string } | null; account: string }>("/api/system/hdmi"), enabled: isAdmin });
  const now = useQuery({ queryKey: ["hdmi-now"], queryFn: () => api.get<Now>("/api/hdmi/now"), refetchInterval: 3000, retry: false });
  const d = info.data;
  return (
    <div className="grid gap-3 sm:grid-cols-3">
      <Card>
        <div className="text-[12px] text-muted">{t("TV menu")}</div>
        <div className="mt-1 flex items-center gap-2 font-semibold">
          {now.data?.connected ? <Badge tone="ok" dot>{t("On")}</Badge> : <Badge>{t("Off")}</Badge>}
          {now.data?.app ? <span className="truncate text-[13px] font-normal">{t("On the TV: {0}", now.data.app)}</span> : now.data?.connected ? <span className="text-[13px] font-normal text-muted">{t("Shows the menu")}</span> : null}
        </div>
        {now.data && !now.data.connected && <p className="mt-1 text-[12px] text-muted">{t("The TV menu is not running: is the TV on, with the NAS plugged into it?")}</p>}
        {now.error && <p className="mt-1 text-[12px] text-muted">{srv((now.error as Error).message)}</p>}
      </Card>
      {isAdmin && (
        <>
          <Card>
            <div className="text-[12px] text-muted">{t("Screen")}</div>
            <div className="mt-1 text-[13px] font-semibold">{d?.display ? t("TV detected: {0} ({1})", d.display.connector, d.display.mode) : d ? t("No TV detected") : "…"}</div>
            {d && !d.enabled && <p className="mt-1 text-[12px] text-muted">{t("The TV menu is turned off (Settings tab).")}</p>}
          </Card>
          <Card>
            <div className="text-[12px] text-muted">{t("Library shown on the TV")}</div>
            <div className="mt-1 text-[13px] font-semibold">{d ? (d.account || t("None")) : "…"}</div>
            {d && !d.account && <p className="mt-1 text-[12px] text-warn">{t("No account is chosen for the TV: it shows nothing until one is (Settings tab).")}</p>}
          </Card>
        </>
      )}
    </div>
  );
}

/** The remote: keys, what plays, the apps of the row; back to the menu. */
function RemoteTab() {
  const now = useQuery({ queryKey: ["hdmi-now"], queryFn: () => api.get<Now>("/api/hdmi/now"), refetchInterval: 3000, retry: false });
  const home = useAction(() => api.post("/api/hdmi/apps/home"), { success: t("Back to the TV menu") });
  if (now.error && now.error instanceof ApiError && now.error.status === 403) {
    return <Card><Empty icon={<Tv />} title={t("The TV remote is not allowed for this account")} text={t("An administrator can allow it in the TV settings.")} /></Card>;
  }
  return (
    <div className="grid gap-4 lg:grid-cols-[minmax(0,420px)_1fr]">
      <Card>
        <TvRemotePad big />
      </Card>
      <div className="space-y-3">
        {!!now.data?.app && (
          <Card>
            <div className="flex flex-wrap items-center gap-3">
              <span className="flex-1 text-[13px]">{t("On the TV: {0}", now.data.app)}</span>
              <Button icon={<House size={14} />} loading={home.isPending} onClick={() => home.mutate()}>{t("Back to the TV menu")}</Button>
            </div>
          </Card>
        )}
        <Card>
          <ul className="list-disc space-y-1.5 pl-5 text-[12.5px] text-muted">
            <li>{t("The arrows and OK move in the TV menu and in the app shown on the TV.")}</li>
            <li>{t("The Menu key (the house) comes back to the TV menu from an app.")}</li>
            <li>{t("The tiles under the keys start the apps of the TV's home screen.")}</li>
            {now.data && !now.data.volume && <li>{t("Volume keys need StrataOS 0.17.2 or later on the NAS.")}</li>}
          </ul>
        </Card>
      </div>
    </div>
  );
}

function SettingsTab() {
  return (
    <div className="@container"><div className="grid gap-5 @4xl:grid-cols-2">
      <HDMIOutputCard />
      <TvCecCard />
      <TvAccessoriesCard />
      <TvScreensaverCard />
    </div></div>
  );
}

const waydroidLabel = (c: WaydroidCheck) => ({
  arch: t("64-bit processor ({0})", c.detail ?? ""),
  memory: t("3 GB of memory or more ({0} GB here)", c.detail ?? ""),
  binder: t("Kernel support for Android (binder)"),
  waydroid: t("Waydroid installed"),
  compositor: t("TV display for Android (cage, seatd)"),
  image: t("Android image downloaded (without Google apps)"),
  gpu: t("Graphics acceleration (without it Android is slow)"),
} as Record<string, string>)[c.id] ?? c.id;

/** A component of the NAS installed from here (a job). */
function InstallComponent({ component, text }: { component: string; text: string }) {
  const install = useAction(() => api.post(`/api/system/components/${component}/install`));
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-lg bg-panel-2 px-3 py-2">
      <p className="min-w-0 flex-1 text-[12.5px]">{text}</p>
      <Button size="sm" loading={install.isPending} onClick={() => install.mutate()}>{t("Install")}</Button>
    </div>
  );
}

/** The badges of an app: on this NAS, protected video, notes. */
function AppBadges({ a, widevine }: { a: TvApp; widevine: boolean }) {
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-[11.5px] text-muted">
      {a.local && <Badge tone="ok">{t("On this NAS")}</Badge>}
      {a.drm && (widevine ? <Badge>{t("Protected video, 720p at most")}</Badge> : <Badge tone="warn">{t("Needs protected video")}</Badge>)}
      {a.missing === "install" && <Badge tone="warn">{t("Not installed")}</Badge>}
      {a.removed && <Badge tone="warn">{t("No longer in the catalog")}</Badge>}
      {a.notes?.includes("linux") && <Badge tone="warn">{t("May refuse Linux")}</Badge>}
      {a.gamepad && <Badge>{t("Gamepad")}</Badge>}
      {a.countries.length > 0 && <span>{a.countries.slice(0, 6).join(", ")}{a.countries.length > 6 ? "…" : ""}</span>}
    </div>
  );
}

/** Administrators: the apps row of the TV home screen and what it needs. */
function AppsTab() {
  const qc = useQueryClient();
  const { confirm } = useUI();
  const info = useQuery({ queryKey: ["hdmi-apps"], queryFn: () => api.get<TvAppsAdmin>("/api/system/hdmi/apps"), retry: false });
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<{ username: string; role: string }[]>("/api/users"), staleTime: 60000 });
  const [edit, setEdit] = useState<RowEntry[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [apk, setApk] = useState("");
  const done = () => qc.invalidateQueries({ queryKey: ["hdmi-apps"] });
  const saved = useMemo(() => (info.data?.row ?? []).map((a) => ({ id: a.id, hidden: a.hidden ?? [], server: a.server ?? "" })), [info.data]);
  const row = edit ?? saved;
  const dirty = edit !== null && JSON.stringify(edit) !== JSON.stringify(saved);
  const save = useAction(() => api.put("/api/system/hdmi/apps", { row }), { success: t("Settings saved"), onDone: () => { setEdit(null); void done(); } });
  const launch = useAction((id: string) => api.post("/api/hdmi/apps/launch", { id }), { success: t("Opening on the TV") });
  const android = useAction((on: boolean) => api.put("/api/system/hdmi/apps", { android: on }), { onDone: done });
  const widevine = useAction(() => api.post("/api/system/hdmi/widevine/install"), { onDone: done });
  const unWidevine = useAction(() => api.del("/api/system/hdmi/widevine"), { success: t("Protected video removed"), onDone: done });
  const auto = useAction((on: boolean) => api.put("/api/system/hdmi/apps", { autoUpdate: on }), { onDone: done });
  const check = useAction(() => api.post<{ updated: boolean; added: number; error: string; apps: number }>("/api/tv/apps/check"), {
    success: (r) => r.error ? srv(r.error) : r.updated ? trn(r.added, "The list of apps was updated: {0} new app.", "The list of apps was updated: {0} new apps.", r.added) : t("The list of apps is up to date ({0} apps).", r.apps),
    onDone: done,
  });
  const wvCheck = useAction(() => api.post("/api/system/hdmi/widevine/check"), { onDone: done });
  const queue = useAction(() => api.post("/api/system/hdmi/android/apk", { path: apk }), { success: t("The app will be installed the next time Android starts on the TV"), onDone: () => setApk("") });
  // Android apps are an experimental feature (NAS 0.27): offered once an
  // administrator turned them on (an older NAS says nothing: shown).
  const ui = useQuery({ queryKey: ["ui"], queryFn: () => api.get<{ experimental?: boolean }>("/api/ui"), staleTime: 30000 });

  if (info.isLoading) return <Spinner />;
  if (tooOld(info.error)) return <Notice tone="warn">{t("This NAS is older than StrataOS 0.17: update it to choose the apps of the TV.")}</Notice>;
  const d = info.data;
  if (!d) return <ErrorBox error={info.error} />;
  const all = [...d.catalog, ...d.row.filter((a) => !d.catalog.some((c) => c.id === a.id))];
  const app = (id: string) => all.find((a) => a.id === id);
  const set = (i: number, e: Partial<RowEntry>) => setEdit(row.map((x, k) => (k === i ? { ...x, ...e } : x)));
  const wv = d.widevine;
  const accounts = users.data ?? [];
  const nativeWanted = [...new Set(row.map((r) => app(r.id)).filter((a): a is TvApp => !!a && a.kind === "native" && a.missing === "install").map((a) => a.component))];
  return (
    <div className="space-y-5">
      <Card title={<span className="flex items-center gap-2"><LayoutGrid size={16} /> {t("TV home screen")}</span>} actions={<>
        {dirty && <Button size="sm" variant="ghost" onClick={() => setEdit(null)}>{t("Undo changes")}</Button>}
        <Button size="sm" icon={<Plus size={14} />} onClick={() => setAdding(true)}>{t("Add apps")}</Button>
        <Button size="sm" variant="primary" disabled={!dirty} loading={save.isPending} onClick={() => save.mutate()}>{t("Save")}</Button>
      </>}>
        <p className="mb-3 text-[12.5px] text-muted">{t("These apps appear on the TV's home screen, under the films, photos and music of the NAS, in this order. Drag an app by its handle to move it.")}</p>
        {dirty && <div className="mb-3"><Notice>{t("Changes not saved yet: the TV still shows the previous row.")}</Notice></div>}
        <RowList row={row} app={app} widevine={wv.installed} accounts={accounts} canLaunch={!dirty}
          onMove={(from, to) => setEdit(moveEntry(row, from, to))}
          onSet={set}
          onRemove={(i) => setEdit(row.filter((_, k) => k !== i))}
          onLaunch={(id) => launch.mutate(id)} />
        {nativeWanted.map((c) => <div key={c} className="mt-3"><InstallComponent component={c} text={c === "kodi" ? t("Kodi is not installed yet (about 100 MB from Debian).") : t("RetroArch is not installed yet (about 60 MB from Debian, with free emulators for old consoles; the games are your own files).")} /></div>)}
        {!d.xdotool && <div className="mt-3"><InstallComponent component="tv" text={t("The TV remote drives the apps once the TV remote and accessories component is installed (small download).")} /></div>}
        <ErrorBox error={save.error ?? launch.error} />
      </Card>

      {d.updates && (
        <Card title={t("List of apps")}>
          <div className="space-y-2">
            <Switch checked={d.updates.auto} disabled={auto.isPending} onChange={(v) => auto.mutate(v)} label={t("Update the app list automatically")}
              hint={t("Every day, the NAS fetches the newest list of apps from the StrataOS website, signed by StrataOS and checked before use; new services appear in the TV's store without waiting for a StrataOS update.")} />
            <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
              <span className="text-muted">{d.updates.source === "downloaded" ? t("{0} apps, list updated on {1}", d.updates.apps, dateTime(d.updates.updated ?? "")) : t("{0} apps, list of this StrataOS version", d.updates.apps)}</span>
              {d.updates.checked && <span className="text-muted">· {t("last check {0}", dateTime(d.updates.checked))}</span>}
              <div className="flex-1" />
              <Button size="sm" loading={check.isPending} onClick={() => check.mutate()}>{t("Check for new apps")}</Button>
            </div>
            {d.updates.error && <Notice tone="warn">{srv(d.updates.error)}</Notice>}
          </div>
        </Card>
      )}

      <Card title={<span className="flex items-center gap-2"><ShieldCheck size={16} /> {t("Protected video (Widevine)")}</span>} actions={<>
        {wv.installed ? <Badge tone="ok" dot>{t("On, version {0}", wv.version)}</Badge> : <Badge>{t("Off")}</Badge>}
        {wv.method && !wv.installed && <Button size="sm" variant="primary" loading={widevine.isPending} onClick={() => widevine.mutate()}>{t("Turn on protected video")}</Button>}
        {wv.installed && <Button size="sm" variant="ghost" className="text-danger" loading={unWidevine.isPending}
          onClick={async () => (await confirm({ title: t("Remove protected video?"), text: t("Netflix, Prime Video, Disney+ and similar services will no longer play on the TV."), danger: true })) && unWidevine.mutate()}>{t("Remove")}</Button>}
      </>}>
        <div className="space-y-2">
          <p className="text-[12.5px] text-muted">{t("Netflix, Prime Video, Disney+, Crunchyroll and France.tv only play protected video. It needs Google's Widevine module, which StrataOS does not include: turning it on downloads it from Google onto the NAS. Honest limit: in a browser on Linux, these services play at 720p at most (sometimes less), never in 4K.")}</p>
          {!wv.method && <Notice tone="warn">{t("Google offers no Widevine for this NAS ({0}): protected services cannot play on its TV. YouTube, Twitch, Arte and the media servers work.", d.arch)}</Notice>}
          {wv.method === "apt" && !wv.installed && <p className="text-[12px] text-muted">{t("On this Raspberry Pi, the module comes from the Raspberry Pi archive (libwidevinecdm0).")}</p>}
          {d.browser === "firefox" && <p className="text-[12px] text-muted">{t("Firefox downloads its own copy from Google the first time a service asks for it.")}</p>}
          {wv.installed && wv.method === "google" && (
            <div className="flex flex-wrap items-center gap-2 text-[12px] text-muted">
              <span>{t("Checked every week: a newer version from Google replaces it by itself, checked like the first download.")}</span>
              {d.updates?.widevine?.checked && <span>{t("Last check {0}.", dateTime(d.updates.widevine.checked))}</span>}
              <Button size="sm" variant="ghost" loading={wvCheck.isPending} onClick={() => wvCheck.mutate()}>{t("Check now")}</Button>
            </div>
          )}
          {d.updates?.widevine?.error && wv.installed && <Notice tone="warn">{srv(d.updates.widevine.error)}</Notice>}
          <ErrorBox error={widevine.error ?? unWidevine.error ?? wvCheck.error} />
        </div>
      </Card>

      {(ui.data?.experimental !== false || d.android.enabled) && <Card title={t("Android apps (experimental)")}>
        <div className="space-y-3">
          <Switch checked={d.android.enabled} disabled={android.isPending} onChange={(v) => android.mutate(v)} label={t("Android apps (experimental)")}
            hint={t("Android (LineageOS, without Google apps) in Waydroid, with F-Droid and APK files of the NAS. It only runs while an Android app is on the TV. Netflix, Prime Video, Disney+ and similar usually refuse to run there (uncertified device): use their web apps above instead.")} />
          {d.android.enabled && (
            <>
              <div className="space-y-1">
                {d.android.checks.map((c) => (
                  <div key={c.id} className="flex items-center gap-2 text-[12.5px]">
                    {c.ok ? <CheckCircle2 size={14} className="text-ok" /> : <XCircle size={14} className={c.id === "gpu" ? "text-muted" : "text-danger"} />}
                    {waydroidLabel(c)}
                  </div>
                ))}
              </div>
              {d.android.refusal && <Notice tone="warn">{d.android.refusal}</Notice>}
              {d.android.hardware && !d.android.ready && <InstallComponent component="android" text={t("Installs Waydroid and downloads Android without Google apps (about 1 GB).")} />}
              {d.android.ready && (
                <div className="flex flex-wrap items-end gap-2">
                  <Field label={t("Install an APK file of the NAS")} hint={t("Installed the next time Android starts on the TV, then shown in the list of apps to add.")}>
                    <Input className="mono w-80" value={apk} placeholder="/srv/strata/main/Downloads/app.apk" onChange={(e) => setApk(e.target.value)} />
                  </Field>
                  <Button loading={queue.isPending} disabled={!apk.trim()} onClick={() => queue.mutate()}>{t("Install")}</Button>
                </div>
              )}
            </>
          )}
          <ErrorBox error={android.error ?? queue.error} />
        </div>
      </Card>}
      {adding && <CatalogModal all={all} row={row} widevine={wv.installed} android={d.android.enabled}
        onAdd={(id) => setEdit([...row, { id, hidden: [], server: "" }])}
        onRemove={(id) => setEdit(row.filter((r) => r.id !== id))}
        onClose={() => setAdding(false)} />}
    </div>
  );
}

/** The row: drag by the handle (pointer events: HTML drag and drop does
 *  not reach the page in every webview), or the arrows. */
function RowList({ row, app, widevine, accounts, canLaunch, onMove, onSet, onRemove, onLaunch }: {
  row: RowEntry[]; app: (id: string) => TvApp | undefined; widevine: boolean; accounts: { username: string }[]; canLaunch: boolean;
  onMove: (from: number, to: number) => void; onSet: (i: number, e: Partial<RowEntry>) => void; onRemove: (i: number) => void; onLaunch: (id: string) => void;
}) {
  const refs = useRef<(HTMLDivElement | null)[]>([]);
  const [drag, setDrag] = useState<{ from: number; over: number } | null>(null);
  const overIndex = (y: number) => {
    let idx = row.length - 1;
    for (let i = 0; i < row.length; i++) {
      const r = refs.current[i]?.getBoundingClientRect();
      if (r && y < r.top + r.height / 2) { idx = i; break; }
    }
    return idx;
  };
  if (!row.length) return <Empty icon={<LayoutGrid />} title={t("No app on the TV home screen.")} text={t("Add apps from the TV catalog: streaming services, TV channels, media servers, Kodi…")} />;
  return (
    <div className="space-y-2">
      {row.map((e, i) => {
        const a = app(e.id);
        if (!a) return null;
        const target = drag && drag.over === i && drag.from !== i;
        return (
          <div key={e.id} ref={(el) => { refs.current[i] = el; }}
            className={cx("rounded-lg bg-panel-2 px-3 py-2.5 transition", drag?.from === i && "opacity-50", target && (drag!.from < i ? "border-b-2 border-accent" : "border-t-2 border-accent"))}>
            <div className="flex flex-wrap items-center gap-3">
              <span role="button" tabIndex={-1} aria-label={t("Drag to move")} title={t("Drag to move")}
                className="cursor-grab touch-none text-muted active:cursor-grabbing"
                onPointerDown={(ev) => { ev.currentTarget.setPointerCapture(ev.pointerId); setDrag({ from: i, over: i }); }}
                onPointerMove={(ev) => { if (drag) { const o = overIndex(ev.clientY); if (o !== drag.over) setDrag({ ...drag, over: o }); } }}
                onPointerUp={() => { if (drag) onMove(drag.from, drag.over); setDrag(null); }}
                onPointerCancel={() => setDrag(null)}>
                <GripVertical size={16} />
              </span>
              <AppTile app={a} small />
              <div className="min-w-0 flex-1">
                <div className="text-[13px] font-medium">{a.name}</div>
                <AppBadges a={a} widevine={widevine} />
              </div>
              {canLaunch && !a.missing && <Button size="sm" variant="ghost" icon={<Play size={13} />} title={t("Open on the TV")} onClick={() => onLaunch(a.id)}>{t("Open on the TV")}</Button>}
              <IconButton title={t("Move up")} disabled={i === 0} onClick={() => onMove(i, i - 1)}><ArrowUp size={15} /></IconButton>
              <IconButton title={t("Move down")} disabled={i === row.length - 1} onClick={() => onMove(i, i + 1)}><ArrowDown size={15} /></IconButton>
              <IconButton title={t("Remove from the row")} onClick={() => onRemove(i)}><Trash2 size={15} /></IconButton>
            </div>
            {appNotes(a).length > 0 && <div className="mt-1.5 space-y-0.5 pl-7 text-[11.5px] text-muted">{appNotes(a).map((n) => <p key={n}>{n}</p>)}</div>}
            {a.kind === "server" && !a.local && (
              <Field label={t("Server address")} className="mt-2 pl-7" hint={e.id === "plex" ? t("Empty: Plex's own web app, which finds your servers once signed in.") : t("The NAS does not run this server: enter its address once.")}>
                <Input className="mono max-w-80" value={e.server} placeholder="http://192.0.2.20:8096" onChange={(ev) => onSet(i, { server: ev.target.value })} />
              </Field>
            )}
            {accounts.length > 1 && (
              <div className="mt-2 flex flex-wrap items-center gap-3 pl-7 text-[12px]">
                <span className="text-muted">{t("Shown for")}</span>
                {accounts.map((u) => (
                  <label key={u.username} className="flex items-center gap-1.5">
                    <input type="checkbox" checked={!e.hidden.includes(u.username)}
                      onChange={(ev) => onSet(i, { hidden: ev.target.checked ? e.hidden.filter((x) => x !== u.username) : [...e.hidden, u.username] })} />
                    {u.username}
                  </label>
                ))}
              </div>
            )}
          </div>
        );
      })}
      <p className="text-[12px] text-muted">{t("The TV shows the apps of the account chosen for it (HDMI output). Unticking an account hides the app when the TV shows that account's library.")}</p>
    </div>
  );
}

const fold = (s: string) => s.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase();

/** The TV catalog: sections in the store's order, the services of the
 *  NAS's country first and the others under "Other countries"; search. */
export function catalogSections(all: TvApp[], query: string, filter: string, android: boolean): { key: string; title: string; apps: TvApp[] }[] {
  const q = fold(query.trim());
  const shown = all.filter((a) => (a.kind !== "android" || android) && (!q || fold(a.name).includes(q))
    && (filter === "all" || (filter === "other" ? a.other : a.group === filter && !a.other)));
  const out: { key: string; title: string; apps: TvApp[] }[] = [];
  for (const g of tvGroups) {
    const apps = shown.filter((a) => a.group === g && !a.other);
    if (apps.length) out.push({ key: g, title: groupLabel(g), apps });
  }
  const other = shown.filter((a) => a.other);
  if (other.length) out.push({ key: "other", title: t("Other countries"), apps: other });
  return out;
}

function CatalogModal({ all, row, widevine, android, onAdd, onRemove, onClose }: {
  all: TvApp[]; row: RowEntry[]; widevine: boolean; android: boolean; onAdd: (id: string) => void; onRemove: (id: string) => void; onClose: () => void;
}) {
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("all");
  const sections = catalogSections(all, query, filter, android);
  const chips = ["all", ...tvGroups.filter((g) => all.some((a) => a.group === g && !a.other && (g !== "android" || android))), ...(all.some((a) => a.other) ? ["other"] : [])];
  const inRow = new Set(row.map((r) => r.id));
  return (
    <Modal open wide="xl" onClose={onClose} title={t("Add apps to the TV")} footer={<Button variant="primary" onClick={onClose}>{t("Done")}</Button>}>
      <div className="space-y-3">
        <p className="text-[12.5px] text-muted">{t("Added apps appear on the TV once the row is saved. Services of this NAS's country come first.")}</p>
        <div className="relative max-w-[340px]">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
          <Input autoFocus value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("Search")} className="!pl-8" />
        </div>
        <div className="flex flex-wrap gap-1.5">
          {chips.map((c) => (
            <button key={c} type="button" onClick={() => setFilter(c)}
              className={cx("rounded-full border px-3 py-1 text-[12.5px]", filter === c ? "border-accent bg-accent/10 text-accent" : "border-line hover:bg-panel-2")}>
              {c === "all" ? t("All") : c === "other" ? t("Other countries") : groupLabel(c)}
            </button>
          ))}
        </div>
        {!sections.length && <p className="py-6 text-center text-[13px] text-muted">{t("No app matches.")}</p>}
        {sections.map((s) => (
          <Section key={s.key} title={s.title}>
            <div className="grid gap-2 sm:grid-cols-2">
              {s.apps.map((a) => (
                <div key={a.id} className="flex items-start gap-3 rounded-lg border border-line p-2.5">
                  <AppTile app={a} small />
                  <div className="min-w-0 flex-1">
                    <div className="text-[13px] font-medium">{a.name}</div>
                    <AppBadges a={a} widevine={widevine} />
                    {a.drm && !widevine && <p className="mt-1 text-[11.5px] text-muted">{t("Needs protected video (Widevine), which is off: turn it on below the row, or it may not play.")}</p>}
                    {appNotes(a).map((n) => <p key={n} className="mt-1 text-[11.5px] text-muted">{n}</p>)}
                  </div>
                  {inRow.has(a.id)
                    ? <Button size="sm" variant="ghost" icon={<Check size={13} />} title={t("Remove from the row")} onClick={() => onRemove(a.id)}>{t("Added")}</Button>
                    : <Button size="sm" icon={<Plus size={13} />} disabled={row.length >= 40} onClick={() => onAdd(a.id)}>{t("Add")}</Button>}
                </div>
              ))}
            </div>
          </Section>
        ))}
      </div>
    </Modal>
  );
}
