import { useEffect, type ReactNode } from "react";
import { ArrowLeft } from "lucide-react";
import { Badge, Button, Card } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";

// Where an App Center app comes from, and what that means:
// - built in: a part of StrataOS (a page, or a component its page installs);
// - package: a Debian package installed on the system (Kodi, RetroArch…);
// - container: a Docker container (Compose stack) of the catalog.
// Simple mode keeps the badge plain ("Built-in" / "App"); the details of
// an app give the technical word and what it implies either way.

export type AppKind = "builtin" | "package" | "container";

/** The kind filter: one kind, or "app" (package or container, simple mode). */
export type KindFilter = "" | AppKind | "app";

export const kindMatches = (f: KindFilter, k: AppKind) => !f || f === k || (f === "app" && k !== "builtin");

export function kindLabel(kind: AppKind, simple: boolean): string {
  if (kind === "builtin") return simple ? tr("Built-in") : tr("Built into StrataOS");
  if (simple) return tr("App");
  return kind === "package" ? tr("Package") : "Docker";
}

export function KindBadge({ kind }: { kind: AppKind }) {
  const simple = simpleMode(useUILevel());
  return <Badge tone={kind === "builtin" ? "accent" : "neutral"} title={kindText(kind)}>{kindLabel(kind, simple)}</Badge>;
}

/** What the kind of an app means, in plain words (details of an app). */
export function kindText(kind: AppKind): string {
  if (kind === "builtin") return tr("Part of StrataOS: updated with the NAS. What it needs is installed from the system's Debian packages, from this page.");
  if (kind === "package") return tr("Installed as a Debian package: it runs directly on the system of the NAS and is updated with its system updates.");
  return tr("Runs in a Docker container (a Compose stack): kept apart from the system, it only sees the folders and ports it is given. Updated from the App Center; uninstalling removes it cleanly.");
}

/** "proprietary": closed source (Plex, Emby). */
export const proprietary = (license?: string) => license?.toLowerCase() === "proprietary";

export function LicenseBadge({ license }: { license?: string }) {
  return proprietary(license) ? <Badge tone="warn" title={tr("Closed source: some features may need a paid account.")}>{tr("Proprietary")}</Badge> : null;
}

/** The details page of an app (replaces the grid): back, icon, name,
 *  badges, its buttons (install, open, update, uninstall…), then what it
 *  is, how it is installed, its license and what to know first.
 *  Escape goes back to the list, unless a dialog is open. */
export function AppDetailsPage({ onBack, title, icon, badges, description, kind, license, before, actions, children }: {
  onBack: () => void; title: string; icon: ReactNode; badges?: ReactNode; description: string; kind: AppKind; license?: string; before?: string; actions?: ReactNode; children?: ReactNode;
}) {
  const simple = simpleMode(useUILevel());
  useEffect(() => {
    const key = (e: KeyboardEvent) => { if (e.key === "Escape" && !document.querySelector("[role=dialog][aria-modal]")) onBack(); };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [onBack]);
  return (
    <div className="space-y-5 text-[13.5px]" data-app-details>
      <Button size="sm" variant="ghost" icon={<ArrowLeft size={15} />} onClick={onBack}>{tr("Back")}</Button>
      <Card>
        <div className="flex flex-wrap items-start gap-4">
          {icon}
          <div className="min-w-0 flex-1">
            <h2 className="text-[18px] font-semibold tracking-tight">{title}</h2>
            <div className="mt-1 flex flex-wrap gap-1.5">{badges}<KindBadge kind={kind} /><LicenseBadge license={license} /></div>
          </div>
          {actions && <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto" data-app-actions>{actions}</div>}
        </div>
      </Card>
      <Card>
        <div className="space-y-4">
          <p>{description}</p>
          <div>
            <h3 className="mb-1 text-[13px] font-semibold">{tr("How it is installed")}{simple && kind !== "builtin" ? ` (${kind === "package" ? tr("Debian package") : "Docker"})` : ""}</h3>
            <p className="text-muted">{kindText(kind)}</p>
          </div>
          {license && (
            <div>
              <h3 className="mb-1 text-[13px] font-semibold">{tr("License")}</h3>
              <p className="text-muted">{proprietary(license) ? tr("Proprietary software: its code is closed; some features may need a paid account.") : tr("Open source ({0}).", license)}</p>
            </div>
          )}
          {before && (
            <div>
              <h3 className="mb-1 text-[13px] font-semibold">{tr("Before installing")}</h3>
              <p className="text-muted">{before}</p>
            </div>
          )}
          {children}
        </div>
      </Card>
    </div>
  );
}

/** The apps most homes install first ("The essentials" row), from the catalog. */
export const ESSENTIALS = ["jellyfin", "immich", "homeassistant", "nextcloud", "adguard", "vaultwarden"];

/** Fewer, plainer shelves than the catalog's categories. */
export const SHELVES: { id: string; label: string; categories: string[] }[] = [
  { id: "media", label: tr("Photos, films and music"), categories: ["Media", "Photos"] },
  { id: "files", label: tr("Files and backup"), categories: ["Files", "Sync", "Cloud", "Backup"] },
  { id: "home", label: tr("Home and network"), categories: ["Home automation", "Network", "Surveillance"] },
  { id: "tools", label: tr("Everyday tools"), categories: ["Productivity", "AI", "Security"] },
  { id: "downloads", label: tr("Downloads"), categories: ["Downloads"] },
  { id: "expert", label: tr("For experts"), categories: ["Development", "Monitoring"] },
];

/** The shelf of a catalog category ("other" for one not listed above). */
export const shelfOf = (category: string) => SHELVES.find((s) => s.categories.includes(category))?.id ?? "other";
