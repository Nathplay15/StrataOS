import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr, trn } from "../../lib/i18n";
import { Button, Card, Empty, Spinner, useUI } from "../../components/ui";
import { Grid, Viewer, type Item } from "./common";
import type { DayGroup } from "./layout";

/** The photos visually similar to each other (perceptual hash), group by
 * group: select the copies to move to the trash. */
export function DuplicatesView({ size }: { size: number }) {
  const { confirm } = useUI();
  const qc = useQueryClient();
  const [selected, setSelected] = useState<string[]>([]);
  const [open, setOpen] = useState<number | null>(null);
  const dupes = useQuery({ queryKey: ["photos-duplicates"], queryFn: () => api.get<{ installed: boolean; groups: Item[][] }>("/api/photos/duplicates") });
  const trash = useAction((paths: string[]) => api.post("/api/files/trash", { paths }), { success: tr("Moved to the trash"), onDone: () => { setSelected([]); qc.invalidateQueries({ queryKey: ["photos-duplicates"] }); } });
  if (dupes.isLoading) return <Spinner />;
  const groups = dupes.data?.groups ?? [];
  const flat = groups.flat();
  let start = 0;
  const gridGroups: DayGroup[] = groups.map((g, i) => {
    const out = { key: `dup-${i}`, label: tr("{0} similar photos", g.length), start, items: g, year: 0, month: 0 };
    start += g.length;
    return out;
  });
  const select = (paths: string[], on: boolean) => setSelected((s) => (on ? [...new Set([...s, ...paths])] : s.filter((x) => !paths.includes(x))));
  return (
    <div>
      {groups.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2 text-[13px]">
          <span>{trn(groups.length, "{0} group of similar photos", "{0} groups of similar photos")}</span>
          <div className="flex-1" />
          {selected.length > 0 && <span>{tr("{0} selected", selected.length)}</span>}
          <Button size="sm" variant="ghost" onClick={() => setSelected(groups.flatMap((g) => g.slice(1).map((i) => i.path)))}>{tr("Select the older copies")}</Button>
          <Button size="sm" variant="danger" icon={<Trash2 size={14} />} disabled={!selected.length} loading={trash.isPending} onClick={async () => { if (await confirm({ title: tr("Move to the trash?"), text: trn(selected.length, "{0} photo will be moved to the trash of its share.", "{0} photos will be moved to the trash of their share."), danger: true })) trash.mutate(selected); }}>{tr("Move to the trash")}</Button>
        </div>
      )}
      {groups.length === 0 && (
        <Card><Empty icon={<Copy />} title={dupes.data?.installed ? tr("No duplicates") : tr("Thumbnail tools are not installed")} text={dupes.data?.installed ? tr("Similar photos (bursts, resized copies…) are detected during indexing; reindex to analyze recent photos.") : tr("libvips (with the iPhone HEIC format) and ffmpeg for videos.")} /></Card>
      )}
      {groups.length > 0 && <Grid groups={gridGroups} size={size} selected={selected} selecting={selected.length > 0} onSelect={select} onOpen={(i) => setOpen(i)} />}
      {open !== null && <Viewer items={flat} index={open} onIndex={setOpen} onClose={() => setOpen(null)} />}
    </div>
  );
}
