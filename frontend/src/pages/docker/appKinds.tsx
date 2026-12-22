import type { ReactNode } from "react";
import { Badge, Modal } from "../../components/ui";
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

/** The details of an app: what it is, how it is installed, its license, what to know first. */
export function AppDetails({ open, onClose, title, icon, description, kind, license, before, footer, children }: {
  open: boolean; onClose: () => void; title: string; icon: ReactNode; description: string; kind: AppKind; license?: string; before?: string; footer?: ReactNode; children?: ReactNode;
}) {
  const simple = simpleMode(useUILevel());
  return (
    <Modal open={open} onClose={onClose} wide title={<span className="flex items-center gap-3">{icon}{title}</span>} footer={footer}>
      <div className="space-y-4 text-[13.5px]" data-app-details>
        <div className="flex flex-wrap gap-1.5"><KindBadge kind={kind} /><LicenseBadge license={license} /></div>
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
    </Modal>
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
