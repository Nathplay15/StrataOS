import { RefreshCcw } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { dateTime } from "../../lib/format";
import { tr } from "../../lib/i18n";
import { Button, Card, Notice, Tabs } from "../../components/ui";
import { FamilySwitch, useFamily } from "./Family";
import { SmartSettingsForm } from "./Smart";
import { FoldersPicker, ZoomSlider, type Page } from "./common";

export type SettingsTab = "general" | "smart";

/** Photos › Settings: General (folders, indexing, family albums, thumbnail
 *  size) and, for administrators, Smart features. */
export function PhotoSettings({ admin, simple, page, tab, onTab, zoom, onZoom }: {
  admin: boolean; simple: boolean; page?: Page; tab: SettingsTab; onTab: (t: SettingsTab) => void; zoom: number; onZoom: (z: number) => void;
}) {
  const reindex = useAction(() => api.post("/api/photos/reindex"), { success: tr("Indexing…") });
  const family = useFamily();
  const cur = admin ? tab : "general";
  return (
    <div className="max-w-3xl" data-photos-settings>
      {admin && <Tabs tabs={[{ id: "general" as const, label: tr("General") }, { id: "smart" as const, label: tr("Smart features") }]} value={cur} onChange={onTab} />}
      {cur === "smart" ? <Card><SmartSettingsForm simple={simple} /></Card> : (
        <div className="space-y-4">
          {admin && (
            <Card title={tr("Photo folders")} actions={
              <Button size="sm" icon={<RefreshCcw size={14} />} loading={reindex.isPending || page?.running} onClick={() => reindex.mutate()}>{page?.running ? tr("Indexing…") : tr("Reindex")}</Button>
            }>
              {page ? <FoldersPicker key={(page.folders ?? []).join("\n")} current={page.folders ?? []} /> : null}
              {!simple && page?.updated && !page.updated.startsWith("0001") && <p className="mt-3 text-muted text-[12px]">{tr("Last indexed {0}", dateTime(page.updated))}</p>}
            </Card>
          )}
          <Card title={tr("Display")}>
            <div className="flex flex-wrap items-center gap-3 text-[13px]">
              <span className="min-w-40">{tr("Thumbnail size")}</span>
              <ZoomSlider value={zoom} onChange={onZoom} />
            </div>
          </Card>
          <Card title={tr("Family albums")}>
            {admin ? <FamilySwitch /> : (
              <p className="text-[13px]">{family.data?.family === false ? tr("Off: each person only sees their own albums.") : tr("On: people can share albums with each other, comment and like.")}</p>
            )}
          </Card>
          <Notice>{tr("To back up phone photos automatically, use a sync app (PhotoSync, FolderSync…) to WebDAV or SFTP, into a photo folder.")}</Notice>
        </div>
      )}
    </div>
  );
}
