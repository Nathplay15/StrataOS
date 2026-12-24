import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Copy, Plus, Trash2, Vault as VaultIcon } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { ago, bytes } from "../../lib/format";
import { Badge, Button, Card, ErrorBox, Field, IconButton, Input, Modal, PageHeader, Switch, useUI } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { FolderPicker } from "../../components/FolderPicker";
import { DatastoresCard } from "../system/Datastores";
import { useSources, volumesOf, type Sources } from "./shared";

// Backup › Repositories: where backups are kept on this NAS for others:
// the deduplicated repositories (VMs, containers, folders) and the vaults
// that receive the encrypted backups of other StrataOS NAS.
type VaultT = { id: string; name: string; path: string; appendOnly: boolean; shared?: boolean; created: string; clients: { id: string; name: string; created: string; lastSeen?: string; size: number }[] };

function VaultsCard({ sources }: { sources?: Sources }) {
  const { confirm, toast } = useUI();
  const { data } = useQuery({ queryKey: ["vaults"], queryFn: () => api.get<VaultT[]>("/api/vaults") });
  const [form, setForm] = useState<{ name: string; path: string; appendOnly: boolean; shared: boolean } | null>(null);
  const [code, setCode] = useState<{ vault: string; code: string } | null>(null);
  const create = useAction(() => api.post("/api/vaults", form), { success: tr("Vault created"), onDone: () => setForm(null) });
  const mkCode = useAction((id: string) => api.post<{ code: string }>(`/api/vaults/${id}/code`), { onDone: (r) => setCode({ vault: "", code: r.code }) });
  const revoke = useAction((v: { id: string; cid: string }) => api.del(`/api/vaults/${v.id}/clients/${v.cid}`), { success: tr("Access removed (backups are kept)") });
  const del = useAction((id: string) => api.del(`/api/vaults/${id}`), { success: tr("Vault deleted (data is kept)") });
  return (
    <Card className="mt-6" title={<span className="flex items-center gap-2"><VaultIcon size={16} />{tr("Backup vaults")}</span>} actions={<Button size="sm" icon={<Plus size={14} />} onClick={() => setForm({ name: "", path: "", appendOnly: true, shared: false })}>{tr("New vault")}</Button>}>
      <p className="mb-3 text-muted text-[12.5px]">{tr("Receive encrypted backups from other StrataOS NAS here (“Vault of another StrataOS NAS” type on the NAS to back up).")}</p>
      {!data?.length ? <div className="text-muted text-[13px]">{tr("No vaults.")}</div> : data.map((v) => (
        <div key={v.id} className="mb-3 rounded-xl border border-line p-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="font-medium">{v.name}</div><span className="mono text-muted text-[12px]">{v.path}</span>
            {v.appendOnly && <Badge tone="ok">{tr("Append-only")}</Badge>}
            {v.shared && <Badge tone="accent">{tr("Shared by the paired NAS")}</Badge>}
            <div className="flex-1" />
            <Button size="sm" loading={mkCode.isPending && mkCode.variables === v.id} onClick={() => mkCode.mutate(v.id)}>{tr("Pairing code")}</Button>
            <IconButton title={tr("Delete")} className="hover:!text-danger" onClick={async () => { if (await confirm({ title: tr("Delete the vault {0}?", v.name), text: tr("Paired NAS will no longer be able to send backups to it. The data remains in the folder."), danger: true })) del.mutate(v.id); }}><Trash2 size={15} /></IconButton>
          </div>
          {v.clients.length > 0 && (
            <table className="table mt-2">
              <tbody>
                {v.clients.map((c) => (
                  <tr key={c.id}>
                    <td>{c.name}</td><td className="text-muted">{v.shared ? "" : bytes(c.size)}</td>
                    <td className="text-muted text-[12px]">{c.lastSeen ? tr("Last upload {0}", ago(c.lastSeen)) : tr("Never")}</td>
                    <td className="text-right"><Button size="sm" variant="ghost" onClick={async () => { if (await confirm({ title: tr("Remove access for {0}?", c.name), text: tr("This NAS will no longer be able to send backups. Those already received are kept."), danger: true })) revoke.mutate({ id: v.id, cid: c.id }); }}>{tr("Remove")}</Button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      ))}
      <Modal open={!!form} onClose={() => setForm(null)} title={tr("New backup vault")} footer={<><Button onClick={() => setForm(null)}>{tr("Cancel")}</Button><Button variant="primary" loading={create.isPending} disabled={!form?.name || !form.path} onClick={() => create.mutate()}>{tr("Create")}</Button></>}>
        {form && (
          <div className="space-y-4">
            <Field label={tr("Name")}><Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder={tr("e.g. Office backups")} /></Field>
            <Field label={tr("Folder")}>
              <FolderPicker value={form.path} onChange={(v) => setForm({ ...form, path: v })} suffix="coffre" label={tr("Folder")} quick={sources?.folders.filter((f) => f.label.startsWith("Volume") || f.label.startsWith("ZFS"))} />
            </Field>
            <Switch checked={form.appendOnly} onChange={(v) => setForm({ ...form, appendOnly: v })} label={tr("Append-only (anti-ransomware)")} hint={tr("A paired NAS can add backups but never delete any: even if compromised, it cannot destroy its copies. Older versions accumulate.")} />
            <Switch checked={form.shared} onChange={(v) => setForm({ ...form, shared: v })} label={tr("One repository for all the paired NAS")} hint={tr("For a backup repository shared by several NAS: data they have in common (same VMs, same files) is stored once. They must use the same repository password, and each one can read the others' backups.")} />
            <ErrorBox error={create.error} />
          </div>
        )}
      </Modal>
      <Modal open={!!code} onClose={() => setCode(null)} title={tr("Pairing code")} footer={<Button onClick={() => setCode(null)}>{tr("Close")}</Button>}>
        {code && <div className="space-y-3 text-[13px]"><p className="text-muted">{tr("Enter this code on the NAS to back up, in a backup of type “Vault of another StrataOS NAS”. It is valid for 15 minutes, one time only.")}</p><div className="flex items-center gap-2"><code className="mono rounded-lg bg-panel-2 px-3 py-2 text-[18px] tracking-widest">{code.code}</code><IconButton title={tr("Copy")} onClick={() => { navigator.clipboard?.writeText(code.code); toast(tr("Code copied")); }}><Copy size={15} /></IconButton></div></div>}
      </Modal>
    </Card>
  );
}

export default function Repositories() {
  const sources = useSources();
  return (
    <div className="[&>section:first-of-type]:!mt-0">
      <PageHeader title={tr("Repositories")} subtitle={tr("Backup repositories of this NAS, and vaults that receive the backups of other NAS")} icon={<VaultIcon size={20} />} />
      <ErrorBox error={sources.error} />
      <DatastoresCard volumes={volumesOf(sources.data)} />
      <VaultsCard sources={sources.data} />
    </div>
  );
}
