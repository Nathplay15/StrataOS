import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { AppWindow, ArrowDownToLine, ArrowUpCircle, Box, Check, CheckCircle2, Code2, Cpu, Download, Edit3, ExternalLink, FilePlus2, Film, FolderSync, Home, Info, LayoutGrid, Library, RefreshCw, Search, Settings, Star, Trash2, Users, Wrench } from "lucide-react";
import { AppLink } from "../../components/AppLink";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { App, AppStoreData, CustomApp, CustomAppEntry } from "../../lib/types";
import { ago, bytes, cx } from "../../lib/format";
import { Badge, Button, Card, Empty, ErrorBox, Field, Health, IconButton, Input, Modal, Notice, PageHeader, Select, SideNav, Spinner, Switch, Tabs, useUI, type SideNavItem } from "../../components/ui";
import { AppPathField, confirmSystemDisk, isMedia, NoVolumeNotice, useAppPlaces } from "./appPaths";
import { chosenVolume, onVolume, useAppCenterSettings, type AppCenterSettings } from "./appSettings";
import { AppsPlace, DockerMoveDialog } from "./DockerDataMove";
import { DockerGuard } from "./Containers";
import { tr } from "../../lib/i18n";
import { shown, simpleMode, useUILevel } from "../../lib/uilevel";
import { AppDetailsPage, ESSENTIALS, KindBadge, LicenseBadge, SHELVES, kindLabel, kindMatches, shelfOf, type KindFilter } from "./appKinds";
import { CatalogMenu, RecommendedBanner, StateBadge, StrataActions, StrataStores, strataState, strataStats, useBuiltinStates, useStrataVersion } from "./storeParts";
import { STRATA_APPS, type StrataApp } from "../../lib/strataApps";
import { ExperimentalBadge } from "../../components/Experimental";
import { AppUninstallModal } from "../../components/Uninstall";
import { AppSSOButton } from "../../components/AppSSO";
import { AppGPUButton } from "../system/GPU";
import { UpdateBadge, UpdatesBar, useApplyUpdate, useDockerUpdates } from "./updates";
import { ExposureBadge, ExposureButton, exposureUrl } from "./Exposure";
import { CommunityCards, CommunityInstallModal, CommunityUpdateModal, SourcesModal, useCommunity, type CommunityApp, type CommunityInstalled } from "./Community";

/** The StrataOS app that replaces a catalog app (its card opens the app's page). */
const builtinFor = (id: string) => STRATA_APPS.find((b) => b.catalog === id && b.open);

function randomSecret(length = 18) {
  const a = new Uint8Array(length);
  crypto.getRandomValues(a);
  return Array.from(a, (b) => "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"[b % 57]).join("");
}

function AppIcon({ app, size = 48 }: { app: { name: string; icon?: string }; size?: number }) {
  const [err, setErr] = useState(false);
  return err || !app.icon ? (
    <div className="flex shrink-0 items-center justify-center rounded-xl bg-gradient-to-br from-accent to-accent-2 font-semibold text-white" style={{ width: size, height: size }}>{(app.name[0] ?? "?").toUpperCase()}</div>
  ) : (
    <img src={app.icon} alt="" referrerPolicy="no-referrer" onError={() => setErr(true)} className="shrink-0 rounded-xl bg-panel-2 p-1.5" style={{ width: size, height: size }} />
  );
}

function InstallModal({ app, linked, onClose }: { app: App; linked: Record<string, string>; onClose: () => void }) {
  const [name, setName] = useState(app.id);
  // Linked passwords stay on the server: left empty, filled in at install.
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(app.vars.map((v) => [v.key, v.key in linked ? linked[v.key] : v.type === "password" ? randomSecret(v.length || 18) : v.default])),
  );
  const [showCompose, setShowCompose] = useState(false);
  // What to know first (a password to change, a device to plug in…): its own step.
  const [step, setStep] = useState<"before" | "form">(app.before ? "before" : "form");
  const simple = simpleMode(useUILevel());
  const install = useAction(() => api.post(`/api/apps/${app.id}/install`, { name, values }), { onDone: onClose });
  const places = useAppPlaces();
  // The volume chosen in the App Center settings, once the volumes are known.
  const moved = useRef(false);
  useEffect(() => {
    if (moved.current || !places.loaded) return;
    moved.current = true;
    const vols = places.volumes.map((l) => l.path), chosen = chosenVolume();
    setValues((cur) => Object.fromEntries(Object.entries(cur).map(([k, x]) => {
      const v = app.vars.find((y) => y.key === k);
      return [k, v && v.type === "path" && !(k in linked) && !isMedia(v) && x === v.default ? onVolume(x, vols, chosen) : x];
    })));
  }, [places.loaded]);
  const { confirm } = useUI();
  const start = async () => {
    if (await confirmSystemDisk(app.vars.filter((v) => v.type === "path").map((v) => values[v.key] ?? ""), places, confirm)) install.mutate();
  };
  const hint = (v: App["vars"][number]) => {
    if (v.key in linked) return tr("Taken from the app it works with, already installed.");
    if (v.type === "path") return tr("Created automatically if it does not exist.");
    if (v.type === "device") return tr("Device of the adapter, preferably its stable name under /dev/serial/by-id/.");
    return undefined;
  };
  return (
    <Modal open onClose={onClose} title={<span className="flex items-center gap-3"><AppIcon app={app} size={30} />{tr("Install")}{" "}{app.name}</span>} wide footer={step === "before" ? <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" onClick={() => setStep("form")}>{tr("Continue")}</Button>
    </> : <>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={install.isPending} onClick={start}>{tr("Install")}</Button>
    </>}>
      {step === "before" ? (
        <div className="space-y-3" data-install-before>
          <h3 className="flex items-center gap-2 text-[14px] font-semibold"><Info size={16} className="text-accent" />{tr("Before installing")}</h3>
          <p className="text-[13.5px]">{tr(app.before ?? "")}</p>
          <p className="text-muted text-[12.5px]">{tr("You can install it now and do this afterwards.")}</p>
        </div>
      ) : (
      <div className="space-y-4">
        <p className="text-muted">{tr(app.description)}</p>
        <NoVolumeNotice places={places} />
        {!simple && <Field label={tr("Installation name (stack)")}><Input value={name} onChange={(e) => setName(e.target.value.toLowerCase())} /></Field>}
        <div className="grid gap-4 sm:grid-cols-2">
          {app.vars.map((v) => (
            <Field key={v.key} label={tr(v.label)} className={v.type === "path" || v.type === "device" ? "sm:col-span-2" : ""} hint={hint(v)}>
              {v.type === "path" && !(v.key in linked) ? <AppPathField v={v} value={values[v.key] ?? ""} onChange={(p) => setValues({ ...values, [v.key]: p })} places={places} /> : (
                <Input className={v.type !== "port" && v.type !== "text" ? "mono" : ""} value={values[v.key] ?? ""} placeholder={v.key in linked && v.type === "password" ? tr("(from the installed app)") : undefined} onChange={(e) => setValues({ ...values, [v.key]: e.target.value })} />
              )}
            </Field>
          ))}
        </div>
        {!simple && <button className="text-accent text-[12.5px]" onClick={() => setShowCompose(!showCompose)}>{showCompose ? tr("Hide") : tr("View")} {" "}{tr("the compose file")}</button>}
        {showCompose && !simple && <pre className="mono max-h-72 overflow-auto rounded-xl bg-[#0b0f1c] p-4 text-[#cbd3e6]">{app.compose}</pre>}
        <Notice>{simple ? tr("Once installed, the app starts with the NAS; its Open button appears here.") : tr("The application is deployed as a Compose stack: you can edit, update or delete it from \"Compose Stacks\".")}</Notice>
      </div>
      )}
    </Modal>
  );
}

const sampleCompose = `services:
  whoami:
    image: traefik/whoami:latest
    restart: unless-stopped
    ports:
      - "8099:80"
`;

function MetaFields({ meta, setMeta }: { meta: CustomApp; setMeta: (m: CustomApp) => void }) {
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <Field label={tr("Name")}><Input value={meta.name} onChange={(e) => setMeta({ ...meta, name: e.target.value })} /></Field>
      <Field label={tr("Web port")} hint={tr("Port of the NAS that the Open button uses (empty: no web interface).")}>
        <Input inputMode="numeric" value={meta.webPort || ""} onChange={(e) => setMeta({ ...meta, webPort: Number(e.target.value.replace(/\D/g, "")) || 0 })} />
      </Field>
      <Field label={tr("Icon address (optional)")} className="sm:col-span-2"><Input className="mono" placeholder="https://…/icon.svg" value={meta.icon ?? ""} onChange={(e) => setMeta({ ...meta, icon: e.target.value })} /></Field>
      <Field label={tr("Description (optional)")} className="sm:col-span-2"><Input value={meta.description ?? ""} onChange={(e) => setMeta({ ...meta, description: e.target.value })} /></Field>
    </div>
  );
}

/** Creates a custom app from a compose file. */
function CustomAppModal({ onClose }: { onClose: () => void }) {
  const [stack, setStack] = useState("");
  const [meta, setMeta] = useState<CustomApp>({ name: "", webPort: 0 });
  const [compose, setCompose] = useState(sampleCompose);
  const [env, setEnv] = useState("");
  const save = useAction(() => api.post("/api/apps/custom", { stack, compose, env, ...meta }), { onDone: onClose });
  return (
    <Modal open onClose={onClose} title={tr("Add a custom app")} wide="xl" footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!stack || !meta.name.trim()} onClick={() => save.mutate()}>{tr("Install")}</Button>
    </>}>
      <div className="space-y-4">
        <Field label={tr("Installation name (stack)")} hint={tr("lowercase letters, digits, - and _")}><Input value={stack} onChange={(e) => setStack(e.target.value.toLowerCase())} /></Field>
        <MetaFields meta={meta} setMeta={setMeta} />
        <Field label="compose.yaml"><textarea spellCheck={false} className="input mono h-[34vh] resize-y leading-relaxed" value={compose} onChange={(e) => setCompose(e.target.value)} /></Field>
        <Field label={tr(".env (optional)")}><textarea spellCheck={false} className="input mono h-20 resize-y" value={env} onChange={(e) => setEnv(e.target.value)} /></Field>
        <ErrorBox error={save.error} />
        <Notice>{tr("The compose file is checked like a stack's, then deployed. Containers run with the rights you give them: only use files you trust.")}</Notice>
      </div>
    </Modal>
  );
}

/** Edits the App Center metadata of a stack (also turns a plain stack into a custom app). */
export function CustomMetaModal({ stack, initial, onClose }: { stack: string; initial?: CustomApp; onClose: () => void }) {
  const [meta, setMeta] = useState<CustomApp>(initial ?? { name: stack, webPort: 0 });
  const save = useAction(() => api.put(`/api/apps/custom/${stack}`, meta), { success: tr("App saved"), onDone: onClose });
  const unlink = useAction(() => api.del(`/api/apps/custom/${stack}`), { success: tr("Removed from My apps"), onDone: onClose });
  return (
    <Modal open onClose={onClose} title={initial ? tr("App {0}", initial.name) : tr("Add stack {0} to My apps", stack)} wide footer={<>
      {initial && <Button variant="ghost" className="mr-auto" loading={unlink.isPending} onClick={() => unlink.mutate()}>{tr("Remove from My apps (keep the stack)")}</Button>}
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" loading={save.isPending} disabled={!meta.name.trim()} onClick={() => save.mutate()}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-4">
        <MetaFields meta={meta} setMeta={setMeta} />
        <ErrorBox error={save.error} />
      </div>
    </Modal>
  );
}

/** The catalog needs the app engine (StrataOS's own apps do not). Simple
 *  mode: without the engine's name. "quiet": nothing when the engine is
 *  missing (the first catalog section already offers to install it). */
function AppsGuard({ simple, quiet, children }: { simple: boolean; quiet?: boolean; children: ReactNode }) {
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<{ available: boolean; error?: string }>("/api/docker/info"), staleTime: 30000 });
  const install = useAction(() => api.post("/api/system/components/docker/install"));
  if (quiet) return info.data?.available ? <>{children}</> : null;
  if (!simple) return <DockerGuard>{children}</DockerGuard>;
  if (info.isLoading) return <Spinner />;
  if (!info.data?.available) return (
    <Card>
      <Empty icon={<Box />} title={tr("The app engine is not installed yet")} text={tr("Install it once to add apps like Jellyfin or Immich (about 5 minutes).")} action={<Button variant="primary" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install the app engine")}</Button>} />
    </Card>
  );
  return <>{children}</>;
}

function StrataIcon({ app, size = 48 }: { app: StrataApp; size?: number }) {
  const I = app.icon;
  return <div className="flex shrink-0 items-center justify-center rounded-xl text-white" style={{ width: size, height: size, background: `linear-gradient(145deg, ${app.colors[0]}, ${app.colors[1]})` }}><I size={size * 0.5} /></div>;
}

const Done = () => <span className="mr-auto flex items-center gap-1 text-ok text-[12.5px]"><Check size={14} /> {" "}{tr("Installed")}</span>;

/** A card of the grid: icon, name, badges, a short summary, then one row
 *  with the state and the main button. The details page has the rest. */
function AppCard({ icon, name, badges, summary, onDetails, footer, ...data }: { icon: ReactNode; name: string; badges: ReactNode; summary: string; onDetails?: () => void; footer: ReactNode } & { [k: `data-${string}`]: string | undefined }) {
  return (
    <Card pad={false} className="app-card flex flex-col" {...data}>
      <div className="flex flex-1 gap-4 p-4">
        {onDetails ? <button type="button" onClick={onDetails} aria-label={tr("Details of {0}", name)}>{icon}</button> : icon}
        <div className="min-w-0">
          {onDetails ? <button type="button" className="text-left font-semibold hover:underline" onClick={onDetails}>{name}</button> : <div className="font-semibold">{name}</div>}
          <span className="flex flex-wrap items-center gap-1.5">{badges}</span>
          <p className="mt-1.5 line-clamp-2 text-[12.5px] text-muted">{summary}</p>
        </div>
      </div>
      <div className="flex min-h-[48px] flex-wrap items-center justify-end gap-2 border-t border-line px-4 py-2">{footer}</div>
    </Card>
  );
}

function Heading({ icon, title, text }: { icon: ReactNode; title: string; text?: string }) {
  return (
    <div className="mb-3 mt-1 flex items-start gap-2">
      <span className="mt-0.5 text-accent">{icon}</span>
      <div><h2 className="text-[15px] font-semibold">{title}</h2>{text && <p className="text-muted text-[12.5px]">{text}</p>}</div>
    </div>
  );
}

/** The automatic updates of the apps (the containers' part of the NAS's
 *  automatic updates, applied in their maintenance window). */
function AutoUpdates() {
  type Auto = { containers: "" | "install"; hour: number; [k: string]: unknown };
  const auto = useQuery({ queryKey: ["updates-auto"], queryFn: () => api.get<Auto>("/api/system/updates/auto") });
  const save = useAction((on: boolean) => api.put("/api/system/updates/auto", { ...auto.data, containers: on ? "install" : "" }), { success: tr("Automatic update settings saved") });
  const updates = useDockerUpdates();
  const check = useAction(() => api.post("/api/docker/updates/check"));
  if (!auto.data) return <Spinner />;
  return (
    <div className="space-y-5" data-appcenter-autoupdates>
      <Switch checked={auto.data.containers === "install"} disabled={save.isPending} onChange={(v) => save.mutate(v)} label={tr("Update the apps automatically")}
        hint={tr("Every day in the quiet hours of the NAS (from {0}:00), the apps with a new version are updated; StrataOS's own apps follow the NAS's updates.", auto.data.hour)} />
      <div>
        <p className="text-muted text-[12.5px]">{tr("The NAS looks for app updates twice a day and tells you in the notifications.")}{" "}{updates.data?.checked ? tr("Updates checked {0}", ago(updates.data.checked)) : tr("Updates not checked yet")}</p>
        <Button size="sm" className="mt-2" icon={<RefreshCw size={13} />} loading={check.isPending || updates.data?.running} onClick={() => check.mutate()}>{tr("Check for updates")}</Button>
      </div>
    </div>
  );
}

/** App Center settings: defaults (kept in this browser) and automatic updates. */
function SettingsModal({ settings, onSave, onClose, onMove }: { settings: AppCenterSettings; onSave: (s: AppCenterSettings) => void; onClose: () => void; onMove: () => void }) {
  const [s, setS] = useState(settings);
  const [tab, setTab] = useState<"defaults" | "updates">("defaults");
  const places = useAppPlaces();
  return (
    <Modal open onClose={onClose} title={tr("App Center settings")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" onClick={() => { onSave(s); onClose(); }}>{tr("Save")}</Button>
    </>}>
      <div className="space-y-5" data-appcenter-settings>
        <Tabs tabs={[{ id: "defaults", label: tr("Defaults") }, { id: "updates", label: tr("Automatic updates") }]} value={tab} onChange={setTab} />
        {tab === "updates" ? <AutoUpdates /> : <>
          <Field label={tr("Default location for new apps")} hint={tr("Where an app keeps its own data when it is installed. You can still change it in each installation.")}>
            <Select value={s.volume} onChange={(e) => setS({ ...s, volume: e.target.value })}>
              <option value="">{tr("Automatic (the first data volume)")}</option>
              {places.volumes.map((v) => <option key={v.path} value={v.path}>{tr("{0} ({1} free)", v.label, bytes(v.free))}</option>)}
            </Select>
          </Field>
          <AppsPlace onMove={() => { onClose(); onMove(); }} />
          <Switch checked={s.shortcut} onChange={(v) => setS({ ...s, shortcut: v })} label={tr("Add a desktop icon after an install")} hint={tr("For StrataOS's own apps installed here.")} />
          <Switch checked={s.hideInstalled} onChange={(v) => setS({ ...s, hideInstalled: v })} label={tr("Hide installed apps")} hint={tr("Installed apps then show only under Installed.")} />
          <p className="text-muted text-[12px]">{tr("These settings are kept in this browser.")}</p>
        </>}
      </div>
    </Modal>
  );
}

const MY_APPS = "__mine";
const UPDATES = "__updates";
/** Shelves kept for the advanced features (simple mode). */
const EXPERT_SHELF = "expert";
const COMMUNITY = "__community";

const grid = "grid gap-4 @xl/list:grid-cols-2 @4xl/list:grid-cols-3 @6xl/list:grid-cols-4";

type Details = { app?: App; strata?: StrataApp; custom?: CustomAppEntry };

export default function AppStore() {
  const { data, isLoading } = useQuery({ queryKey: ["apps"], queryFn: () => api.get<AppStoreData>("/api/apps") });
  const comps = useQuery({ queryKey: ["components"], queryFn: () => api.get<Record<string, boolean>>("/api/system/components") });
  const builtin = useBuiltinStates();
  const version = useStrataVersion();
  const [cat, setCat] = useState("");
  const [kind, setKind] = useState<KindFilter>("");
  const [search, setSearch] = useState("");
  const [install, setInstall] = useState<App | null>(null);
  const [details, setDetails] = useState<Details | null>(null);
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<CustomAppEntry | null>(null);
  const community = useCommunity();
  const [communityInstall, setCommunityInstall] = useState<CommunityApp | null>(null);
  const [communityUpdate, setCommunityUpdate] = useState<CommunityInstalled | null>(null);
  const [sources, setSources] = useState(false);
  const [settings, saveSettings] = useAppCenterSettings();
  const [showSettings, setShowSettings] = useState(false);
  const [moveApps, setMoveApps] = useState(false);
  // Catalog texts are English in Go and translated here (custom apps keep their own text).
  // Simple mode: the App Center keeps to the everyday apps; the developer
  // and monitoring tools (and the expert buttons) wait for the advanced
  // features, installed apps always stay. Never the engine's name either.
  const ui = useUILevel();
  const simple = simpleMode(ui);
  const updates = useDockerUpdates();
  const update = useApplyUpdate();
  const hasUpdate = (stack?: string) => !!stack && !!updates.data?.stacks[stack];
  const offered = (a: App) => !simple || shelfOf(a.category) !== EXPERT_SHELF || !!data?.installed[a.id];
  // The state of each StrataOS app (system, available, installed, turned off).
  const stateOf = (a: StrataApp) => strataState(a, builtin.map, comps.data, (id) => !!data?.installed[id]);
  const strataOffered = (a: StrataApp) => {
    const st = stateOf(a);
    return st !== "available" || (shown(ui, a) && !(simple && a.category === EXPERT_SHELF));
  };
  const shelves = useMemo(() => {
    const used = new Set([...(data?.apps ?? []).filter(offered).map((a) => shelfOf(a.category)), ...STRATA_APPS.filter(strataOffered).map((a) => a.category ?? "other")]);
    return [...SHELVES.filter((x) => used.has(x.id)), ...(used.has("other") ? [{ id: "other", label: tr("Other"), categories: [] }] : [])];
  }, [data, simple, builtin.map, comps.data]);
  const q = search.toLowerCase();
  const match = (s: string) => !q || s.toLowerCase().includes(q);
  const containers = kindMatches(kind, "container");
  const mine = cat === MY_APPS || cat === UPDATES;
  // "Hide installed apps" (settings): the catalog shows what is left to install.
  const hidden = (installed: boolean) => settings.hideInstalled && installed && !mine;
  const custom = containers ? (data?.custom ?? []).filter((c) => (cat === "" || cat === MY_APPS || (cat === UPDATES && hasUpdate(c.stack))) && !hidden(true) && match(c.name + (c.description ?? ""))) : [];
  const showCommunity = containers && (cat === "" || cat === MY_APPS || cat === COMMUNITY);
  const inCat = (a: App) => cat === "" || shelfOf(a.category) === cat || (cat === MY_APPS && !!data?.installed[a.id]) || (cat === UPDATES && hasUpdate(data?.installed[a.id]));
  const matches = (data?.apps ?? []).filter((a) => containers && offered(a) && cat !== COMMUNITY && inCat(a) && !hidden(!!data?.installed[a.id]) && match([a.name, a.description, a.category, tr(a.description), tr(a.category)].join(" ")));
  // The first page (no shelf, no search): the essentials, then StrataOS's own apps, then the rest.
  const front = cat === "" && !q;
  const essentials = front ? ESSENTIALS.map((id) => matches.find((a) => a.id === id)).filter((a): a is App => !!a) : [];
  const apps = matches.filter((a) => !essentials.includes(a));
  // StrataOS's apps: the system ones under Installed and System (and in a search).
  const strataInCat = (a: StrataApp) => cat === "" ? !a.system || !!q : cat === MY_APPS ? stateOf(a) !== "available" : a.category === cat;
  const strata = STRATA_APPS.filter((a) => strataInCat(a) && kindMatches(kind, a.kind) && strataOffered(a) && !hidden(stateOf(a) !== "available" && !a.system) && match(a.name + " " + a.description));
  const [removing, setRemoving] = useState<{ stack: string; name: string } | null>(null);
  const host = location.hostname;
  const updateCount = [...Object.values(data?.installed ?? {}), ...(data?.custom ?? []).map((c) => c.stack)].filter(hasUpdate).length;
  const installedCount = Object.keys(data?.installed ?? {}).filter((id) => !builtinFor(id)).length + (data?.custom?.length ?? 0) + (community.data?.installed.length ?? 0)
    + STRATA_APPS.filter((a) => stateOf(a) !== "available").length;

  // The main button of a card: Open, Update, Install or Set up.
  const openButton = (stack: string, port: string | number | undefined, primary?: boolean) =>
    port ? <a href={exposureUrl(data?.exposure?.[stack], host, port)} target="_blank" rel="noreferrer"><Button size="sm" variant={primary ? "primary" : undefined} icon={<ExternalLink size={13} />}>{tr("Open")}</Button></a> : null;
  const portOf = (a: App) => (a.webPort ? data?.ports[a.id] ?? a.vars.find((v) => v.key === a.webPort)?.default : undefined);
  const cardFooter = (a: App) => {
    const inst = data?.installed[a.id];
    const own = builtinFor(a.id);
    if (own) return inst ? <><Done /><AppLink to={own.open!}><Button size="sm" variant="primary">{tr("Open")}</Button></AppLink></> : <AppLink to={own.open!}><Button size="sm" variant="primary">{tr("Set up")}</Button></AppLink>;
    if (!inst) return <Button size="sm" variant="primary" onClick={() => setInstall(a)} data-store-install>{tr("Install")}</Button>;
    const menu = <CatalogMenu name={a.name} onUninstall={() => setRemoving({ stack: inst, name: a.name })} />;
    return hasUpdate(inst)
      ? <><span className="mr-auto"><UpdateBadge /></span><Button size="sm" variant="primary" icon={<ArrowDownToLine size={13} />} onClick={() => update.mutate({ stack: inst })}>{tr("Update")}</Button>{menu}</>
      : <><Done />{openButton(inst, portOf(a), true)}{menu}</>;
  };
  // Every button of an installed stack (details page).
  const stackActions = (stack: string, name: string, port: string | number | undefined, extra?: ReactNode) => <>
    {hasUpdate(stack) && <Button size="sm" variant="primary" icon={<ArrowDownToLine size={13} />} onClick={() => update.mutate({ stack })}>{tr("Update")}</Button>}
    {openButton(stack, port, !hasUpdate(stack))}
    {!hasUpdate(stack) && <Button size="sm" icon={<ArrowDownToLine size={14} />} onClick={() => update.mutate({ stack })}>{tr("Update images")}</Button>}
    {port ? <ExposureButton stack={stack} name={name} exposure={data?.exposure?.[stack]} meta={data?.exposureMeta} /> : null}
    {extra}
    <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} onClick={() => setRemoving({ stack, name })}>{tr("Uninstall")}</Button>
  </>;
  const appCard = (a: App) => {
    const inst = data?.installed[a.id];
    const own = builtinFor(a.id);
    return (
      <AppCard key={a.id} data-app={a.id} icon={<AppIcon app={a} />} name={a.name} summary={tr(a.description)} onDetails={() => setDetails({ app: a })}
        badges={<><Badge>{tr(a.category)}</Badge><KindBadge kind={own?.setup ? own.kind : "container"} /><LicenseBadge license={a.license} />{inst && <ExposureBadge exposure={data?.exposure?.[inst]} />}</>}
        footer={cardFooter(a)} />
    );
  };
  const shelfLabel = (id?: string) => SHELVES.find((s) => s.id === id)?.label;
  const communityCount = showCommunity ? (community.data?.installed.length ?? 0) + (cat === MY_APPS ? 0 : community.data?.apps.length ?? 0) : 0;
  const nothing = !isLoading && custom.length === 0 && matches.length === 0 && communityCount === 0 && strata.length === 0;
  const kinds: KindFilter[] = simple ? ["", "builtin", "app"] : ["", "builtin", "package", "container"];
  const pick = (id: string) => { setCat(id); setDetails(null); };
  const count = (label: string, n: number, tone = "bg-panel-2 text-muted") => <span className="flex flex-1 items-center justify-between gap-2">{label}<span className={cx("rounded-full px-1.5 text-[11px] font-semibold", tone)}>{n}</span></span>;
  const cats: SideNavItem[] = [
    { id: "", label: tr("All"), icon: <LayoutGrid size={16} /> },
    { id: MY_APPS, label: count(tr("Installed"), installedCount), icon: <CheckCircle2 size={16} /> },
    { id: UPDATES, label: count(tr("Updates"), updateCount, updateCount > 0 ? "bg-warn text-white" : undefined), icon: <ArrowUpCircle size={16} /> },
    ...((community.data?.sources.length ?? 0) > 0 ? [{ id: COMMUNITY, label: tr("Community"), icon: <Library size={16} /> }] : []),
    ...shelves.map((c) => ({ id: c.id, label: c.label, icon: SHELF_ICONS[c.id] ?? <Box size={16} />, group: tr("Categories") })),
  ];
  const searchBox = <div className="relative"><Search size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" /><Input className="!pl-9" aria-label={tr("Search for an app…")} placeholder={tr("Search for an app…")} value={search} onChange={(e) => { setSearch(e.target.value); setDetails(null); }} /></div>;
  const tools = <>
    <IconButton title={tr("App Center settings")} onClick={() => setShowSettings(true)}><Settings size={16} /></IconButton>
    {(!simple || (data?.custom?.length ?? 0) > 0) && <IconButton title={tr("Install an app by hand (compose file)")} onClick={() => setAdding(true)}><FilePlus2 size={16} /></IconButton>}
  </>;
  const d = details;
  const strataDetails = (a: StrataApp) => {
    const st = stateOf(a), b = builtin.map.get(a.id);
    return <AppDetailsPage onBack={() => setDetails(null)} title={a.name} icon={<StrataIcon app={a} size={64} />} description={a.description} kind={a.kind} license={a.license}
      badges={<>{a.experimental && <ExperimentalBadge />}{shelfLabel(a.category) && <Badge>{shelfLabel(a.category)}</Badge>}<StateBadge state={st} /></>}
      actions={<StrataActions app={a} state={st} builtin={b} />}
      stats={strataStats(a, st, b, version)} stores={<StrataStores app={a} builtin={b} />}
      latest={a.kind === "builtin" && version ? tr("Version {0}: updated with StrataOS, its changes are in the release notes of the NAS.", version) : tr("Updated with the system updates of the NAS.")} />;
  };
  const detailsView = d && (
    d.app ? (() => {
      const a = d.app, inst = data?.installed[a.id], own = builtinFor(a.id);
      return <AppDetailsPage onBack={() => setDetails(null)} title={a.name} icon={<AppIcon app={a} size={64} />} description={tr(a.description)} kind={own?.setup ? own.kind : "container"} license={a.license} before={a.before && tr(a.before)}
        badges={<><Badge>{tr(a.category)}</Badge>{inst && <ExposureBadge exposure={data?.exposure?.[inst]} />}{inst && <StateBadge state="installed" />}{hasUpdate(inst) && <UpdateBadge />}</>}
        stats={[
          { label: tr("Category"), value: tr(a.category) },
          { label: tr("Developer"), value: tr("Its own project") },
          { label: tr("License"), value: a.license ?? "—" },
          { label: tr("Install location"), value: inst ? (chosenVolume() || tr("Data volume")) : "—" },
          { label: tr("Updates"), value: hasUpdate(inst) ? tr("New version available") : tr("From the App Center") },
        ]}
        stores={tr("Its program in Docker's folder, and its data in the folders chosen at install (on a data volume). Uninstalling asks whether to delete them.")}
        actions={own ? cardFooter(a) : inst
          ? stackActions(inst, a.name, portOf(a), <><AppSSOButton stack={inst} /><AppGPUButton stack={inst} />{!simple && <AppLink to="/docker/stacks"><Button size="sm" variant="ghost">{tr("Manage")}</Button></AppLink>}</>)
          : <Button size="sm" variant="primary" onClick={() => setInstall(a)}>{tr("Install")}</Button>}>
        {inst && own && <div className="flex flex-wrap gap-2"><ExposureButton stack={inst} name={a.name} exposure={data?.exposure?.[inst]} meta={data?.exposureMeta} /></div>}
      </AppDetailsPage>;
    })() : d.strata ? strataDetails(d.strata) : d.custom ? (
      <AppDetailsPage onBack={() => setDetails(null)} title={d.custom.name} icon={<AppIcon app={d.custom} size={64} />} description={d.custom.description || tr("Custom app (stack {0})", d.custom.stack)} kind="container"
        badges={<><Badge tone="accent">{tr("My apps")}</Badge><Health value={d.custom.status} /></>}
        actions={stackActions(d.custom.stack, d.custom.name, d.custom.webPort, <Button size="sm" icon={<Edit3 size={14} />} onClick={() => setEditing(d.custom!)}>{tr("Edit")}</Button>)} />
    ) : null
  );
  // The engine prompt once, in the first catalog section shown.
  const catalog = (children: ReactNode, first = true) => <AppsGuard simple={simple} quiet={!first}>{children}</AppsGuard>;
  return (
    <div>
      <PageHeader title={tr("App Center")} subtitle={tr("Install, open and remove the apps of your NAS")} icon={<AppWindow size={20} />} actions={<>
        <Select aria-label={tr("Kind of app")} className="!w-auto" value={kind} onChange={(e) => setKind(e.target.value as KindFilter)}>
          {kinds.map((k) => <option key={k} value={k}>{k === "" ? tr("All kinds") : k === "app" ? tr("Apps to install") : kindLabel(k, simple)}</option>)}
        </Select>
        {(!simple || (community.data?.sources.length ?? 0) > 0) && <Button icon={<Library size={15} />} onClick={() => setSources(true)}>{tr("Community catalogs")}</Button>}
      </>} />
      <div className="@container/page">
        <div className="flex items-start gap-5">
          <div className="sticky top-0 hidden w-56 shrink-0 flex-col gap-3 @3xl/page:flex" data-store-sidebar>
            {searchBox}
            <SideNav label={tr("Categories")} items={cats} value={cat} onChange={pick} />
            <div className="flex gap-1 border-t border-line pt-2">{tools}</div>
          </div>
          <div className="@container/list min-w-0 flex-1">
            {/* Phones and narrow windows: the search, then the categories as a row of chips. */}
            <div className="mb-3 flex items-center gap-2 @3xl/page:hidden"><div className="min-w-0 flex-1">{searchBox}</div>{tools}</div>
            <div className="-mx-1 mb-4 flex gap-1.5 overflow-x-auto px-1 pb-1 @3xl/page:hidden" role="tablist" aria-label={tr("Categories")}>
              {cats.map((c) => (
                <button key={c.id} role="tab" aria-selected={cat === c.id} onClick={() => pick(c.id)} className={cx("shrink-0 rounded-full px-3 py-1 text-[12.5px] transition", cat === c.id ? "bg-accent-fill text-white" : "bg-field text-muted hover:text-fg")}>{c.label}</button>
              ))}
            </div>
            {detailsView || (<>
              {cat === UPDATES && <UpdatesBar />}
              {isLoading || builtin.loading ? <Spinner /> : nothing ? (
                <Card><Empty icon={<Box />} title={cat === MY_APPS && !q ? tr("No app installed yet.") : cat === UPDATES ? tr("All apps are up to date.") : tr("No app matches your search.")} /></Card>
              ) : (
                <div className="space-y-8">
                  {front && <RecommendedBanner builtin={builtin.map} />}
                  {essentials.length > 0 && catalog(
                    <section aria-label={tr("The essentials")} data-essentials>
                      <Heading icon={<Star size={17} />} title={tr("The essentials")} text={tr("The apps most homes install first.")} />
                      <div className={grid}>{essentials.map(appCard)}</div>
                    </section>,
                  )}
                  {strata.length > 0 && (
                    <section aria-label={tr("StrataOS apps")} data-strata-apps>
                      <Heading icon={<AppWindow size={17} />} title={tr("StrataOS apps")} text={tr("Made for the NAS: install them in one click, disable or remove them at any time.")} />
                      <div className={grid}>{strata.map((a) => {
                        const st = stateOf(a);
                        return (
                          <AppCard key={a.id} data-strata-app={a.id} data-store-item={st} icon={<StrataIcon app={a} />} name={a.name} summary={a.description} onDetails={() => setDetails({ strata: a })}
                            badges={<>{a.experimental && <ExperimentalBadge />}{shelfLabel(a.category) && <Badge>{shelfLabel(a.category)}</Badge>}<KindBadge kind={a.kind} /><LicenseBadge license={a.license} /></>}
                            footer={<StrataActions app={a} state={st} builtin={builtin.map.get(a.id)} />} />
                        );
                      })}</div>
                    </section>
                  )}
                  {(custom.length > 0 || apps.length > 0 || communityCount > 0) && catalog(
                    <section aria-label={tr("All apps")}>
                      {front && <Heading icon={<Box size={17} />} title={tr("All apps")} />}
                      <div className={grid}>
                        {custom.map((c) => (
                          <AppCard key={"custom-" + c.stack} icon={<AppIcon app={c} />} name={c.name} summary={c.description || tr("Custom app (stack {0})", c.stack)} onDetails={() => setDetails({ custom: c })}
                            badges={<><Badge tone="accent">{tr("My apps")}</Badge><KindBadge kind="container" /><Health value={c.status} /><ExposureBadge exposure={data?.exposure?.[c.stack]} /></>}
                            footer={hasUpdate(c.stack)
                              ? <><span className="mr-auto"><UpdateBadge /></span><Button size="sm" variant="primary" icon={<ArrowDownToLine size={13} />} onClick={() => update.mutate({ stack: c.stack })}>{tr("Update")}</Button><CatalogMenu name={c.name} onUninstall={() => setRemoving({ stack: c.stack, name: c.name })} /></>
                              : <><Done />{openButton(c.stack, c.webPort, true)}<CatalogMenu name={c.name} onUninstall={() => setRemoving({ stack: c.stack, name: c.name })} /></>} />
                        ))}
                        {apps.map(appCard)}
                        {showCommunity && <CommunityCards data={community.data} filter={match} mineOnly={cat === MY_APPS} onInstall={setCommunityInstall} onUpdate={setCommunityUpdate} onRemove={(stack, name) => setRemoving({ stack, name })} />}
                      </div>
                    </section>,
                    essentials.length === 0,
                  )}
                </div>
              )}
            </>)}
          </div>
        </div>
      </div>
      {install && <InstallModal app={install} linked={data?.linked?.[install.id] ?? {}} onClose={() => setInstall(null)} />}
      {adding && <CustomAppModal onClose={() => setAdding(false)} />}
      {removing && <AppUninstallModal stack={removing.stack} name={removing.name} onClose={() => setRemoving(null)} />}
      {communityInstall && <CommunityInstallModal app={communityInstall} onClose={() => setCommunityInstall(null)} />}
      {communityUpdate && <CommunityUpdateModal inst={communityUpdate} onClose={() => setCommunityUpdate(null)} />}
      {sources && <SourcesModal onClose={() => setSources(false)} />}
      {editing && <CustomMetaModal stack={editing.stack} initial={editing} onClose={() => setEditing(null)} />}
      {showSettings && <SettingsModal settings={settings} onSave={saveSettings} onClose={() => setShowSettings(false)} onMove={() => setMoveApps(true)} />}
      <DockerMoveDialog open={moveApps} onClose={() => setMoveApps(false)} apps />
    </div>
  );
}

/** Icons of the shelves in the side menu. */
const SHELF_ICONS: Record<string, ReactNode> = {
  media: <Film size={16} />, files: <FolderSync size={16} />, home: <Home size={16} />, tools: <Wrench size={16} />,
  downloads: <Download size={16} />, expert: <Code2 size={16} />, other: <Box size={16} />, family: <Users size={16} />, system: <Cpu size={16} />,
};
