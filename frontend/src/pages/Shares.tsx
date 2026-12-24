import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Monitor, Share2 } from "lucide-react";
import { api } from "../lib/api";
import { Card, Empty, PageHeader, Spinner, Tabs } from "../components/ui";
import { tr } from "../lib/i18n";
import { simpleMode, useUILevel } from "../lib/uilevel";
import { SharedFolders } from "../components/SharedFolders";

// Kept for older imports: these now live in components/ and lib/shares.ts.
export { PermPicker } from "../components/PermPicker";
export { whoLabel } from "../lib/shares";

/** Control Panel › Shared folders (/shares): the shortcut to the shared
 *  folder management that Files also opens, plus the active connections. */
export default function Shares() {
  const [tab, setTab] = useState<"shares" | "sessions">("shares");
  const simple = simpleMode(useUILevel());
  const sessions = useQuery({ queryKey: ["smb-sessions"], queryFn: () => api.get<{ pid: string; username: string; machine: string; protocol: string }[]>("/api/shares/sessions"), enabled: tab === "sessions", refetchInterval: 5000 });

  return (
    <div>
      <PageHeader title={tr("Shared folders")} subtitle={simple ? tr("Folders shared on the network, and who can open them") : tr("SMB and NFS shares, access rights per user and group")} icon={<Share2 size={20} />} />
      <Tabs value={tab} onChange={setTab} tabs={[{ id: "shares", label: tr("Shares") }, { id: "sessions", label: tr("Active connections") }]} />
      {tab === "shares" ? <SharedFolders /> : (
        <Card pad={false}>
          {sessions.isLoading ? <Spinner /> : !sessions.data?.length ? <Empty icon={<Monitor />} title={tr("No active SMB connections")} /> : (
            <div className="overflow-x-auto">
              <table className="table">
                <thead><tr><th>{tr("User")}</th><th>{tr("Machine")}</th><th>{tr("Protocol")}</th><th>PID</th></tr></thead>
                <tbody>{sessions.data.map((x) => <tr key={x.pid}><td>{x.username}</td><td className="mono">{x.machine}</td><td>{x.protocol}</td><td className="mono">{x.pid}</td></tr>)}</tbody>
              </table>
            </div>
          )}
        </Card>
      )}
    </div>
  );
}
