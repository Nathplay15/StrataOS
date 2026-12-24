import { lazy, Suspense, useState } from "react";
import { ArrowLeftRight, Plus } from "lucide-react";
import { Button, Card, Empty, ErrorBox, PageHeader, Spinner, Tabs } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { useBackups } from "./shared";
import { syncPreset, useBackupDialogs } from "./dialogs";
import { TaskCard } from "./TaskCard";

// Backup › Sync: folders kept the same in two places. Between two NAS (the
// two-way sync tasks), with a cloud (rclone), and with phones and computers
// (Syncthing). Each is the page it was, in a tab.

const CloudSync = lazy(() => import("../system/CloudSync"));
const Syncthing = lazy(() => import("../docker/Syncthing"));

type Tab = "nas" | "cloud" | "devices";

function BetweenNAS() {
  const d = useBackupDialogs();
  const { data, isLoading, error } = useBackups();
  const syncs = (data ?? []).filter((b) => b.kind === "sync");
  return (
    <div>
      <PageHeader title={tr("Two-way sync")} subtitle={tr("Keep a folder identical on two NAS, changes on both sides (SFTP)")} icon={<ArrowLeftRight size={20} />}
        actions={<Button variant="primary" icon={<Plus size={15} />} disabled={!d.ready} onClick={() => d.create("full", syncPreset)}>{tr("New sync")}</Button>} />
      <ErrorBox error={error} />
      {isLoading ? <Spinner /> : !syncs.length ? (
        <Card><Empty icon={<ArrowLeftRight />} title={tr("No sync between NAS yet")} text={tr("A folder of this NAS and one of another NAS stay the same: a change on one side reaches the other at each run. A sync is not a backup: a deletion is synced too.")} /></Card>
      ) : (
        <div className="@container"><div className="grid gap-4 @3xl:grid-cols-2">
          {syncs.map((b) => <TaskCard key={b.id} b={b} sources={d.sources.data} d={d} />)}
        </div></div>
      )}
      {d.element}
    </div>
  );
}

export default function Sync() {
  const [tab, setTab] = useState<Tab>("nas");
  return (
    <div>
      <Tabs<Tab> tabs={[{ id: "nas", label: tr("Between NAS") }, { id: "cloud", label: tr("Cloud sync") }, { id: "devices", label: tr("Phones and computers (Syncthing)") }]} value={tab} onChange={setTab} />
      <Suspense fallback={<Spinner />}>
        {tab === "nas" ? <BetweenNAS /> : tab === "cloud" ? <CloudSync /> : <Syncthing />}
      </Suspense>
    </div>
  );
}
