import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArchiveRestore, File, Folder, FolderCog, Search, Share2, Trash2 } from "lucide-react";
import { api, q } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { bytes, cx, dateTime } from "../../lib/format";
import type { Me, Share } from "../../lib/types";
import { Button, Checkbox, Empty, ErrorBox, Input, Select, SideNav, Spinner, useUI } from "../ui";
import { useOpenPage } from "../AppLink";
import { tr, trn } from "../../lib/i18n";

/** A deleted file (or empty folder), at any depth of the bin: it comes back at its original place. */
export type RecycleItem = { path: string; origin: string; name: string; dir: boolean; size: number; deleted: string };

/** The recycle bin of a shared folder: what SMB and the web deleted, restorable.
 *  Used in the Recycle bin window and in the dialog opened from Files. */
export function RecycleBinView({ share, actions }: { share: string; actions?: (empty: { count: number; run: () => void }) => React.ReactNode }) {
  const { confirm } = useUI();
  const [sel, setSel] = useState<string[]>([]);
  const [find, setFind] = useState("");
  const { data, isLoading, error } = useQuery({
    queryKey: ["recycle", share],
    queryFn: () => api.get<{ share: string; items: RecycleItem[] }>(`/api/files/recycle${q({ share })}`),
  });
  const restore = useAction((paths: string[]) => api.post<{ restored: string[] }>("/api/files/recycle/restore", { paths }), {
    success: (r: { restored: string[] }) => trn(r.restored.length, "{0} item restored", "{0} items restored"),
    onDone: () => setSel([]),
  });
  const empty = useAction((paths: string[]) => api.post<{ deleted: number }>("/api/files/recycle/empty", { share, paths }), {
    success: () => tr("Recycle bin emptied"),
    onDone: () => setSel([]),
  });
  const all = data?.items ?? [];
  const needle = find.trim().toLowerCase();
  const items = needle ? all.filter((i) => i.name.toLowerCase().includes(needle)) : all;
  const del = async (paths: string[]) => {
    if (await confirm({ title: tr("Delete permanently?"), text: paths.length ? trn(paths.length, "{0} item will be deleted permanently. This cannot be undone.", "{0} items will be deleted permanently. This cannot be undone.") : trn(all.length, "{0} item will be deleted permanently. This cannot be undone.", "{0} items will be deleted permanently. This cannot be undone."), danger: true })) empty.mutate(paths);
  };
  return (
    <div>
      <ErrorBox error={error || restore.error || empty.error} />
      {actions?.({ count: all.length, run: () => del([]) })}
      {isLoading ? <Spinner /> : all.length === 0 ? (
        <Empty icon={<Trash2 />} title={tr("No deleted files")} text={tr("Deleted files from this share are kept here until they are purged automatically.")} />
      ) : (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <div className="relative min-w-[12rem] flex-1 sm:max-w-xs">
              <Search size={14} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
              <Input type="search" aria-label={tr("Search")} placeholder={tr("Search")} className="pl-8" value={find} onChange={(e) => { setFind(e.target.value); setSel([]); }} />
            </div>
            <div className="flex-1" />
            {sel.length > 0 && <span className="text-[13px] text-muted">{trn(sel.length, "{0} item selected", "{0} items selected")}</span>}
            <Button size="sm" icon={<ArchiveRestore size={14} />} disabled={!sel.length} loading={restore.isPending} onClick={() => restore.mutate(sel)}>{tr("Restore")}</Button>
            <Button size="sm" variant="danger" icon={<Trash2 size={14} />} disabled={!sel.length} onClick={() => del(sel)}>{tr("Delete")}</Button>
          </div>
          <div className="overflow-x-auto">
            <table className="table">
              <thead>
                <tr>
                  <th className="w-10"><Checkbox checked={items.length > 0 && sel.length === items.length} onChange={(v) => setSel(v ? items.map((i) => i.path) : [])} /></th>
                  <th>{tr("Name")}</th><th className="hidden sm:table-cell">{tr("Original location")}</th><th className="hidden sm:table-cell">{tr("Size")}</th><th className="hidden sm:table-cell">{tr("Deleted on")}</th><th />
                </tr>
              </thead>
              <tbody>
                {items.map((i) => (
                  <tr key={i.path}>
                    <td><Checkbox checked={sel.includes(i.path)} onChange={(v) => setSel(v ? [...sel, i.path] : sel.filter((x) => x !== i.path))} /></td>
                    <td>
                      <span className="flex items-center gap-2.5">
                        {i.dir ? <Folder size={18} className="shrink-0 text-accent" fill="currentColor" fillOpacity={0.15} /> : <File size={18} className="shrink-0 text-muted" />}
                        <span className="min-w-0 [overflow-wrap:anywhere]">{i.name}<span className="block text-[12px] text-muted sm:hidden">{dateTime(i.deleted)}</span></span>
                      </span>
                    </td>
                    <td className="hidden text-muted text-[12.5px] sm:table-cell">{i.origin.slice(0, i.origin.length - i.name.length - 1) || "/"}</td>
                    <td className="hidden text-muted sm:table-cell">{i.dir ? tr("Empty folder") : bytes(i.size)}</td>
                    <td className="hidden whitespace-nowrap text-muted text-[12.5px] sm:table-cell">{dateTime(i.deleted)}</td>
                    <td className="whitespace-nowrap text-right">
                      <Button size="sm" variant="ghost" icon={<ArchiveRestore size={14} />} title={tr("Restore")} loading={restore.isPending && restore.variables?.includes(i.path)} onClick={() => restore.mutate([i.path])} />
                      <Button size="sm" variant="ghost" icon={<Trash2 size={14} />} title={tr("Delete")} onClick={() => del([i.path])} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}

/** The shared folders this account can open, and those of them with a recycle bin. */
export function useReadableShares(me: Me) {
  const shares = useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares"), staleTime: 60000 });
  const list = (shares.data ?? []).filter((s) => !s.locked || me.role === "admin");
  return { ...shares, list };
}

/** A page with the shared folders on the left (a list on phones) and the
 *  chosen one's content: the Recycle bin and Snapshots windows. */
export function SharePicker({ shares, value, onChange, label, children }: { shares: Share[]; value: string; onChange: (path: string) => void; label: string; children: React.ReactNode }) {
  return (
    <div className="flex min-h-full flex-col gap-4 md:flex-row">
      <SideNav label={label} value={value} onChange={onChange} className="hidden w-52 shrink-0 md:flex"
        items={shares.map((s) => ({ id: s.path, group: tr("Shared folders"), icon: <Share2 size={16} className="shrink-0" />, label: <span className="truncate">{s.name}</span> }))} />
      <div className="md:hidden">
        <Select aria-label={tr("Shared folder")} value={value} onChange={(e) => onChange(e.target.value)}>
          {shares.map((s) => <option key={s.path} value={s.path}>{s.name}</option>)}
        </Select>
      </div>
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  );
}

/** The Recycle bin window: the bins of the shared folders one can open. */
export function RecycleBinPage({ me }: { me: Me }) {
  const shares = useReadableShares(me);
  const openPage = useOpenPage();
  const admin = me.role === "admin";
  const withBin = shares.list.filter((s) => s.recycleBin);
  const [cur, setCur] = useState("");
  const share = withBin.find((s) => s.path === cur) ?? withBin[0];
  if (shares.isLoading) return <Spinner />;
  if (!share) {
    return (
      <>
        <ErrorBox error={shares.error} />
        <Empty icon={<Trash2 />} title={tr("No recycle bin yet")}
          text={admin ? tr("Turn on the recycle bin in the settings of a shared folder: deleted files then wait there before going for good.") : tr("None of your shared folders keeps deleted files. Ask your administrator to turn on its recycle bin.")}
          action={admin ? <Button icon={<FolderCog size={15} />} onClick={() => openPage("/shares")}>{tr("Shared folders")}</Button> : undefined} />
      </>
    );
  }
  return (
    <SharePicker shares={withBin} value={share.path} onChange={setCur} label={tr("Recycle bin")}>
      <RecycleBinView key={share.path} share={share.path} actions={({ count, run }) => (
        <div className={cx("mb-4 flex flex-wrap items-center gap-3")}>
          <div className="min-w-0 flex-1">
            <h2 className="truncate text-[15px] font-semibold">{tr("Recycle bin of {0}", share.name)}</h2>
            <p className="text-[12.5px] text-muted">{tr("Restore puts a file back where it was. Deleting it here removes it for good.")}</p>
          </div>
          {count > 0 && <Button variant="danger" icon={<Trash2 size={14} />} onClick={run}>{tr("Empty the recycle bin")}</Button>}
        </div>
      )} />
    </SharePicker>
  );
}
