import { useEffect, useRef, useState } from "react";
import { Pencil } from "lucide-react";
import { tr } from "../lib/i18n";
import { Button, IconButton, Input, Modal } from "../components/ui";
import { AppIcon, type AppDef } from "./apps";
import { WebAppIcon, type WebApp } from "./Launchpad";
import { FAMILY_GROUP, type IconGroup } from "./groups";

/** The name shown for a group: its own, or the default one. */
export const groupName = (g: IconGroup) => g.name || (g.id === FAMILY_GROUP ? tr("Family") : tr("Group"));

/** A member of a group: an app of the registry or an App Center web app. */
export type Member = { kind: "app"; id: string; app: AppDef } | { kind: "web"; id: string; app: WebApp };

/** The icon of a group on the desktop: a frosted tile with its first icons. */
export function GroupTile({ members, size = 56 }: { members: Member[]; size?: number }) {
  const mini = Math.round(size * 0.34);
  return (
    <div aria-hidden className="grid shrink-0 grid-cols-2 place-items-center gap-[3px] border border-white/30 bg-white/25 p-[6px] shadow-lg backdrop-blur-md" style={{ width: size, height: size, borderRadius: size * 0.28 }}>
      {members.slice(0, 4).map((m) => (m.kind === "app" ? <AppIcon key={m.id} app={m.app} size={mini} /> : <WebAppIcon key={m.id} app={m.app} size={mini} />))}
    </div>
  );
}

/**
 * A group opened: its icons in a small window over the desktop. Click to
 * open, right-click for the icon's menu; Escape or a click outside closes.
 */
export function GroupPopup({ group, members, onOpen, onItemMenu, onRename, onClose }: {
  group: IconGroup;
  members: Member[];
  onOpen: (m: Member) => void;
  onItemMenu: (m: Member, e: React.MouseEvent) => void;
  onRename: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector<HTMLElement>("[data-member]")?.focus();
    const h = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, [onClose]);
  return (
    <div className="absolute inset-0 z-[5] flex items-center justify-center bg-black/25 backdrop-blur-[2px]" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div ref={ref} role="dialog" aria-label={groupName(group)} data-group-popup={group.id} className="card card-raised w-[min(520px,90vw)] p-4 text-fg">
        <div className="mb-3 flex items-center gap-2">
          <h2 className="min-w-0 flex-1 truncate text-[15px] font-semibold">{groupName(group)}</h2>
          <IconButton title={tr("Rename")} onClick={onRename}><Pencil size={15} /></IconButton>
        </div>
        <div className="grid max-h-[60vh] grid-cols-[repeat(auto-fill,minmax(96px,1fr))] gap-2 overflow-y-auto">
          {members.map((m) => {
            const title = m.kind === "app" ? m.app.title : m.app.name;
            return (
              <button key={m.id} type="button" data-member={m.id} onClick={() => onOpen(m)} onContextMenu={(e) => { e.preventDefault(); e.stopPropagation(); onItemMenu(m, e); }}
                title={m.kind === "web" ? tr("{0} (opens in a new tab)", title) : title}
                className="flex flex-col items-center gap-1.5 rounded-xl px-1 py-2 text-center outline-none hover:bg-field focus-visible:ring-2 focus-visible:ring-accent">
                {m.kind === "app" ? <AppIcon app={m.app} size={48} /> : <WebAppIcon app={m.app} size={48} />}
                <span className="line-clamp-2 text-[12px] leading-tight">{title}</span>
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}

/** Renaming a group. */
export function RenameGroup({ group, onSave, onClose }: { group: IconGroup; onSave: (name: string) => void; onClose: () => void }) {
  const [name, setName] = useState(groupName(group));
  const ok = name.trim().length > 0;
  const submit = () => ok && onSave(name);
  return (
    <Modal open onClose={onClose} title={tr("Rename the group")} footer={<>
      <Button onClick={onClose}>{tr("Cancel")}</Button>
      <Button variant="primary" disabled={!ok} onClick={submit}>{tr("Save")}</Button>
    </>}>
      <Input autoFocus aria-label={tr("Name")} value={name} maxLength={40} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && submit()} />
    </Modal>
  );
}
