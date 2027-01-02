import { lazy, Suspense, useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Info, ShieldPlus, Trash2 } from "lucide-react";
import { api, q } from "../lib/api";
import { useAction } from "../lib/hooks";
import { bytes, dateTime } from "../lib/format";
import { fileKind } from "../lib/filetypes";
import { Button, ErrorBox, Input, Modal, Select, Spinner, Tabs, useUI } from "./ui";
import { VersionsView } from "./VersionsModal";
import { SnapshotsView } from "./files/Snapshots";
import { locale, tr } from "../lib/i18n";
import type { Me, Share } from "../lib/types";
import { FolderRights } from "./files/FolderRights";

const ShareModal = lazy(() => import("./ShareModal").then((m) => ({ default: m.ShareModal })));

export type FileProps = {
  name: string;
  path: string;
  dir: boolean;
  link: boolean;
  linkTarget?: string;
  size: number;
  files?: number;
  dirs?: number;
  totalSize?: number;
  truncated?: boolean;
  mode: string;
  octal: string;
  owner: string;
  group: string;
  modTime: string;
  hash?: string;
  hashError?: string;
};

const kindLabel = (name: string, dir: boolean) => {
  if (dir) return tr("Folder");
  switch (fileKind(name)) {
    case "image": return tr("Image");
    case "video": return tr("Video");
    case "audio": return tr("Audio");
    case "pdf": return "PDF";
    case "archive": return tr("Archive");
    case "docx": case "document": return tr("Document");
    case "sheet": return tr("Spreadsheet");
    case "text": case "markdown": return tr("Text");
  }
  return tr("Other");
};

const Row = ({ label, children }: { label: string; children: React.ReactNode }) => (
  <div className="flex items-start gap-3 py-1.5 text-[13px]">
    <span className="w-36 shrink-0 text-muted">{label}</span>
    <span className="min-w-0 flex-1 break-all">{children}</span>
  </div>
);

/** Everything about one file or folder: sizes, owner, permissions, checksum. */
export function PropertiesModal({ path, writable, onClose }: { path: string; writable: boolean; onClose: () => void }) {
  const { toast } = useUI();
  const qc = useQueryClient();
  const [hashed, setHashed] = useState(false);
  const [tab, setTab] = useState<"general" | "permissions" | "versions">("general");
  const [octal, setOctal] = useState<string | null>(null);
  const { data, isLoading, error } = useQuery({
    queryKey: ["file-props", path, hashed],
    queryFn: () => api.get<FileProps>(`/api/files/properties${q({ path, hash: hashed ? 1 : undefined })}`),
  });
  const chmod = useAction((p: { path: string; mode: string }) => api.post("/api/files/chmod", p), {
    success: tr("Permissions updated"),
    onDone: () => qc.invalidateQueries({ queryKey: ["file-props"] }),
  });
  const [showAcl, setShowAcl] = useState(false);
  const aclq = useQuery({
    queryKey: ["file-acl", path],
    queryFn: () => api.get<{ available: boolean; entries: AclEntry[] }>(`/api/files/acl${q({ path })}`),
    enabled: showAcl,
  });
  const aclSave = useAction((entries: AclEntry[]) => api.put("/api/files/acl", { path, entries }), {
    success: tr("ACL saved"),
    onDone: () => qc.invalidateQueries({ queryKey: ["file-acl"] }),
  });
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me") }).data;
  const p = data;
  // On a shared folder itself: how the network reaches it, and its editor.
  const admin = me?.role === "admin";
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares"), enabled: admin && !!p?.dir });
  const share = admin && p?.dir ? shares.data?.find((s) => s.path === p.path) : undefined;
  const [editShare, setEditShare] = useState(false);
  if (editShare && share) return <Suspense fallback={null}><ShareModal initial={share} tab="advanced" onClose={() => setEditShare(false)} /></Suspense>;
  return (
    <Modal open onClose={onClose} wide={tab === "versions"} title={<span className="flex items-center gap-2"><Info size={17} />{tr("Properties")}</span>} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      <ErrorBox error={error} />
      {isLoading || !p ? <Spinner /> : (
        <>
          <div className="mb-2 flex items-center gap-2.5 text-[15px] font-medium break-all">
            <Info size={18} className="text-accent" />{p.name}
          </div>
          <Tabs tabs={[{ id: "general", label: tr("General") }, { id: "permissions", label: tr("Permissions") }, { id: "versions", label: tr("Versions") }]} value={tab} onChange={setTab} />
          {tab === "versions" && (p.dir ? <SnapshotsView path={p.path} name={p.name} /> : <VersionsView path={p.path} />)}
          {tab === "general" && <div className="divide-y divide-panel-2">
            <Row label={tr("Type")}>{kindLabel(p.name, p.dir)}{p.link ? ` (${tr("Symlink")})` : ""}</Row>
            <Row label={tr("Size")}>
              {p.dir
                ? <>{tr("{0} files, {1} folders", p.files ?? 0)}{p.totalSize ? <> · {bytes(p.totalSize)}</> : null}{p.truncated ? <> · {tr("Partial (too many items)")}</> : null}</>
                : <>{bytes(p.size)}{p.size >= 1024 && <span className="text-muted">{" "}{tr("({0} bytes)", p.size.toLocaleString(locale))}</span>}</>}
            </Row>
            <Row label={tr("Location")}>
              <span className="flex items-center gap-1">
                <span className="mono min-w-0 break-all text-[12.5px]">{p.path.slice(0, p.path.length - p.name.length - 1) || "/"}</span>
                <Button size="sm" variant="ghost" icon={<Copy size={14} />} title={tr("Copy the path")} aria-label={tr("Copy the path")} onClick={() => { navigator.clipboard?.writeText(p.path); toast(tr("Copied")); }} />
              </span>
            </Row>
            <Row label={tr("Modified")}>{dateTime(p.modTime)}</Row>
            <Row label={tr("Owner")}>{p.owner}</Row>
            <Row label={tr("Group")}>{p.group}</Row>
            {share && (
              <Row label={tr("Network access")}>
                <span className="flex flex-wrap items-center gap-2" data-props-network>
                  <span>{[share.smb && "SMB", share.nfs && "NFS"].filter(Boolean).join(", ") || tr("None")}</span>
                  <Button size="sm" variant="ghost" onClick={() => setEditShare(true)}>{tr("Change")}</Button>
                </span>
                {share.nfs && <span className="block text-[12px] text-muted">{share.nfsClients ? tr("NFS clients: {0}", share.nfsClients) : tr("NFS is open to every computer of the network.")}</span>}
              </Row>
            )}
            {share && <Row label={tr("Encryption")}>{share.encrypted ? tr("Encrypted folder") : <>{tr("Not encrypted")}<span className="block text-[12px] text-muted">{tr("Encryption is chosen when a shared folder is created: create an encrypted one and move the files into it.")}</span></>}</Row>}
            {p.link && <Row label={tr("Symlink target")}>{p.linkTarget || "?"}</Row>}
            {!p.dir && !p.link && (
              <Row label={tr("SHA-256 checksum")}>
                {p.hash ? (
                  <span className="flex items-center gap-2">
                    <span className="mono text-[11.5px] break-all">{p.hash}</span>
                    <Button size="sm" variant="ghost" icon={<Copy size={14} />} title={tr("Copy")} onClick={() => { navigator.clipboard.writeText(p.hash!); toast(tr("Copied")); }} />
                  </span>
                ) : p.hashError ? <span className="text-muted">{p.hashError}</span> : (
                  <Button size="sm" variant="ghost" disabled={hashed} loading={hashed && !p.hash} onClick={() => setHashed(true)}>{tr("Compute")}</Button>
                )}
              </Row>
            )}
          </div>}
          {tab === "permissions" && <div className="divide-y divide-panel-2">
            <Row label={tr("Owner")}>{p.owner}</Row>
            <Row label={tr("Group")}>{p.group}</Row>
            <Row label={tr("Permissions")}>
              {writable && !p.link ? (
                <span className="flex items-center gap-2">
                  <Input className="w-24 mono" value={octal ?? p.octal} onChange={(e) => setOctal(e.target.value)} onKeyDown={(e) => e.key === "Enter" && octal && octal !== p.octal && chmod.mutate({ path, mode: octal })} />
                  <Button size="sm" variant="ghost" loading={chmod.isPending} disabled={!octal || octal === p.octal} onClick={() => chmod.mutate({ path, mode: octal! })}>{tr("Save")}</Button>
                  <span className="mono text-muted text-[12px]">{p.mode}</span>
                </span>
              ) : <span className="mono">{p.octal} · {p.mode}</span>}
              {writable && !p.link && (
                <Button size="sm" variant="ghost" className="ml-2" onClick={() => setShowAcl((v) => !v)}>{showAcl ? tr("Hide advanced (ACL)") : tr("Advanced (ACL)…")}</Button>
              )}
            </Row>
            {p.dir && !p.link && me?.role === "admin" && <FolderRights path={p.path} />}
            {showAcl && (
              <AclEditor entries={aclq.data?.entries ?? []} available={aclq.data?.available ?? false}
                loading={aclq.isLoading} error={aclq.error ?? aclSave.error}
                onSave={(es) => aclSave.mutate(es)} saving={aclSave.isPending} />
            )}
          </div>}
        </>
      )}
    </Modal>
  );
}

export type AclEntry = { type: "user" | "group" | "mask" | "other"; name?: string; perms: string };

const permBits = ["r", "w", "x"] as const;

function AclEditor({ entries, available, loading, error, onSave, saving }: {
  entries: AclEntry[]; available: boolean; loading: boolean; error: unknown;
  onSave: (es: AclEntry[]) => void; saving: boolean;
}) {
  const [es, setEs] = useState<AclEntry[] | null>(null);
  useEffect(() => { if (es === null) setEs(entries.map((e) => ({ ...e }))); }, [entries, es]);
  if (!available) return <p className="py-2 text-[12.5px] text-muted">{tr("The acl tools (getfacl/setfacl) are not installed on this NAS.")}</p>;
  if (loading || !es) return <Spinner />;
  const set = (i: number, e: Partial<AclEntry>) => setEs(es.map((x, k) => (k === i ? { ...x, ...e } : x)));
  const toggle = (i: number, bit: string) => {
    const cur = es[i].perms;
    // rebuild in rwx order
    const want = permBits.map((b) => (b === bit ? (cur.includes(b) ? "-" : b) : cur.includes(b) ? b : "-")).join("");
    set(i, { perms: want });
  };
  const add = () => setEs([...es, { type: "user", name: "", perms: "---" }]);
  const del = (i: number) => setEs(es.filter((_, k) => k !== i));
  const base = (e: AclEntry) => !e.name;
  return (
    <div className="mb-2 space-y-2 rounded-lg border border-line p-2">
      <ErrorBox error={error} />
      {es.map((e, i) => (
        <div key={i} className="flex flex-wrap items-center gap-2">
          <Select value={e.type} disabled={base(e)} onChange={(ev) => set(i, { type: ev.target.value as AclEntry["type"], name: ev.target.value === "mask" || ev.target.value === "other" ? "" : e.name })}>
            <option value="user">{tr("User")}</option>
            <option value="group">{tr("Group")}</option>
            <option value="mask">{tr("Mask")}</option>
            <option value="other">{tr("Other")}</option>
          </Select>
          {(e.type === "user" || e.type === "group") && (
            <Input className="mono w-40" value={e.name ?? ""} disabled={base(e)} onChange={(ev) => set(i, { name: ev.target.value })} placeholder={e.type === "user" ? tr("user name") : tr("group name")} />
          )}
          {base(e) && <span className="text-[12px] text-muted">{e.type === "user" ? tr("Owner") : e.type === "group" ? tr("Owning group") : tr("Other")}</span>}
          {permBits.map((b) => (
            <label key={b} className="flex items-center gap-1 text-[12px]"><input type="checkbox" checked={e.perms.includes(b)} onChange={() => toggle(i, b)} />{b}</label>
          ))}
          <span className="mono text-[12px] text-muted">{e.perms}</span>
          {!base(e) && <Button size="sm" variant="ghost" className="text-danger" icon={<Trash2 size={13} />} onClick={() => del(i)} />}
        </div>
      ))}
      <div className="flex items-center gap-2">
        <Button size="sm" variant="ghost" icon={<ShieldPlus size={13} />} onClick={add} disabled={es.length >= 64}>{tr("Add an entry")}</Button>
        <div className="flex-1" />
        <Button size="sm" variant="primary" loading={saving} onClick={() => onSave(es)}>{tr("Save ACL")}</Button>
      </div>
      <p className="text-[11.5px] text-muted">{tr("POSIX ACL of this file: named users and groups next to owner, group and other (like Windows permissions). Saved with setfacl, validated on the NAS.")}</p>
    </div>
  );
}
