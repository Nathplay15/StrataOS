import { useState } from "react";
import type { Group, Perm, Share, User } from "../lib/types";
import { tr } from "../lib/i18n";
import { accessOf, whoLabel } from "../lib/shares";
import { Badge, Field, Modal, Select, Tabs } from "./ui";

type Mode = "user" | "group" | "share";

function PermBadge({ perm }: { perm?: Perm }) {
  if (!perm) return <span className="text-muted">{tr("Not set")}</span>;
  return perm === "rw" ? <Badge tone="ok">{tr("Read and write")}</Badge> : perm === "ro" ? <Badge tone="accent">{tr("Read only")}</Badge> : <Badge tone="danger">{tr("No access")}</Badge>;
}

/** Where a person's right comes from, in words. */
function source(a: { via?: string; capped?: boolean }, own: boolean): string {
  const from = own ? tr("Own right") : a.via ? tr("Through {0}", whoLabel(a.via)) : tr("No right given");
  return a.capped ? `${from} · ${tr("read-only folder (quota reached or trap file)")}` : from;
}

/** Read-only view of the rights: one user, one group or one shared folder at
 *  a time, with what really applies and where it comes from. */
export function PermissionViewer({ users, groups, shares, onClose, initial }: { users: User[]; groups: Group[]; shares: Share[]; onClose: () => void; initial?: { mode: Mode; name: string } }) {
  const [mode, setMode] = useState<Mode>(initial?.mode ?? "user");
  const [pick, setPick] = useState<Record<Mode, string>>({ user: initial?.mode === "user" ? initial.name : users[0]?.username ?? "", group: initial?.mode === "group" ? initial.name : groups[0]?.name ?? "", share: initial?.mode === "share" ? initial.name : shares[0]?.name ?? "" });
  const cur = pick[mode];
  const choices = mode === "user" ? users.map((u) => ({ id: u.username, label: u.fullName ? `${u.fullName} (${u.username})` : u.username })) : mode === "group" ? groups.map((g) => ({ id: g.name, label: g.name })) : shares.map((s) => ({ id: s.name, label: s.name }));
  const user = users.find((u) => u.username === cur);
  const share = shares.find((s) => s.name === cur);

  let rows: { key: string; name: string; perm?: Perm; note: string }[] = [];
  if (mode === "user" && user) {
    rows = shares.map((sh) => { const a = accessOf(sh, user.username, user.groups); return { key: sh.name, name: sh.name, perm: a.perm, note: source(a, !!sh.permissions[user.username]) }; });
  } else if (mode === "group" && cur) {
    rows = shares.map((sh) => ({ key: sh.name, name: sh.name, perm: sh.permissions["@" + cur], note: sh.guest ? tr("Guest access is on for this folder") : "" }));
  } else if (mode === "share" && share) {
    rows = users.map((u) => { const a = accessOf(share, u.username, u.groups); return { key: u.username, name: u.fullName ? `${u.fullName} (${u.username})` : u.username, perm: a.perm, note: source(a, !!share.permissions[u.username]) }; });
  }

  return (
    <Modal open onClose={onClose} title={tr("Permission viewer")} wide>
      <div data-permission-viewer>
        <Tabs value={mode} onChange={setMode} tabs={[{ id: "user", label: tr("By user") }, { id: "group", label: tr("By group") }, { id: "share", label: tr("By shared folder") }]} />
        <Field label={mode === "user" ? tr("User") : mode === "group" ? tr("Group") : tr("Shared folder")}>
          <Select value={cur} onChange={(e) => setPick({ ...pick, [mode]: e.target.value })}>
            {choices.map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
          </Select>
        </Field>
        <p className="mt-2 text-[12px] text-muted">{mode === "group" ? tr("The right given to the group itself. Its members may have their own right, which comes first.") : tr("What really applies: a person's own right first, otherwise the best right of their groups.")}</p>
        {!rows.length ? <p className="mt-4 text-[13px] text-muted">{tr("Nothing to show.")}</p> : (
          <div className="mt-3 divide-y divide-line rounded-[var(--radius-card)] border border-line">
            {rows.map((r) => (
              <div key={r.key} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5 text-[13px]">
                <div className="min-w-[140px] flex-1">
                  <div className="font-medium">{r.name}</div>
                  {r.note && <div className="text-[11.5px] text-muted">{r.note}</div>}
                </div>
                <PermBadge perm={r.perm} />
              </div>
            ))}
          </div>
        )}
      </div>
    </Modal>
  );
}
