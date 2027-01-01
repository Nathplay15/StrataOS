import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, Box, ChevronRight, Container as ContainerIcon, Mail as MailIcon, File, FileText, Folder, Loader2, Monitor, Palette, Search, Settings, Share2, Tag, User as UserIcon, LayoutPanelLeft, KeyRound, ShieldCheck, FingerprintPattern, TabletSmartphone } from "lucide-react";
import type { Container, FileEntry, Me, Share, User } from "../lib/types";
import type { VMData } from "../pages/vms/types";
import type { LXCData } from "../pages/vms/containers/types";
import { cx } from "../lib/format";
import { english, lang, tr } from "../lib/i18n";
import { rank, type Searchable } from "../lib/searchRank";
import { openAccountDialog, postIntent, revealElement, type AccountDialog } from "../lib/intent";
import { AppIcon, appById, appForPath, appsFor, hiddenBySimpleMode, pageOff } from "../desktop/apps";
import { placeOfCard } from "../pages/system/cp/places";
import { otherNames } from "../lib/otherNas";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { crumb } from "../lib/simpleMenu";
import { highlight } from "../lib/highlight";
import { labelHex, type FileLabel } from "../lib/filelock";
import { parseGuide, searchHelp, type HelpSection } from "../lib/helpSearch";
import { categoriesFor, categoryOf as categoryOfGroup, groupLimit, inCategory, type Category } from "../lib/searchCategories";

// Global search (top bar, Ctrl+K / ⌘K, "/"): a large overlay with category
// chips (All, Files, Apps, Settings, Help, System; lib/searchCategories.ts),
// a gear to the search settings (indexing), sections with "More ›" (which
// picks that category and lists more), grey rows while the NAS answers, and
// the words searched highlighted. Pages and settings are matched
// in the browser; shared folders, files, file contents, the items of the apps
// (notes, recipes, papers…), machines, containers and users come from the
// NAS, each request on its own with a timeout so a slow one never holds the
// others back. Files are also found by the name of their shared label. Only what the user may open is listed; the words found are
// highlighted in the extracts.

type Group = "apps" | "settings" | "shares" | "files" | "labeled" | "content" | "appdata" | "help" | "vms" | "docker" | "users";

/** One match inside the text of an indexed document. */
interface ContentHit {
  path: string;
  name: string;
  size: number;
  modTime: string;
  snippet: string;
}

/** A file or folder carrying a label whose name matches (GET /api/files/labeled). */
interface LabeledHit {
  path: string;
  name: string;
  dir: boolean;
  size: number;
  modTime: string;
  label: FileLabel;
}

/** An item found in one of the apps of the NAS. */
interface AppItemHit {
  app: string;
  id: string;
  title: string;
  snippet: string;
}

/** Where each app searched by the NAS opens (GET /api/search/apps). */
const APP_PAGES: Record<string, string> = {
  notes: "/notes", recipes: "/recipes", papers: "/papers", library: "/library", loans: "/loans", journal: "/journal",
  warranty: "/warranty", upkeep: "/upkeep", subscriptions: "/subscriptions", lists: "/lists", pets: "/pets",
};

interface Hit extends Searchable {
  key: string;
  /** Shown instead of the first name (the names still find it). */
  title?: string;
  icon: ReactNode;
  sub?: string;
  /** An extract of the text found, the words searched highlighted. */
  snippet?: string;
  run: () => void;
}

const GROUPS: { id: Group; label: string; max: number }[] = [
  { id: "apps", label: tr("Applications and pages"), max: 6 },
  { id: "settings", label: tr("Settings"), max: 4 },
  { id: "shares", label: tr("Shared folders"), max: 4 },
  { id: "files", label: tr("Files"), max: 8 },
  { id: "labeled", label: tr("By label"), max: 6 },
  { id: "content", label: tr("In file contents"), max: 5 },
  { id: "appdata", label: tr("In your apps"), max: 6 },
  { id: "help", label: tr("Help"), max: 3 },
  { id: "vms", label: tr("Virtual machines and containers"), max: 5 },
  { id: "docker", label: tr("Docker containers"), max: 5 },
  { id: "users", label: tr("Users"), max: 5 },
];

/** Extra words finding an app or a Control Panel section (English, and translated).
 *  The names of other NAS systems are in lib/otherNas.ts. */
const KEYWORDS: Record<string, string> = {
  overview: tr("dashboard home status"),
  files: tr("explorer documents upload download folder"),
  photos: tr("pictures images albums gallery"),
  journal: tr("diary memories souvenirs book trip"),
  parcels: tr("package delivery tracking shipment post colissimo chronopost"),
  media: tr("video music movies streaming dlna tv hdmi jellyfin plex"),
  links: tr("share link public"),
  notes: tr("memo todo checklist recipe markdown"),
  recipes: tr("cooking kitchen dish ingredients shopping"),
  budget: tr("money bank account expenses statement"),
  warranty: tr("inventory insurance invoice receipt guarantee serial number appliance"),
  papers: tr("documents scan bills invoices taxes passport identity insurance ocr"),
  loans: tr("lend borrow book tool game return"),
  school: tr("school homework timetable class trip children kids"),
  upkeep: tr("maintenance car boiler service mot chimney invoice mileage"),
  kitty: tr("expenses split money trip flatmates refund tricount"),
  emergency: tr("urgent family trusted insurance doctor will death hospital"),
  guests: tr("babysitter guest pass wifi visitors emergency contacts"),
  health: tr("medical vaccine vaccination appointment doctor prescription allergy check-up family children"),
  garden: tr("plants flowers watering vegetable garden calendar sowing harvest"),
  subscriptions: tr("subscription streaming netflix spotify phone plan internet box insurance renewal commitment monthly"),
  chat: tr("messages messaging conversation family talk"),
  news: tr("rss atom feed newspaper blog podcast articles"),
  library: tr("books comics board games films isbn barcode shelf"),
  music: tr("songs albums artists playlist favourites player"),
  meals: tr("menu week dinner lunch recipes shopping list"),
  dashboard: tr("tv tablet wall kitchen home screen weather shopping slideshow"),
  familytree: tr("genealogy ancestors family tree gedcom grandparents"),
  myvpn: tr("wireguard phone"),
  storage: tr("disk volume pool raid"),
  volumes: tr("disk space btrfs ext4 snapshot"),
  disks: tr("smart health temperature hdd ssd"),
  analyzer: tr("space usage big files"),
  shares: tr("smb nfs permissions"),
  fileservices: tr("smb nfs ftp webdav afp"),
  users: tr("account group password"),
  directory: tr("active directory ldap domain"),
  schedules: tr("cron task scrub"),
  antivirus: tr("clamav virus scan"),
  guard: tr("firewall ban block ip"),
  parental: tr("children kids bedtime screen time internet pause filter wifi"),
  network: tr("ip dhcp dns bridge bond vlan hostname interface"),
  remote: tr("internet tunnel vpn ddns"),
  ha: tr("failover replication cluster"),
  ups: tr("battery power outage nut"),
  energy: tr("sleep schedule wake power"),
  hardware: tr("fan sensors temperature"),
  services: tr("daemon systemd ssh"),
  updates: tr("upgrade apt version"),
  settings: tr("smtp email notifications time certificate"),
  backup: tr("rsync restic snapshot restore"),
  migration: tr("truenas import copy transfer old nas"),
  cloudsync: tr("s3 google drive dropbox rclone"),
  appcenter: tr("install apps store"),
  docker: tr("compose container image"),
  containers: tr("docker compose"),
  vms: tr("kvm qemu lxc virtual machine"),
  surveillance: tr("camera nvr cctv"),
  downloads: tr("torrent magnet aria2"),
  agenda: tr("calendar contacts birthday caldav carddav appointment"),
  monitor: tr("cpu memory processes performance"),
  logs: tr("events journal audit"),
  terminal: tr("shell console ssh command"),
  fleet: tr("multiple nas"),
  help: tr("guide documentation faq"),
};

const words = (id: string) => (KEYWORDS[id] ? [...KEYWORDS[id].split(" "), ...english(KEYWORDS[id]).split(" ")] : []);
const both = (label: string) => [label, english(label)];

/** A GET that gives up after ms milliseconds. */
async function getWithin<T>(path: string, ms: number, signal?: AbortSignal): Promise<T> {
  const ctl = new AbortController();
  const t = setTimeout(() => ctl.abort(), ms);
  signal?.addEventListener("abort", () => ctl.abort());
  try {
    const r = await fetch(path, { headers: { "X-Strata": "1" }, credentials: "same-origin", signal: ctl.signal });
    if (!r.ok) throw new Error(r.statusText);
    return (await r.json()) as T;
  } finally {
    clearTimeout(t);
  }
}

/** A list from the NAS, shared with the cache of the page showing it. */
function useList<T>(key: string, path: string, enabled: boolean) {
  return useQuery({ queryKey: [key], queryFn: () => getWithin<T>(path, 4000), enabled, retry: false, staleTime: 30000 });
}

const isMac = /Mac|iPhone|iPad/.test(navigator.platform);

function editable(t: EventTarget | null) {
  const el = t as HTMLElement | null;
  return !!el && (el.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName) || !!el.closest(".cm-editor, .xterm"));
}

/**
 * The search box of the top bar and its results. openPage opens a classic
 * route (a page of the classic layout, a window of the desktop mode).
 */
export function GlobalSearch({ me, openPage, dark }: { me: Me; openPage: (path: string) => void; dark?: boolean }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      // Terminals keep Ctrl+K (kill line in shells).
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "k" && !(e.target as HTMLElement | null)?.closest?.(".xterm")) {
        e.preventDefault();
        setOpen((o) => !o);
      } else if (e.key === "/" && !e.ctrlKey && !e.metaKey && !e.altKey && !editable(e.target) && !document.querySelector("[role=dialog]")) {
        e.preventDefault();
        setOpen(true);
      }
    };
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, []);
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        aria-label={tr("Search")}
        className={cx(
          "flex h-9 items-center gap-2 rounded-lg px-2.5 text-[13px] transition md:w-60",
          dark ? "bg-dk-hover text-dk-fg/70 hover:bg-dk-active hover:text-dk-fg" : "border border-line bg-panel-2 text-muted hover:border-accent/50 hover:text-fg",
        )}
      >
        <Search size={16} className="shrink-0" />
        <span className="hidden flex-1 text-left md:inline">{tr("Search…")}</span>
        <kbd className={cx("hidden rounded px-1.5 text-[11px] md:inline", dark ? "bg-dk-hover" : "border border-line")}>{isMac ? "⌘K" : "Ctrl K"}</kbd>
      </button>
      {open && <SearchPalette me={me} openPage={openPage} desktop={dark} onClose={() => setOpen(false)} />}
    </>
  );
}

function SearchPalette({ me, openPage, onClose, desktop }: { me: Me; openPage: (path: string) => void; onClose: () => void; desktop?: boolean }) {
  const admin = me.role === "admin";
  // Simple mode: the advanced pages not in use are not offered (a link still opens them).
  const ui = useUILevel(me);
  const [q, setQ] = useState("");
  const [cat, setCat] = useState<Category>("all");
  const [sel, setSel] = useState(0);
  // Under its own chip a group lists more: the NAS is asked for more too.
  const ask = (c: Category, n: number) => (cat === c ? 30 : n);
  const fileLimit = ask("files", 8);
  const appLimit = ask("apps", 3);
  const listRef = useRef<HTMLDivElement>(null);
  const done = (f: () => void) => () => { onClose(); f(); };

  // Static items: apps, Control Panel sections, settings, personal settings.
  const statics = useMemo(() => {
    const out: (Hit & { group: Group })[] = [];
    // Simple mode: each page says where it is in the six places of the menu.
    const simple = simpleMode(ui);
    const where = (path: string, fallback?: string) => (simple && crumb(path)) || fallback;
    for (const a of appsFor(ui, admin)) {
      const path = a.path ?? a.sections?.[0]?.path ?? "/";
      out.push({ group: "apps", key: "app-" + a.id, labels: both(a.title), keywords: words(a.id), sub: a.path ? where(a.path) : undefined, icon: <AppIcon app={a} size={26} />, run: done(() => openPage(path)) });
      for (const s of a.sections ?? []) {
        out.push({ group: "apps", key: "sec-" + s.id, labels: both(s.label), keywords: words(s.id), sub: where(s.path, a.title), icon: <AppIcon app={a} size={26} />, run: done(() => openPage(s.path)) });
      }
    }
    // The names of other NAS systems ("Hyper Backup") and plain questions
    // ("free space"): the page here, with the name it has here. A page hidden
    // by simple mode is still offered, marked, and opens with its banner.
    const en = otherNames();
    otherNames(tr).forEach((n, i) => {
      const [path, anchor] = n.target.split("#");
      const hit = appForPath(path);
      // Not for this user, or its app not installed or turned off (App Center).
      if (!hit || (hit.app.admin && !admin) || pageOff(ui, path, admin)) return;
      const hidden = hiddenBySimpleMode(ui, hit.app, hit.section);
      const what = !n.brand ? n.label : n.name === n.brand ? "" : tr("{0} on {1} is {2} here", n.name, n.brand, n.label);
      out.push({
        group: "apps", key: "other-" + i, title: n.brand ? n.label : n.name,
        labels: [...new Set([n.name, en[i].name, ...(n.aka ?? []), ...(en[i].aka ?? [])])], keywords: n.brand ? [n.brand] : [],
        sub: [what, n.note, hidden && tr("advanced feature")].filter(Boolean).join(" · "), icon: <AppIcon app={hit.app} size={26} />,
        run: done(() => { openPage(path); if (anchor) postIntent({ page: "help", anchor }); }),
      });
    });
    // On the desktop a setting is in a module of the Control Panel (the
    // link /system/settings#card opens it there); the classic interface
    // keeps the Settings page.
    const cpModule = (id: string) => appById("control")?.sections?.find((s) => s.id === placeOfCard(id)?.module)?.label;
    const settingWhere = (id: string) => (desktop ? (cpModule(id) ? tr("Control Panel → {0}", cpModule(id)!) : tr("Control Panel")) : tr("Control Panel → Settings"));
    const setting = (id: string, label: string, kw: string, icon: ReactNode = <Settings size={18} />) => {
      if (admin) out.push({ group: "settings", key: id, labels: both(label), keywords: [...kw.split(" "), ...english(kw).split(" ")], sub: where("/system/settings", settingWhere(id)), icon, run: done(() => { openPage("/system/settings"); revealElement(id); }) });
    };
    setting("settings-advanced-features", tr("Show advanced features"), tr("simple mode advanced expert interface getting started"));
    setting("settings-experimental", tr("Experimental features"), tr("experimental beta preview unfinished android waydroid macos chatgpt raid5 raid6"));
    setting("settings-email", tr("Alerts by e-mail"), tr("email smtp gmail mail alerts"));
    setting("settings-smb", tr("File sharing (SMB)"), tr("workgroup samba recycle"));
    setting("settings-security", tr("Security"), tr("session duration"));
    setting("settings-notifications", tr("Notifications"), tr("email smtp telegram ntfy webhook alerts report"));
    setting("settings-monitoring", tr("Monitoring (Prometheus, Grafana)"), tr("metrics prometheus grafana"));
    setting("settings-time", tr("Date and time"), tr("time zone ntp clock"));
    setting("settings-https", tr("HTTPS certificate"), tr("tls ssl let's encrypt certificate"));
    setting("settings-components", tr("Components"), tr("install uninstall packages"));
    setting("settings-hdmi", tr("HDMI output (TV)"), tr("tv hdmi television screen kiosk netflix youtube remote cec"));
    setting("settings-tv-profiles", tr("Family profiles on the TV"), tr("tv profiles kids children parental control pin screen time age"));
    const personal = (d: AccountDialog, label: string, kw: string, icon: ReactNode) =>
      out.push({ group: "settings", key: "me-" + d, labels: both(label), keywords: [...kw.split(" "), ...english(kw).split(" ")], sub: tr("My account"), icon, run: done(() => openAccountDialog(d)) });
    personal("appearance", tr("Appearance"), tr("wallpaper background accent colour color theme personalize"), <Palette size={18} />);
    if (desktop) personal("widgets", tr("Desktop widgets"), tr("widgets desktop panel personalize"), <LayoutPanelLeft size={18} />);
    personal("password", tr("Password"), tr("change password"), <KeyRound size={18} />);
    personal("2fa", tr("Two-factor authentication"), tr("2fa totp otp security"), <ShieldCheck size={18} />);
    personal("passkeys", tr("Passkeys"), tr("webauthn fingerprint security key"), <FingerprintPattern size={18} />);
    personal("devices", tr("Phones and computers"), tr("mobile app android sync devices"), <TabletSmartphone size={18} />);
    personal("mail", tr("My mail"), tr("out of office vacation auto reply away email"), <MailIcon size={18} />);
    return out;
  }, [admin, desktop, ui]);

  // Lists from the NAS, fetched once the search is open (shared with the pages' caches).
  const shares = useList<Share[]>("shares", "/api/shares", true);
  const vms = useList<VMData>("vms", "/api/vms", admin);
  const lxc = useList<LXCData>("lxc-list", "/api/lxc", admin);
  const docker = useList<Container[]>("containers", "/api/docker/containers", admin);
  const users = useList<User[]>("users", "/api/users", admin);

  // Files: searched on the NAS after a short pause in typing, at most 8.
  const [files, setFiles] = useState<{ q: string; entries: FileEntry[]; busy: boolean }>({ q: "", entries: [], busy: false });
  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) {
      setFiles({ q: term, entries: [], busy: false });
      return;
    }
    const ctl = new AbortController();
    setFiles((f) => ({ ...f, busy: true }));
    const t = setTimeout(() => {
      getWithin<{ entries: FileEntry[] }>(`/api/files/search?q=${encodeURIComponent(term)}&limit=${fileLimit}`, 5000, ctl.signal)
        .then((r) => setFiles({ q: term, entries: r.entries ?? [], busy: false }))
        .catch(() => !ctl.signal.aborted && setFiles({ q: term, entries: [], busy: false }));
    }, 250);
    return () => { clearTimeout(t); ctl.abort(); };
  }, [q, fileLimit]);

  // Contents: the full-text index of the NAS, searched the same way.
  const [content, setContent] = useState<{ q: string; hits: ContentHit[]; busy: boolean }>({ q: "", hits: [], busy: false });
  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) {
      setContent({ q: term, hits: [], busy: false });
      return;
    }
    const ctl = new AbortController();
    setContent((c) => ({ ...c, busy: true }));
    const t = setTimeout(() => {
      getWithin<{ hits: ContentHit[] }>(`/api/files/fulltext?q=${encodeURIComponent(term)}&limit=${fileLimit === 8 ? 5 : fileLimit}`, 5000, ctl.signal)
        .then((r) => setContent({ q: term, hits: r.hits ?? [], busy: false }))
        .catch(() => !ctl.signal.aborted && setContent({ q: term, hits: [], busy: false }));
    }, 250);
    return () => { clearTimeout(t); ctl.abort(); };
  }, [q, fileLimit]);

  // Files by the name of their shared label ("To check"…).
  const [labeled, setLabeled] = useState<{ q: string; hits: LabeledHit[]; busy: boolean }>({ q: "", hits: [], busy: false });
  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) {
      setLabeled({ q: term, hits: [], busy: false });
      return;
    }
    const ctl = new AbortController();
    setLabeled((c) => ({ ...c, busy: true }));
    const t = setTimeout(() => {
      getWithin<{ hits: LabeledHit[] }>(`/api/files/labeled?q=${encodeURIComponent(term)}&limit=${fileLimit === 8 ? 6 : fileLimit}`, 5000, ctl.signal)
        .then((r) => setLabeled({ q: term, hits: r.hits ?? [], busy: false }))
        .catch(() => !ctl.signal.aborted && setLabeled({ q: term, hits: [], busy: false }));
    }, 250);
    return () => { clearTimeout(t); ctl.abort(); };
  }, [q, fileLimit]);

  // The items of the apps (notes, recipes, papers…), searched by the NAS.
  const [items, setItems] = useState<{ q: string; hits: AppItemHit[]; busy: boolean }>({ q: "", hits: [], busy: false });
  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) {
      setItems({ q: term, hits: [], busy: false });
      return;
    }
    const ctl = new AbortController();
    setItems((c) => ({ ...c, busy: true }));
    const t = setTimeout(() => {
      getWithin<{ hits: AppItemHit[] }>(`/api/search/apps?q=${encodeURIComponent(term)}&limit=${appLimit}`, 5000, ctl.signal)
        .then((r) => setItems({ q: term, hits: r.hits ?? [], busy: false }))
        .catch(() => !ctl.signal.aborted && setItems({ q: term, hits: [], busy: false }));
    }, 250);
    return () => { clearTimeout(t); ctl.abort(); };
  }, [q, appLimit]);

  // Help articles: the guide of the language in use, loaded at the first search.
  const [guide, setGuide] = useState<HelpSection[] | null>(null);
  const wantHelp = q.trim().length >= 2;
  useEffect(() => {
    if (!wantHelp || guide) return;
    let live = true;
    (lang === "fr" ? import("../../../docs/GUIDE.fr.md?raw") : import("../../../docs/GUIDE.md?raw"))
      .then((m) => live && setGuide(parseGuide(m.default)), () => live && setGuide([]));
    return () => { live = false; };
  }, [wantHelp, guide]);

  const groups = useMemo(() => {
    const term = q.trim();
    if (!term) return [];
    const by: Record<Group, Hit[]> = { apps: [], settings: [], shares: [], files: [], labeled: [], content: [], appdata: [], help: [], vms: [], docker: [], users: [] };
    for (const h of rank(term, statics)) by[h.group].push(h);
    by.shares = rank(term, (shares.data ?? []).map((s): Hit => ({
      key: "share-" + s.name, labels: [s.name], keywords: s.description ? [s.description] : [], sub: s.path, icon: <Share2 size={18} />,
      run: done(() => { openPage("/files"); postIntent({ page: "files", dir: s.path }); }),
    })));
    by.files = files.q === term ? files.entries.map((e): Hit => {
      const dir = e.dir ? e.path : e.path.slice(0, e.path.lastIndexOf("/")) || "/";
      return {
        key: "file-" + e.path, labels: [e.name], sub: e.path.replace(/^\/srv\/strata\//, ""), icon: e.dir ? <Folder size={18} className="text-accent" /> : <File size={18} />,
        run: done(() => { openPage("/files"); postIntent({ page: "files", dir, file: e.dir ? undefined : e }); }),
      };
    }) : [];
    by.labeled = labeled.q === term ? labeled.hits.map((h): Hit => {
      const dir = h.dir ? h.path : h.path.slice(0, h.path.lastIndexOf("/")) || "/";
      return {
        key: "labeled-" + h.path, labels: [h.name], sub: `${h.label.name} · ${h.path.replace(/^\/srv\/strata\//, "")}`,
        icon: <Tag size={18} style={{ color: labelHex[h.label.color] ?? labelHex.gray }} />,
        run: done(() => {
          openPage("/files");
          postIntent({ page: "files", dir, file: h.dir ? undefined : { name: h.name, path: h.path, dir: false, size: h.size, mode: "", modTime: h.modTime, link: false } });
        }),
      };
    }) : [];
    by.content = content.q === term ? content.hits.map((h): Hit => {
      const dir = h.path.slice(0, h.path.lastIndexOf("/")) || "/";
      return {
        key: "content-" + h.path, labels: [h.name], sub: h.path.replace(/^\/srv\/strata\//, ""), snippet: h.snippet || undefined, icon: <FileText size={18} />,
        run: done(() => { openPage("/files"); postIntent({ page: "files", dir, file: { name: h.name, path: h.path, dir: false, size: h.size, mode: "", modTime: h.modTime, link: false } }); }),
      };
    }) : [];
    by.appdata = items.q === term ? items.hits.flatMap((h): Hit[] => {
      const path = APP_PAGES[h.app];
      const found = path ? appForPath(path) : undefined;
      if (!path || !found) return [];
      return [{
        key: `item-${h.app}-${h.id}`, labels: [h.title || found.app.title], sub: found.app.title, snippet: h.snippet || undefined,
        icon: <AppIcon app={found.app} size={26} />,
        run: done(() => { openPage(path); postIntent({ page: "item", app: h.app, id: h.id }); }),
      }];
    }) : [];
    by.help = guide && term.length >= 2 ? searchHelp(guide, term, 30).map(({ section, snippet }): Hit => ({
      key: "help-" + section.anchor, labels: [section.title], sub: section.chapter ?? tr("User guide"), snippet, icon: <BookOpen size={18} />,
      run: done(() => { openPage("/help"); postIntent({ page: "help", anchor: section.anchor }); }),
    })) : [];
    if (admin) {
      by.vms = rank(term, [
        ...(vms.data?.vms ?? []).map((v): Hit => ({ key: "vm-" + v.name, labels: [v.name], keywords: [tr("virtual machine"), v.os ?? ""], sub: v.template ? tr("Template") : tr("Virtual machine"), icon: <Monitor size={18} />, run: done(() => { openPage("/vms"); postIntent({ page: "vms", kind: "vm", name: v.name }); }) })),
        ...(lxc.data?.containers ?? []).map((c): Hit => ({ key: "lxc-" + c.name, labels: [c.name], keywords: [c.image.distro, "lxc"], sub: tr("Container (LXC)"), icon: <Box size={18} />, run: done(() => { openPage("/vms"); postIntent({ page: "vms", kind: "lxc", name: c.name }); }) })),
      ]);
      by.docker = rank(term, (Array.isArray(docker.data) ? docker.data : []).map((c): Hit => {
        const name = (c.Names[0] ?? c.Id).replace(/^\//, "");
        return { key: "dk-" + c.Id, labels: [name], keywords: [c.Image], sub: c.Image, icon: <ContainerIcon size={18} />, run: done(() => { openPage("/docker/containers"); postIntent({ page: "docker", name }); }) };
      }));
      by.users = rank(term, (users.data ?? []).map((u): Hit => ({ key: "user-" + u.username, labels: [u.username, u.fullName], keywords: u.email ? [u.email] : [], sub: u.fullName || u.email, icon: <UserIcon size={18} />, run: done(() => { openPage("/users"); postIntent({ page: "users", name: u.username }); }) })));
    }
    // Under All, "More ›" when a group has more, or when the NAS gave as many as it was asked.
    const asked: Partial<Record<Group, number>> = { files: 8, labeled: 6, content: 5 };
    return GROUPS.filter((g) => inCategory(g.id, cat)).map((g) => ({
      ...g,
      hits: by[g.id].slice(0, groupLimit(g.max, cat)),
      more: cat === "all" && (by[g.id].length > g.max || (!!asked[g.id] && by[g.id].length >= asked[g.id]!)),
    })).filter((g) => g.hits.length > 0);
  }, [q, cat, statics, shares.data, files, labeled, content, items, guide, vms.data, lxc.data, docker.data, users.data, admin]);

  const flat = groups.flatMap((g) => g.hits);
  useEffect(() => setSel(0), [q, cat]);
  useEffect(() => {
    listRef.current?.querySelector(`[data-i="${sel}"]`)?.scrollIntoView({ block: "nearest" });
  }, [sel]);
  const loading = files.busy || labeled.busy || content.busy || items.busy || (q.trim().length > 0 && (shares.isLoading || (admin && (vms.isLoading || users.isLoading))));
  // Grey rows while the NAS still searches what the chosen chip shows.
  const under = (c: Category) => cat === "all" || cat === c;
  const pending = q.trim().length >= 2 && ((under("files") && (files.busy || labeled.busy || content.busy)) || (under("apps") && items.busy) || (under("help") && !guide));
  const chips: Record<Category, string> = { all: tr("All results"), files: tr("Files"), apps: tr("Apps"), settings: tr("Settings"), help: tr("Help"), system: tr("System") };

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") { e.preventDefault(); setSel((s) => Math.min(flat.length - 1, s + 1)); }
    else if (e.key === "ArrowUp") { e.preventDefault(); setSel((s) => Math.max(0, s - 1)); }
    else if (e.key === "Enter") { e.preventDefault(); flat[sel]?.run(); }
    else if (e.key === "Escape") { e.preventDefault(); onClose(); }
  };

  let i = -1;
  // In a portal: the desktop's top bar has a backdrop blur, which would make it
  // the containing block of this fixed overlay and squash it to the bar's height.
  return createPortal(
    <div className="fixed inset-0 z-[10000] flex items-start justify-center bg-black/45 px-3 pt-[8vh] text-fg backdrop-blur-sm max-sm:pt-3" onMouseDown={onClose}>
      <div role="dialog" aria-modal="true" aria-label={tr("Search")} data-search-overlay className="card card-raised flex max-h-[78vh] w-[720px] max-w-full flex-col overflow-hidden max-sm:max-h-[calc(100vh-1.5rem)]" onMouseDown={(e) => e.stopPropagation()}>
        <div className="flex items-center gap-2 border-b border-line px-4">
          <Search size={18} className="shrink-0 text-muted" />
          <input
            autoFocus
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={onKey}
            placeholder={tr("Search files, their contents, apps, settings…")}
            aria-label={tr("Search")}
            role="combobox"
            aria-expanded={flat.length > 0}
            aria-controls="global-search-results"
            aria-activedescendant={flat[sel] ? `gs-${sel}` : undefined}
            className="h-14 min-w-0 flex-1 bg-transparent text-[15px] outline-none"
          />
          {loading && <Loader2 size={16} className="animate-spin text-muted" />}
          {admin && (
            <button type="button" onClick={done(() => openPage("/system/indexing"))} title={tr("Search settings")} aria-label={tr("Search settings")} data-search-settings
              className="rounded-md p-1.5 text-muted outline-none hover:bg-panel-2 hover:text-fg focus-visible:ring-2 focus-visible:ring-accent">
              <Settings size={16} />
            </button>
          )}
        </div>
        <div role="group" aria-label={tr("Search in")} className="flex gap-1.5 overflow-x-auto border-b border-line px-3 py-2 [scrollbar-width:none]">
          {categoriesFor(admin).map((c) => (
            <button key={c} type="button" aria-pressed={cat === c} data-search-chip={c} onClick={() => setCat(c)}
              className={cx("shrink-0 rounded-full px-3 py-1 text-[12.5px] outline-none transition focus-visible:ring-2 focus-visible:ring-accent", cat === c ? "bg-accent text-white" : "bg-panel-2 text-muted hover:text-fg")}>
              {chips[c]}
            </button>
          ))}
        </div>
        <div ref={listRef} id="global-search-results" role="listbox" aria-label={tr("Results")} className="min-h-0 flex-1 overflow-y-auto p-2">
          {!q.trim() && (
            <div className="flex flex-col items-center px-3 py-10 text-center text-muted">
              <span className="mb-3 flex h-14 w-14 items-center justify-center rounded-2xl bg-accent-soft text-accent"><Search size={26} /></span>
              <div className="text-[14px] font-medium text-fg">{tr("Search everything on this NAS")}</div>
              <div className="mt-1 text-[12.5px]">{tr("Type to search. ↑ ↓ to move, Enter to open, Esc to close.")}</div>
            </div>
          )}
          {q.trim() && flat.length === 0 && !loading && !pending && <div className="px-3 py-6 text-center text-muted text-[13px]">{tr("No results")}</div>}
          {groups.map((g) => (
            <div key={g.id} className="mb-1" data-search-group={g.id}>
              <div className="flex items-center px-3 pb-1 pt-2">
                <span className="flex-1 text-[11px] font-semibold uppercase tracking-wider text-muted">{g.label}</span>
                {g.more && (
                  <button type="button" onClick={() => setCat(categoryOfGroup(g.id))} data-search-more={g.id}
                    className="flex items-center rounded px-1.5 text-[12px] text-accent outline-none hover:underline focus-visible:ring-2 focus-visible:ring-accent">
                    {tr("More")} <ChevronRight size={13} />
                  </button>
                )}
              </div>
              {g.hits.map((h) => {
                i++;
                const n = i;
                return (
                  <button
                    key={h.key}
                    id={`gs-${n}`}
                    data-i={n}
                    role="option"
                    aria-selected={n === sel}
                    type="button"
                    onMouseMove={() => n !== sel && setSel(n)}
                    onClick={h.run}
                    className={cx("flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left", n === sel ? "bg-accent-soft" : "hover:bg-panel-2")}
                  >
                    <span className="flex w-[26px] shrink-0 justify-center text-muted">{h.icon}</span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[13.5px]"><Marked text={h.title ?? h.labels[0]} q={q} /></span>
                      {h.sub && <span className={cx("block text-muted text-[11.5px]", !h.key.startsWith("other-") && "truncate")}>{h.sub}</span>}
                      {h.snippet && <span className="mt-0.5 line-clamp-2 block text-[12px] text-fg/80"><Marked text={h.snippet} q={q} /></span>}
                    </span>
                  </button>
                );
              })}
            </div>
          ))}
          {pending && (
            <div aria-live="polite" data-search-pending>
              <div className="px-3 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-wider text-muted">{tr("Searching…")}</div>
              {[0, 1, 2].map((k) => (
                <div key={k} aria-hidden className="flex items-center gap-3 px-3 py-2">
                  <span className="h-[26px] w-[26px] shrink-0 animate-pulse rounded-md bg-panel-2" />
                  <span className="flex-1 space-y-1.5">
                    <span className="block h-3 animate-pulse rounded bg-panel-2" style={{ width: `${60 - k * 12}%` }} />
                    <span className="block h-2.5 animate-pulse rounded bg-panel-2/70" style={{ width: `${40 - k * 6}%` }} />
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

/** text with the words of q highlighted. */
function Marked({ text, q }: { text: string; q: string }) {
  return (
    <>
      {highlight(text, q).map((p, i) => (p.hit ? <mark key={i} className="rounded-sm bg-accent/25 px-0 text-inherit">{p.text}</mark> : <span key={i}>{p.text}</span>))}
    </>
  );
}
