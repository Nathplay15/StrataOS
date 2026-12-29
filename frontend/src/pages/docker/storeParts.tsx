import { useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Download, Power, PowerOff, Sparkles, Trash2, X } from "lucide-react";
import { api } from "../../lib/api";
import { bytes } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { useAction } from "../../lib/hooks";
import type { SystemInfo } from "../../lib/types";
import { usePrefs, useSavePrefs } from "../../lib/appearance";
import { AppLink } from "../../components/AppLink";
import { ConfirmPassword } from "../../components/ConfirmPassword";
import { ComponentUninstallModal } from "../../components/Uninstall";
import { RowMenu } from "../../components/RowMenu";
import { Badge, Button, Card, Checkbox, ErrorBox, MenuItem, Modal, Progress, useUI } from "../../components/ui";
import { revealElement } from "../../lib/intent";
import { STRATA_APPS, type StrataApp } from "../../lib/strataApps";
import { desktopShortcut } from "./appSettings";
import { SHELVES } from "./appKinds";
import { RECOMMENDED, strataState, type BuiltinState, type StoreState } from "./storeState";

export { strataState, type BuiltinState, type StoreState };

// The store side of StrataOS's own apps (App Center, 0.26): each app is a
// store item with a state and one main button.
//   system     the core of the NAS: Open, "Built in", never uninstalled;
//   available  not installed: Install (or Set up on its page);
//   installed  Open, and "…" with Turn off and Uninstall;
//   disabled   installed but turned off: Turn on, and "…" with Uninstall.
// The apps of GET /api/store/builtin are installed in an instant (a part of
// StrataOS); the components are Debian packages installed and uninstalled
// as tasks (Task Center); the others are set up from their own page.

/** The state of StrataOS's apps that the App Center installs itself. */
export function useBuiltinStates() {
  const q = useQuery({ queryKey: ["store-builtin"], queryFn: () => api.get<BuiltinState[]>("/api/store/builtin") });
  const map = new Map((q.data ?? []).map((b) => [b.id, b]));
  return { map, loading: q.isLoading };
}

/** After an install: the new app on the desktop, or not (App Center settings). */
function useDesktopShortcut() {
  const prefs = usePrefs();
  const save = useSavePrefs();
  return (id: string) => {
    const hidden = prefs.data?.hidden ?? [];
    const want = desktopShortcut();
    if (want && hidden.includes(id)) return save({ hidden: hidden.filter((x) => x !== id) }).catch(() => {});
    if (!want && !hidden.includes(id)) return save({ hidden: [...hidden, id] }).catch(() => {});
  };
}

/** Installs (or turns on) StrataOS apps of the store, one after the other. */
export function useInstallBuiltin() {
  const qc = useQueryClient();
  const shortcut = useDesktopShortcut();
  return async (id: string) => {
    await api.post(`/api/store/builtin/${id}/install`);
    await shortcut(id);
    await Promise.all([qc.invalidateQueries({ queryKey: ["store-builtin"] }), qc.invalidateQueries({ queryKey: ["ui"] }), qc.invalidateQueries({ queryKey: ["me"] })]);
  };
}

export const BuiltInChip = () => <span className="mr-auto flex items-center gap-1 text-muted text-[12.5px]" data-store-state="system"><Check size={14} /> {tr("Built in")}</span>;
const InstalledChip = () => <span className="mr-auto flex items-center gap-1 text-ok text-[12.5px]" data-store-state="installed"><Check size={14} /> {" "}{tr("Installed")}</span>;
const OffChip = () => <span className="mr-auto flex items-center gap-1 text-warn text-[12.5px]" data-store-state="disabled"><PowerOff size={14} /> {tr("Disabled")}</span>;

/** The Open button of a StrataOS app (its page; a hash shows a card of it). */
function OpenButton({ app, primary = true, label }: { app: StrataApp; primary?: boolean; label?: string }) {
  if (!app.open) return null;
  return <span onClick={() => app.hash && revealElement(app.hash)}><AppLink to={app.open}><Button size="sm" variant={primary ? "primary" : undefined}>{label ?? tr("Open")}</Button></AppLink></span>;
}

/** The buttons of a StrataOS app in the store: its state and main button, and "…". */
export function StrataActions({ app, state, builtin }: { app: StrataApp; state: StoreState; builtin?: BuiltinState }) {
  const install = useInstallBuiltin();
  const { toast } = useUI();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState(false);
  const comp = useAction(() => api.post(`/api/system/components/${app.component}/install`));
  const toggle = async (on: boolean) => {
    setBusy(true);
    try {
      await api.post(`/api/store/builtin/${app.id}/${on ? "enable" : "disable"}`);
      await Promise.all([qc.invalidateQueries({ queryKey: ["store-builtin"] }), qc.invalidateQueries({ queryKey: ["ui"] })]);
      toast(on ? tr("{0} is on again", app.name) : tr("{0} is disabled: kept installed, out of the menus", app.name));
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy(false);
    }
  };
  const doInstall = async () => {
    setBusy(true);
    try {
      await install(app.id);
      toast(tr("{0} is installed", app.name));
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy(false);
    }
  };
  const menu = (items: ReactNode) => <RowMenu name={app.name}>{items}</RowMenu>;
  const uninstall = <MenuItem icon={<Trash2 size={14} />} danger onClick={() => setRemoving(true)} data-store-uninstall>{tr("Uninstall")}</MenuItem>;
  let body: ReactNode;
  if (state === "system") body = <><BuiltInChip /><OpenButton app={app} /></>;
  else if (builtin) {
    body = state === "available" ? <Button size="sm" variant="primary" icon={<Download size={13} />} loading={busy} onClick={doInstall} data-store-install>{tr("Install")}</Button>
      : state === "disabled" ? <><OffChip /><Button size="sm" variant="primary" icon={<Power size={13} />} loading={busy} onClick={() => toggle(true)} data-store-enable>{tr("Enable")}</Button>{menu(uninstall)}</>
      : <><InstalledChip /><OpenButton app={app} />{menu(<><MenuItem icon={<PowerOff size={14} />} onClick={() => toggle(false)} data-store-disable>{tr("Disable")}</MenuItem>{uninstall}</>)}</>;
  } else if (state === "available") {
    // Set up on its own page (media servers, mail…), or a component installed here.
    body = app.setup || !app.component ? <OpenButton app={app} label={tr("Set up")} />
      : <Button size="sm" variant="primary" icon={<Download size={13} />} loading={comp.isPending} onClick={() => comp.mutate()} data-store-install>{tr("Install")}</Button>;
  } else {
    body = <><InstalledChip /><OpenButton app={app} />{app.component && menu(uninstall)}</>;
  }
  return <>
    {body}
    {removing && (builtin ? <BuiltinUninstallModal app={app} state={builtin} onClose={() => setRemoving(false)} />
      : app.component ? <ComponentUninstallModal id={app.component} label={app.name} onClose={() => setRemoving(false)} /> : null)}
  </>;
}

/** Uninstalls one of StrataOS's apps: what goes away, and its data kept or deleted (password asked again). */
export function BuiltinUninstallModal({ app, state, onClose }: { app: StrataApp; state: BuiltinState; onClose: () => void }) {
  const [deleteData, setDeleteData] = useState(false);
  const [password, setPassword] = useState("");
  const qc = useQueryClient();
  const { toast } = useUI();
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.post(`/api/store/builtin/${app.id}/uninstall`, { deleteData, password });
      await Promise.all([qc.invalidateQueries({ queryKey: ["store-builtin"] }), qc.invalidateQueries({ queryKey: ["ui"] }), qc.invalidateQueries({ queryKey: ["me"] }), qc.invalidateQueries({ queryKey: ["desktop-prefs"] })]);
      toast(deleteData ? tr("{0} is uninstalled, its data deleted", app.name) : tr("{0} is uninstalled, its data kept", app.name));
      onClose();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const goes = [
    tr("Its icon in the menus, the launcher, the desktop and the search, for every account"),
    tr("Its widgets on the desktops"),
    tr("Its reminders and background work"),
    tr("Its pages and its access from the phone and TV apps"),
  ];
  return (
    <Modal open onClose={onClose} title={tr("Uninstall {0}", app.name)} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="danger" loading={busy} onClick={run} data-store-confirm>{deleteData ? tr("Uninstall and delete the data") : tr("Uninstall")}</Button>
    </>}>
      <div className="space-y-4 text-[13px]" data-store-uninstall-dialog>
        <div>
          <div className="mb-1 font-medium">{tr("What goes away")}</div>
          <ul className="list-disc space-y-0.5 pl-5 text-muted">{goes.map((g) => <li key={g}>{g}</li>)}</ul>
        </div>
        <p className="text-muted">{tr("You can install it again at any time from the App Center.")}</p>
        <div className="rounded-xl border border-line p-3">
          <Checkbox checked={deleteData} disabled={state.data.length === 0 && !app.stores} onChange={setDeleteData} label={tr("Also delete its data")} />
          {state.data.length === 0 ? <p className="mt-1 text-[12.5px] text-muted">{app.stores ?? tr("This app keeps no data of its own.")}</p> : (
            <>
              <p className="mt-1 text-[12.5px] text-muted">{deleteData ? tr("These will be deleted permanently ({0}):", bytes(state.size)) : tr("Kept (installing it again finds them):")}</p>
              <ul className={"mono mt-1 list-disc pl-5 text-[12px]" + (deleteData ? " text-danger" : " text-muted")}>{state.data.map((d) => <li key={d}>{d}</li>)}</ul>
            </>
          )}
          {deleteData && <div className="mt-3"><ConfirmPassword value={password} onChange={setPassword} /></div>}
        </div>
        <ErrorBox error={error} />
      </div>
    </Modal>
  );
}

/** The facts of a StrataOS app on its details page. */
export function strataStats(app: StrataApp, state: StoreState, builtin: BuiltinState | undefined, version: string | undefined): { label: string; value: ReactNode }[] {
  const shelf = SHELVES.find((s) => s.id === app.category)?.label;
  const ownProject: Record<string, string> = { jellyfin: "Jellyfin", plex: "Plex Inc.", syncthing: "Syncthing", kodi: "Kodi", retroarch: "Libretro", android: "Waydroid", flathub: "Flathub" };
  return [
    { label: tr("Current version"), value: app.kind === "builtin" ? (version ?? "—") : tr("Debian package") },
    { label: tr("Size"), value: builtin && builtin.size > 0 ? bytes(builtin.size) : "—" },
    { label: tr("Developer"), value: ownProject[app.id] ?? "StrataOS" },
    { label: tr("License"), value: app.license ?? (app.kind === "builtin" ? "GPL-3.0" : "—") },
    { label: tr("Install location"), value: state === "available" ? "—" : tr("Internal storage") },
    ...(shelf ? [{ label: tr("Category"), value: shelf }] : []),
  ];
}

/** The StrataOS version (details pages). */
export function useStrataVersion(): string | undefined {
  return useQuery({ queryKey: ["sysinfo"], queryFn: () => api.get<SystemInfo>("/api/system/info"), staleTime: 60000 }).data?.version;
}

/** What a StrataOS app keeps and where (details page). */
export function StrataStores({ app, builtin }: { app: StrataApp; builtin?: BuiltinState }) {
  if (app.system) return <>{tr("Part of the system: its settings are kept with those of the NAS.")}</>;
  return (
    <div className="space-y-1">
      {app.stores && <p>{app.stores}</p>}
      {builtin && builtin.data.length > 0 && <>
        <p>{tr("Its own data, on the system disk of the NAS ({0}):", bytes(builtin.size))}</p>
        <ul className="mono list-disc pl-5 text-[12px]">{builtin.data.map((d) => <li key={d}>{d}</li>)}</ul>
      </>}
      {builtin && builtin.data.length === 0 && !app.stores && <p>{tr("Its settings, with those of the NAS.")}</p>}
      {!builtin && !app.stores && <p>{tr("Its programs and settings on the system of the NAS; uninstalling asks whether to delete its data.")}</p>}
    </div>
  );
}

const BANNER_OFF = "strata-store-banner-off";

/** "Recommended to start": the everyday apps in one click, with progress; dismissible. */
export function RecommendedBanner({ builtin }: { builtin: Map<string, BuiltinState> }) {
  const [off, setOff] = useState(() => { try { return localStorage.getItem(BANNER_OFF) === "1"; } catch { return false; } });
  const install = useInstallBuiltin();
  const { toast } = useUI();
  const [done, setDone] = useState<number | null>(null);
  const missing = RECOMMENDED.filter((id) => builtin.get(id) && !builtin.get(id)!.installed);
  const apps = RECOMMENDED.map((id) => STRATA_APPS.find((a) => a.id === id)!).filter(Boolean);
  if (off || (missing.length === 0 && done === null) || builtin.size === 0) return null;
  const dismiss = () => { try { localStorage.setItem(BANNER_OFF, "1"); } catch { /* private mode */ } setOff(true); };
  const run = async () => {
    const list = [...missing];
    setDone(0);
    for (let i = 0; i < list.length; i++) {
      try {
        await install(list[i]);
      } catch (e) {
        toast((e as Error).message, "error");
      }
      setDone(i + 1);
    }
    toast(tr("The recommended apps are installed"));
    setTimeout(() => setDone(null), 1500);
  };
  const total = done === null ? missing.length : Math.max(missing.length, done);
  return (
    <Card className="relative overflow-hidden bg-gradient-to-br from-accent-soft to-transparent" data-store-recommended>
      <button type="button" className="absolute right-2 top-2 rounded-full p-1 text-muted hover:bg-panel-2 hover:text-fg" aria-label={tr("Hide this suggestion")} onClick={dismiss}><X size={15} /></button>
      <div className="flex flex-wrap items-center gap-4 pr-6">
        <Sparkles size={26} className="shrink-0 text-accent" />
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{tr("Recommended to start")}</h2>
          <p className="text-muted text-[12.5px]">{tr("The apps most families use every day: {0}.", apps.map((a) => a.name).join(", "))}</p>
          <div className="mt-2 flex -space-x-1.5">{apps.map((a) => { const I = a.icon; return <span key={a.id} title={a.name} className="flex h-7 w-7 items-center justify-center rounded-lg border-2 border-panel text-white" style={{ background: `linear-gradient(145deg, ${a.colors[0]}, ${a.colors[1]})` }}><I size={14} /></span>; })}</div>
        </div>
        {done === null ? (
          <Button variant="primary" icon={<Download size={15} />} onClick={run} data-store-recommended-install>{tr("Install ({0})", missing.length)}</Button>
        ) : (
          <div className="w-48" role="status">
            <div className="mb-1 text-[12.5px] text-muted">{tr("{0} of {1} installed", done, total)}</div>
            <Progress value={total ? (done * 100) / total : 100} />
          </div>
        )}
      </div>
    </Card>
  );
}

/** The state badges of a catalog app (details page). */
export function StateBadge({ state }: { state: StoreState }) {
  if (state === "system") return <Badge>{tr("Built in")}</Badge>;
  if (state === "disabled") return <Badge tone="warn">{tr("Disabled")}</Badge>;
  if (state === "installed") return <Badge tone="ok">{tr("Installed")}</Badge>;
  return null;
}

/** The "…" of an installed catalog app: Uninstall. */
export function CatalogMenu({ name, onUninstall }: { name: string; onUninstall: () => void }) {
  return <RowMenu name={name}><MenuItem icon={<Trash2 size={14} />} danger onClick={onUninstall} data-store-uninstall>{tr("Uninstall")}</MenuItem></RowMenu>;
}
