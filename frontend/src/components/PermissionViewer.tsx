import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import type { Group, Perm, Share, User } from "../lib/types";
import { api, q } from "../lib/api";
import { tr } from "../lib/i18n";
import { whoLabel } from "../lib/shares";
import { Badge, ErrorBox, Field, Input, Modal, Select, Spinner, Tabs } from "./ui";

type Mode = "user" | "group" | "share";

/** One right as the server applies it (GET /api/permissions/effective). */
export type EffRight = { share?: string; user?: string; fullName?: string; perm: Perm | ""; via?: string; own?: boolean; capped?: boolean; admin?: boolean };

function PermBadge({ perm }: { perm?: Perm | "" }) {
  if (!perm) return <span className="text-muted">{tr("No access")}</span>;
  return perm === "rw" ? <Badge tone="ok">{tr("Read and write")}</Badge> : perm === "ro" ? <Badge tone="accent">{tr("Read only")}</Badge> : <Badge tone="danger">{tr("No access")}</Badge>;
}

/** Where a right comes from, in words. */
export function rightSource(a: EffRight): string {
  const from = a.own ? tr("Own right") : a.via ? tr("Through {0}", whoLabel(a.via)) : tr("No right given");
  const parts = [from];
  if (a.capped) parts.push(tr("read-only folder (quota reached or trap file)"));
  if (a.admin) parts.push(tr("administrator: also reaches every folder from this interface"));
  return parts.join(" · ");
}

const matches = (text: string, needle: string) => text.toLowerCase().includes(needle.trim().toLowerCase());

/** Read-only view of the rights, as the server applies them: one user (every
 *  shared folder, and through which group), one shared folder (every user),
 *  or what a group itself is given. A search field narrows the choice and
 *  the list. */
export function PermissionViewer({ users, groups, shares, onClose, initial }: { users: User[]; groups: Group[]; shares: Share[]; onClose: () => void; initial?: { mode: Mode; name: string } }) {
  const [mode, setMode] = useState<Mode>(initial?.mode ?? "user");
  const [pick, setPick] = useState<Record<Mode, string>>({ user: initial?.mode === "user" ? initial.name : users[0]?.username ?? "", group: initial?.mode === "group" ? initial.name : groups[0]?.name ?? "", share: initial?.mode === "share" ? initial.name : shares[0]?.name ?? "" });
  const [search, setSearch] = useState("");
  const cur = pick[mode];
  const all = mode === "user" ? users.map((u) => ({ id: u.username, label: u.fullName ? `${u.fullName} (${u.username})` : u.username })) : mode === "group" ? groups.map((g) => ({ id: g.name, label: g.name })) : shares.map((s) => ({ id: s.name, label: s.name }));
  const choices = search.trim() ? all.filter((c) => matches(c.label, search) || c.id === cur) : all;

  const eff = useQuery({
    queryKey: ["permissions-effective", mode, cur],
    queryFn: () => api.get<EffRight[]>(`/api/permissions/effective${q(mode === "user" ? { user: cur } : { share: cur })}`),
    enabled: mode !== "group" && !!cur,
  });

  let rows: { key: string; name: string; perm?: Perm | ""; note: string }[] = [];
  if (mode === "group" && cur) {
    rows = shares.map((sh) => ({ key: sh.name, name: sh.name, perm: sh.permissions["@" + cur], note: sh.guest ? tr("Guest access is on for this folder") : "" }));
  } else if (eff.data) {
    rows = eff.data.map((r) => {
      const u = r.user ? users.find((x) => x.username === r.user) : undefined;
      const name = r.share ?? (u?.fullName ? `${u.fullName} (${r.user})` : r.fullName ? `${r.fullName} (${r.user})` : r.user ?? "");
      return { key: r.share ?? r.user ?? "", name, perm: r.perm, note: rightSource(r) };
    });
  }
  // The search also narrows the list once something is picked.
  const shown = search.trim() && !choices.some((c) => matches(c.label, search)) ? rows.filter((r) => matches(r.name, search)) : rows;

  return (
    <Modal open onClose={onClose} title={tr("Permission viewer")} wide>
      <div data-permission-viewer>
        <Tabs value={mode} onChange={(m) => { setMode(m); setSearch(""); }} tabs={[{ id: "user", label: tr("By user") }, { id: "group", label: tr("By group") }, { id: "share", label: tr("By shared folder") }]} />
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("Search")}>
            <div className="relative">
              <Search size={14} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
              <Input className="pl-8" value={search} placeholder={mode === "share" ? tr("Shared folder or user") : tr("User or shared folder")} onChange={(e) => {
                const v = e.target.value;
                setSearch(v);
                const first = all.find((c) => v.trim() && matches(c.label, v));
                if (first) setPick((p) => ({ ...p, [mode]: first.id }));
              }} data-viewer-search />
            </div>
          </Field>
          <Field label={mode === "user" ? tr("User") : mode === "group" ? tr("Group") : tr("Shared folder")}>
            <Select value={cur} onChange={(e) => setPick({ ...pick, [mode]: e.target.value })}>
              {choices.map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
            </Select>
          </Field>
        </div>
        <p className="mt-2 text-[12px] text-muted">{mode === "group" ? tr("The right given to the group itself. Its members may have their own right, which comes first.") : tr("What really applies: a person's own right first, otherwise the best right of their groups. A folder inside may have rights of its own (Files › Properties › Permissions).")}</p>
        <ErrorBox error={eff.error} />
        {eff.isLoading && mode !== "group" ? <Spinner /> : !shown.length ? <p className="mt-4 text-[13px] text-muted">{tr("Nothing to show.")}</p> : (
          <div className="mt-3 divide-y divide-line rounded-[var(--radius-card)] border border-line">
            {shown.map((r) => (
              <div key={r.key} data-viewer-row={r.key} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5 text-[13px]">
                <div className="min-w-[140px] flex-1">
                  <div className="font-medium">{r.name}</div>
                  {r.note && <div className="text-[11.5px] text-muted">{r.note}</div>}
                </div>
                {mode === "group" && !r.perm ? <span className="text-muted">{tr("Not set")}</span> : <PermBadge perm={r.perm} />}
              </div>
            ))}
          </div>
        )}
      </div>
    </Modal>
  );
}
