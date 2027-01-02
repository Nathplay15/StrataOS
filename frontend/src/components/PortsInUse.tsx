import { useQuery } from "@tanstack/react-query";
import { Copy, Network, RefreshCw } from "lucide-react";
import { api } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { tr } from "../lib/i18n";
import { portRows, portsAsText, type PortsInfo } from "../lib/ports";
import { Badge, Button, Card, ErrorBox, Notice, Spinner, useUI } from "./ui";

/** About this NAS › Ports in use: what to copy into the router, by service. */
export function PortsInUse() {
  const { toast } = useUI();
  const q = useQuery({ queryKey: ["ports"], queryFn: () => api.get<PortsInfo>("/api/system/ports") });
  const rows = q.data ? portRows(q.data) : [];
  const copy = async () => toast((await copyText(portsAsText(rows))) ? tr("Copied") : tr("Select the address and copy it by hand"));
  return (
    <Card data-ports-in-use title={<span className="flex items-center gap-2"><Network size={16} /> {tr("Ports in use")}</span>}
      actions={<><Button size="sm" icon={<RefreshCw size={14} />} loading={q.isFetching} onClick={() => void q.refetch()}>{tr("Refresh")}</Button><Button size="sm" icon={<Copy size={14} />} disabled={rows.length === 0} onClick={() => void copy()}>{tr("Copy the list")}</Button></>}>
      <div className="space-y-4">
        <p className="text-[13px] text-muted">{tr("What answers on the network right now. The port numbers are the ones to enter in your router to open a service to the Internet.")}</p>
        <Notice>{tr("Most services only need the local network: open nothing in the router for those. To reach your NAS from outside, the VPN or Remote access is safer than opening ports.")}</Notice>
        <ErrorBox error={q.error} />
        {q.isLoading ? <Spinner /> : (
          <table className="w-full text-[13px]">
            <thead className="text-left text-muted"><tr><th className="pb-2 font-medium">{tr("Service")}</th><th className="pb-2 font-medium">{tr("Port")}</th><th className="pb-2 font-medium">{tr("Protocol")}</th></tr></thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i} className="border-t border-line align-top">
                  <td className="py-2 pr-3"><span className="flex flex-wrap items-center gap-2">{r.name || tr("Unknown program")}{r.app && <Badge>{tr("App")}</Badge>}</span></td>
                  <td className="mono py-2 pr-3 break-all">{r.ports}</td>
                  <td className="mono py-2">{r.proto}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </Card>
  );
}
