import { useMemo, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { AppWindow, ArrowDownToLine, Box, Check, Edit3, ExternalLink, Info, Library, Plus, Search, Star, Trash2 } from "lucide-react";
import { AppLink } from "../../components/AppLink";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import type { App, AppStoreData, CustomApp, CustomAppEntry } from "../../lib/types";
import { cx } from "../../lib/format";
import { Badge, Button, Card, Empty, ErrorBox, Field, Health, Input, Modal, Notice, PageHeader, Select, Spinner, useUI } from "../../components/ui";
import { AppPathField, confirmSystemDisk, NoVolumeNotice, useAppPlaces } from "./appPaths";
import { DockerGuard } from "./Containers";
import { tr } from "../../lib/i18n";
import { shown, simpleMode, useUILevel } from "../../lib/uilevel";
import { revealElement } from "../../lib/intent";
import { AppDetails, ESSENTIALS, KindBadge, LicenseBadge, SHELVES, kindLabel, kindMatches, shelfOf, type KindFilter } from "./appKinds";
import { STRATA_APPS, type StrataApp } from "../../lib/strataApps";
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

const MY_APPS = "__mine";
/** Shelves kept for the advanced features (simple mode). */
const EXPERT_SHELF = "expert";
const COMMUNITY = "__community";

/** Simple mode: the App Center without the engine's name. */
function AppsGuard({ simple, children }: { simple: boolean; children: ReactNode }) {
  const info = useQuery({ queryKey: ["docker-info"], queryFn: () => api.get<{ available: boolean; error?: string }>("/api/docker/info"), staleTime: 30000, enabled: simple });
  const install = useAction(() => api.post("/api/system/components/docker/install"));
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

/** A StrataOS app: open it, or install the component it needs. */
function StrataCard({ app, installed, onDetails }: { app: StrataApp; installed?: boolean; onDetails: () => void }) {
  const install = useAction(() => api.post(`/api/system/components/${app.component}/install`));
  // Apps set up on their own page (media servers) are never installed from the card.
  const needs = !!app.component && !installed && !app.setup;
  return (
    <Card pad={false} className="flex flex-col" data-strata-app={app.id}>
      <div className="flex flex-1 gap-4 p-5">
        <button type="button" onClick={onDetails} aria-label={tr("Details of {0}", app.name)}><StrataIcon app={app} /></button>
        <div className="min-w-0">
          <button type="button" className="font-semibold hover:underline" onClick={onDetails}>{app.name}</button>
          <span className="flex flex-wrap items-center gap-1.5"><KindBadge kind={app.kind} /><LicenseBadge license={app.license} /></span>
          <p className="mt-2 text-[12.5px] text-muted">{app.description}</p>
        </div>
      </div>
      <div className="flex items-center justify-end gap-2 border-t border-line bg-panel-2/50 px-4 py-2.5">
        {!needs && app.component && (installed || !app.setup) && <span className="mr-auto flex items-center gap-1 text-ok text-[12.5px]"><Check size={14} /> {" "}{tr("Installed")}</span>}
        {needs ? <Button size="sm" variant="primary" loading={install.isPending} onClick={() => install.mutate()}>{tr("Install")}</Button>
          : app.open ? <span onClick={() => app.hash && revealElement(app.hash)}><AppLink to={app.open}><Button size="sm" variant={app.setup && !installed ? "primary" : undefined}>{app.setup && !installed ? tr("Set up") : tr("Open")}</Button></AppLink></span> : null}
      </div>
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

const grid = "grid gap-4 @xl:grid-cols-2 @4xl:grid-cols-3 @6xl:grid-cols-4";

export default function AppStore() {
  const { data, isLoading } = useQuery({ queryKey: ["apps"], queryFn: () => api.get<AppStoreData>("/api/apps") });
  const comps = useQuery({ queryKey: ["components"], queryFn: () => api.get<Record<string, boolean>>("/api/system/components") });
  const [cat, setCat] = useState("");
  const [kind, setKind] = useState<KindFilter>("");
  const [search, setSearch] = useState("");
  const [install, setInstall] = useState<App | null>(null);
  const [details, setDetails] = useState<{ app?: App; strata?: StrataApp } | null>(null);
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<CustomAppEntry | null>(null);
  const community = useCommunity();
  const [communityInstall, setCommunityInstall] = useState<CommunityApp | null>(null);
  const [communityUpdate, setCommunityUpdate] = useState<CommunityInstalled | null>(null);
  const [sources, setSources] = useState(false);
  // Catalog texts are English in Go and translated here (custom apps keep their own text).
  // Simple mode: the App Center keeps to the everyday apps; the developer
  // and monitoring tools (and the expert buttons) wait for the advanced
  // features, installed apps always stay. Never the engine's name either.
  const ui = useUILevel();
  const simple = simpleMode(ui);
  const offered = (a: App) => !simple || shelfOf(a.category) !== EXPERT_SHELF || !!data?.installed[a.id];
  const shelves = useMemo(() => {
    const used = new Set((data?.apps ?? []).filter(offered).map((a) => shelfOf(a.category)));
    return [...SHELVES.filter((x) => used.has(x.id)), ...(used.has("other") ? [{ id: "other", label: tr("Other"), categories: [] }] : [])];
  }, [data, simple]);
  const q = search.toLowerCase();
  const match = (s: string) => !q || s.toLowerCase().includes(q);
  const containers = kindMatches(kind, "container");
  const custom = containers ? (data?.custom ?? []).filter((c) => (cat === "" || cat === MY_APPS) && match(c.name + (c.description ?? ""))) : [];
  const showCommunity = containers && (cat === "" || cat === MY_APPS || cat === COMMUNITY);
  const matches = (data?.apps ?? []).filter((a) => containers && offered(a) && cat !== COMMUNITY && (cat === "" || shelfOf(a.category) === cat || (cat === MY_APPS && !!data?.installed[a.id])) && match([a.name, a.description, a.category, tr(a.description), tr(a.category)].join(" ")));
  // The first page (no shelf, no search): the essentials, then StrataOS's own apps, then the rest.
  const front = cat === "" && !q;
  const essentials = front ? ESSENTIALS.map((id) => matches.find((a) => a.id === id)).filter((a): a is App => !!a) : [];
  const apps = matches.filter((a) => !essentials.includes(a));
  // A StrataOS app is installed when its component is, or the catalog app it replaces (media servers in a container).
  const strataInstalled = (a: StrataApp) => (!!a.component && !!comps.data?.[a.component]) || (!!a.catalog && !!a.setup && !!data?.installed[a.catalog]);
  const strata = STRATA_APPS.filter((a) => (cat === "" || (cat === MY_APPS && strataInstalled(a))) && kindMatches(kind, a.kind) && shown(ui, a) && match(a.name + " " + a.description));
  const [removing, setRemoving] = useState<{ stack: string; name: string } | null>(null);
  const updates = useDockerUpdates();
  const update = useApplyUpdate();
  const host = location.hostname;
  const actions = (stack: string, name: string, port: string | number | undefined, extra?: ReactNode) => (
    <>
      {updates.data?.stacks[stack] ? <span className="mr-auto"><UpdateBadge /></span> : <span className="mr-auto flex items-center gap-1 text-ok text-[12.5px]"><Check size={14} /> {" "}{tr("Installed")}</span>}
      {updates.data?.stacks[stack] && <Button size="sm" variant="primary" icon={<ArrowDownToLine size={13} />} onClick={() => update.mutate({ stack })}>{tr("Update")}</Button>}
      {port ? <a href={exposureUrl(data?.exposure?.[stack], host, port)} target="_blank" rel="noreferrer"><Button size="sm" icon={<ExternalLink size={13} />}>{tr("Open")}</Button></a> : null}
      {!updates.data?.stacks[stack] && <Button size="sm" variant="ghost" icon={<ArrowDownToLine size={14} />} title={tr("Update")} onClick={() => update.mutate({ stack })} />}
      {extra}
      {port ? <ExposureButton stack={stack} name={name} exposure={data?.exposure?.[stack]} meta={data?.exposureMeta} /> : null}
      <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={14} />} title={tr("Uninstall")} onClick={() => setRemoving({ stack, name })} />
    </>
  );
  const chip = (id: string, label: string) => (
    <button key={id} onClick={() => setCat(id)} className={cx("rounded-full border px-3 py-1 text-[12.5px] transition", cat === id ? "border-accent bg-accent text-white" : "border-line bg-panel text-muted hover:text-fg")}>{label}</button>
  );
  const appCard = (a: App) => {
    const inst = data?.installed[a.id];
    const own = builtinFor(a.id);
    const port = data?.ports[a.id] ?? a.vars.find((v) => v.key === a.webPort)?.default;
    const open = () => setDetails({ app: a });
    return (
      <Card key={a.id} pad={false} className="flex flex-col" data-app={a.id}>
        <div className="flex flex-1 gap-4 p-5">
          <button type="button" onClick={open} aria-label={tr("Details of {0}", a.name)}><AppIcon app={a} /></button>
          <div className="min-w-0">
            <button type="button" className="font-semibold hover:underline" onClick={open}>{a.name}</button>
            <span className="flex flex-wrap items-center gap-1.5"><Badge>{tr(a.category)}</Badge><KindBadge kind={own?.setup ? own.kind : "container"} /><LicenseBadge license={a.license} />{inst && <ExposureBadge exposure={data?.exposure?.[inst]} />}</span>
            <p className="mt-2 text-[12.5px] text-muted">{tr(a.description)}</p>
          </div>
        </div>
        <div className="flex items-center justify-end gap-2 border-t border-line bg-panel-2/50 px-4 py-2.5">
          {own ? (inst ? <>
              {/* A StrataOS app: its page opens it; it can still be published under a domain. */}
              <span className="mr-auto flex items-center gap-1 text-ok text-[12.5px]"><Check size={14} /> {" "}{tr("Installed")}</span>
              <AppLink to={own.open!}><Button size="sm" variant="primary">{tr("Open")}</Button></AppLink>
              <ExposureButton stack={inst} name={a.name} exposure={data?.exposure?.[inst]} meta={data?.exposureMeta} />
            </> : <AppLink to={own.open!}><Button size="sm" variant="primary">{tr("Set up")}</Button></AppLink>)
            : inst ? actions(inst, a.name, a.webPort ? port : undefined, <><AppSSOButton stack={inst} /><AppGPUButton stack={inst} />{!simple && <AppLink to="/docker/stacks"><Button size="sm" variant="ghost">{tr("Manage")}</Button></AppLink>}</>)
            : <Button size="sm" variant="primary" onClick={() => setInstall(a)}>{tr("Install")}</Button>}
        </div>
      </Card>
    );
  };
  const communityCount = showCommunity ? (community.data?.installed.length ?? 0) + (cat === MY_APPS ? 0 : community.data?.apps.length ?? 0) : 0;
  const nothing = !isLoading && custom.length === 0 && matches.length === 0 && communityCount === 0 && strata.length === 0;
  const kinds: KindFilter[] = simple ? ["", "builtin", "app"] : ["", "builtin", "package", "container"];
  const d = details;
  return (
    <div>
      <PageHeader title={tr("App Center")} subtitle={tr("Install self-hosted applications in one click")} icon={<AppWindow size={20} />} actions={<>
        <div className="relative"><Search size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" /><Input className="!w-60 !pl-9" placeholder={tr("Search for an app…")} value={search} onChange={(e) => setSearch(e.target.value)} /></div>
        <Select aria-label={tr("Kind of app")} className="!w-auto" value={kind} onChange={(e) => setKind(e.target.value as KindFilter)}>
          {kinds.map((k) => <option key={k} value={k}>{k === "" ? tr("All kinds") : k === "app" ? tr("Apps to install") : kindLabel(k, simple)}</option>)}
        </Select>
        {(!simple || (community.data?.sources.length ?? 0) > 0) && <Button icon={<Library size={15} />} onClick={() => setSources(true)}>{tr("Community catalogs")}</Button>}
        {(!simple || (data?.custom?.length ?? 0) > 0) && <Button icon={<Plus size={15} />} onClick={() => setAdding(true)}>{tr("Add a custom app")}</Button>}
      </>} />
      <AppsGuard simple={simple}>
        <UpdatesBar />
        <div className="mb-5 flex flex-wrap gap-1.5">
          {chip("", tr("All"))}
          {chip(MY_APPS, tr("My apps"))}
          {(community.data?.sources.length ?? 0) > 0 && chip(COMMUNITY, tr("Community"))}
          {shelves.map((c) => chip(c.id, c.label))}
        </div>
        {isLoading ? <Spinner /> : nothing ? (
          <p className="text-muted">{cat === MY_APPS && !q ? tr("No app installed yet.") : tr("No app matches your search.")}</p>
        ) : (
          <div className="@container space-y-8">
            {essentials.length > 0 && (
              <section aria-label={tr("The essentials")} data-essentials>
                <Heading icon={<Star size={17} />} title={tr("The essentials")} text={tr("The apps most homes install first.")} />
                <div className={grid}>{essentials.map(appCard)}</div>
              </section>
            )}
            {strata.length > 0 && (
              <section aria-label={tr("StrataOS apps")} data-strata-apps>
                <Heading icon={<AppWindow size={17} />} title={tr("StrataOS apps")} text={tr("Built into the NAS: open them, or install what they need in one click.")} />
                <div className={grid}>{strata.map((a) => <StrataCard key={a.id} app={a} installed={a.component ? strataInstalled(a) : undefined} onDetails={() => setDetails({ strata: a })} />)}</div>
              </section>
            )}
            {(custom.length > 0 || apps.length > 0 || communityCount > 0) && (
              <section aria-label={tr("All apps")}>
                {front && <Heading icon={<Box size={17} />} title={tr("All apps")} />}
                <div className={grid}>
                  {custom.map((c) => (
                    <Card key={"custom-" + c.stack} pad={false} className="flex flex-col">
                      <div className="flex flex-1 gap-4 p-5">
                        <AppIcon app={c} />
                        <div className="min-w-0">
                          <div className="font-semibold">{c.name}</div>
                          <span className="flex flex-wrap items-center gap-1.5"><Badge tone="accent">{tr("My apps")}</Badge><KindBadge kind="container" /><Health value={c.status} /><ExposureBadge exposure={data?.exposure?.[c.stack]} /></span>
                          <p className="mt-2 text-[12.5px] text-muted">{c.description || tr("Custom app (stack {0})", c.stack)}</p>
                        </div>
                      </div>
                      <div className="flex items-center justify-end gap-2 border-t border-line bg-panel-2/50 px-4 py-2.5">
                        {actions(c.stack, c.name, c.webPort, <Button size="sm" variant="ghost" icon={<Edit3 size={14} />} title={tr("Edit")} onClick={() => setEditing(c)} />)}
                      </div>
                    </Card>
                  ))}
                  {apps.map(appCard)}
                  {showCommunity && <CommunityCards data={community.data} filter={match} mineOnly={cat === MY_APPS} onInstall={setCommunityInstall} onUpdate={setCommunityUpdate} onRemove={(stack, name) => setRemoving({ stack, name })} />}
                </div>
              </section>
            )}
          </div>
        )}
      </AppsGuard>
      {d?.app && (
        <AppDetails open onClose={() => setDetails(null)} title={d.app.name} icon={<AppIcon app={d.app} size={30} />} description={tr(d.app.description)} kind="container" license={d.app.license} before={d.app.before && tr(d.app.before)}
          footer={<><Button onClick={() => setDetails(null)}>{tr("Close")}</Button>{!data?.installed[d.app.id] && <Button variant="primary" onClick={() => { setInstall(d.app!); setDetails(null); }}>{tr("Install")}</Button>}</>} />
      )}
      {d?.strata && (
        <AppDetails open onClose={() => setDetails(null)} title={d.strata.name} icon={<StrataIcon app={d.strata} size={30} />} description={d.strata.description} kind={d.strata.kind} license={d.strata.license}
          footer={<Button onClick={() => setDetails(null)}>{tr("Close")}</Button>} />
      )}
      {install && <InstallModal app={install} linked={data?.linked?.[install.id] ?? {}} onClose={() => setInstall(null)} />}
      {adding && <CustomAppModal onClose={() => setAdding(false)} />}
      {removing && <AppUninstallModal stack={removing.stack} name={removing.name} onClose={() => setRemoving(null)} />}
      {communityInstall && <CommunityInstallModal app={communityInstall} onClose={() => setCommunityInstall(null)} />}
      {communityUpdate && <CommunityUpdateModal inst={communityUpdate} onClose={() => setCommunityUpdate(null)} />}
      {sources && <SourcesModal onClose={() => setSources(false)} />}
      {editing && <CustomMetaModal stack={editing.stack} initial={editing} onClose={() => setEditing(null)} />}
    </div>
  );
}
