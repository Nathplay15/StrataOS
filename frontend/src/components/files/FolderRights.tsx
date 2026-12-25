import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { User as UserIcon, Users as UsersIcon } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { useJobs } from "../../lib/jobs";
import { tr } from "../../lib/i18n";
import type { Group, Perm, Share, User } from "../../lib/types";
import { Button, ErrorBox, Select, Spinner } from "../ui";
import { PermPicker } from "../PermPicker";
import { ApplyInside, DEFAULT_APPLY, type ApplyMode } from "../ApplyInside";
import type { AclEntry } from "../PropertiesModal";

/** The base group of every StrataOS account ("All StrataOS users"). */
const BASE_GROUP = "strata";

const toPerm = (bits: string): Perm => (bits[1] === "w" ? "rw" : bits[0] === "r" ? "ro" : "none");
const toBits = (p: Perm) => (p === "rw" ? "rwx" : p === "ro" ? "r-x" : "---");
const key = (e: { type: string; name?: string }) => `${e.type}:${e.name ?? ""}`;

/** Who can open a folder inside a shared folder, for an administrator, in
 *  the words of the shared folders (read and write, read only, no access),
 *  and what the change does to what is inside (Merge, Overwrite, this
 *  folder only). Saved as the folder's POSIX ACL, its default ACL too (new
 *  files follow), then applied inside by a job. On the shared folder
 *  itself, its rights are those of the shared folder: they can only be
 *  applied inside from here. */
export function FolderRights({ path }: { path: string }) {
  const qc = useQueryClient();
  const { track } = useJobs();
  const aclq = useQuery({ queryKey: ["file-acl", path], queryFn: () => api.get<{ available: boolean; entries: AclEntry[] }>(`/api/files/acl${q({ path })}`) });
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/api/users") });
  const groups = useQuery({ queryKey: ["groups"], queryFn: () => api.get<Group[]>("/api/groups") });
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares") });
  const [edits, setEdits] = useState<AclEntry[] | null>(null);
  const [apply, setApply] = useState<ApplyMode>(DEFAULT_APPLY);
  const [password, setPassword] = useState("");
  const share = shares.data?.find((s) => s.path === path);

  const save = useAction((entries: AclEntry[]) => api.put<{ job?: unknown }>("/api/files/acl", { path, entries, inherit: true, apply }), {
    success: tr("Rights saved"),
    onDone: (r) => { if (r?.job) track(r.job); setEdits(null); qc.invalidateQueries({ queryKey: ["file-acl"] }); },
  });
  const applyShare = useAction(() => api.post("/api/files/acl/apply", { path, mode: apply, password: apply === "overwrite" ? password : undefined }));

  if (aclq.isLoading || shares.isLoading) return <Spinner />;
  if (aclq.data && !aclq.data.available) return null; // the raw editor below says why

  if (share) {
    return (
      <div data-folder-rights="share" className="space-y-3 py-3">
        <p className="text-[12.5px] text-muted">{tr("This is the shared folder {0}: who can open it is set in its settings. Here you can apply its rights to everything inside it.", share.name)}</p>
        <ApplyInside value={apply} onChange={setApply} wholeShare password={password} onPassword={setPassword} />
        <Button size="sm" variant="primary" disabled={apply === "none"} loading={applyShare.isPending} onClick={() => applyShare.mutate()} data-apply-now>{tr("Apply inside now")}</Button>
        <ErrorBox error={applyShare.error} />
      </div>
    );
  }

  const current = edits ?? aclq.data?.entries ?? [];
  const named = current.filter((e) => (e.type === "user" || e.type === "group") && e.name);
  const label = (e: AclEntry) => (e.type === "group" ? (e.name === BASE_GROUP ? tr("All StrataOS users") : tr("Group {0}", e.name!)) : users.data?.find((u) => u.username === e.name)?.fullName || e.name!);
  const setNamed = (e: AclEntry, p?: Perm) => {
    const rest = current.filter((x) => key(x) !== key(e));
    setEdits(p ? [...rest, { ...e, perms: toBits(p) }] : rest);
  };
  const taken = new Set(named.map(key));
  const addable = [
    ...(users.data ?? []).map((u) => ({ type: "user" as const, name: u.username, label: u.fullName ? `${u.fullName} (${u.username})` : u.username })),
    { type: "group" as const, name: BASE_GROUP, label: tr("All StrataOS users") },
    ...(groups.data ?? []).filter((g) => !g.system).map((g) => ({ type: "group" as const, name: g.name, label: tr("Group {0}", g.name) })),
  ].filter((o) => !taken.has(key(o)));
  const entries = (): AclEntry[] => {
    const base = current.filter((e) => !e.name && e.type !== "mask");
    return [...base, ...named, ...(named.length ? [{ type: "mask" as const, perms: "rwx" }] : [])];
  };

  return (
    <div data-folder-rights="folder" className="space-y-3 py-3">
      <div className="text-[13px] font-medium">{tr("Who can open this folder")}</div>
      {!named.length ? <p className="text-[12.5px] text-muted">{tr("No one is named here: the rights of the shared folder apply.")}</p> : (
        <div className="divide-y divide-line rounded-[var(--radius-card)] border border-line">
          {named.map((e) => (
            <div key={key(e)} data-right={key(e)} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-3 py-2">
              <span className="flex min-w-0 items-center gap-2 text-[13px]">{e.type === "group" ? <UsersIcon size={15} className="shrink-0 text-accent" /> : <UserIcon size={15} className="shrink-0 text-muted" />}<span className="truncate">{label(e)}</span></span>
              <PermPicker label={label(e)} value={toPerm(e.perms)} onChange={(p) => setNamed(e, p)} />
            </div>
          ))}
        </div>
      )}
      {addable.length > 0 && (
        <Select aria-label={tr("Add a person or group")} value="" onChange={(ev) => { const o = addable.find((x) => key(x) === ev.target.value); if (o) setNamed({ type: o.type, name: o.name, perms: "r-x" }, "ro"); }}>
          <option value="">{tr("Add a person or group…")}</option>
          {addable.map((o) => <option key={key(o)} value={key(o)}>{o.label}</option>)}
        </Select>
      )}
      <ApplyInside value={apply} onChange={setApply} />
      <div className="flex flex-wrap gap-2">
        {edits ? (
          <>
            <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate(entries())} data-save-rights>{tr("Save rights")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setEdits(null)}>{tr("Cancel")}</Button>
          </>
        ) : (
          <Button size="sm" disabled={apply === "none" || !named.length} loading={applyShare.isPending} onClick={() => applyShare.mutate()} data-apply-now>{tr("Apply inside now")}</Button>
        )}
      </div>
      <ErrorBox error={aclq.error ?? save.error ?? applyShare.error} />
    </div>
  );
}
