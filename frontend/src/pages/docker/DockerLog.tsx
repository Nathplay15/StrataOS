// Docker › Log: what was done with apps, stacks and containers (the
// "docker" and "apps" events of the NAS log), newest first.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ScrollText } from "lucide-react";
import { api } from "../../lib/api";
import type { StrataEvent } from "../../lib/types";
import { dateTime } from "../../lib/format";
import { Badge, Card, Empty, Input, PageHeader, Select, Spinner } from "../../components/ui";
import { srv, tr } from "../../lib/i18n";

/** Events about apps and containers. */
export const dockerEvent = (e: StrataEvent) => e.category === "docker" || e.category === "apps";

export default function DockerLog() {
  const { data, isLoading } = useQuery({ queryKey: ["events"], queryFn: () => api.get<StrataEvent[]>("/api/system/events?limit=2000"), refetchInterval: 10000 });
  const [level, setLevel] = useState("");
  const [search, setSearch] = useState("");
  const mine = (data ?? []).filter(dockerEvent);
  const list = mine.filter((e) => (!level || e.level === level) && (!search || srv(e.message).toLowerCase().includes(search.toLowerCase())));
  return (
    <div>
      <PageHeader title={tr("Log")} subtitle={tr("Installations, updates and changes of apps and containers")} icon={<ScrollText size={20} />} />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Select className="!w-40" aria-label={tr("Level")} value={level} onChange={(e) => setLevel(e.target.value)}>
          <option value="">{tr("All levels")}</option>
          {["info", "warning", "error"].map((l) => <option key={l} value={l}>{l}</option>)}
        </Select>
        <Input className="!w-64 max-w-full" placeholder={tr("Search")} value={search} onChange={(e) => setSearch(e.target.value)} />
        <span className="text-muted text-[12.5px]">{tr("{0} of {1} events", list.length, mine.length)}</span>
      </div>
      <Card pad={false}>
        {isLoading ? <Spinner /> : !list.length ? <Empty icon={<ScrollText />} title={tr("No events")} /> : (
          <div className="max-h-[70vh] overflow-auto" data-docker-log>
            <table className="table">
              <thead className="sticky top-0 bg-panel"><tr><th>{tr("Date")}</th><th>{tr("Level")}</th><th>{tr("User")}</th><th>{tr("Message")}</th></tr></thead>
              <tbody>
                {list.map((e, i) => (
                  <tr key={i}>
                    <td className="whitespace-nowrap text-muted text-[12.5px]">{dateTime(e.time)}</td>
                    <td><Badge tone={e.level === "error" ? "danger" : e.level === "warning" ? "warn" : "neutral"}>{e.level}</Badge></td>
                    <td>{e.user || "—"}</td><td>{srv(e.message)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}
