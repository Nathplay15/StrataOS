import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../../../lib/api";
import { tr, trn } from "../../../lib/i18n";
import { appSets, GUEST_SERVICES, portsText, serviceName, serviceRules, type PortsInfo, type PortSet } from "../../../lib/ports";
import { Badge, Button, Checkbox, ErrorBox, Modal, Notice, Select, Field, Spinner } from "../../../components/ui";
import type { Rule } from "./types";

type Item = { key: string; name: string; sets: PortSet[]; on?: boolean };

/**
 * Rules from a list of services instead of port numbers. It only adds rules
 * that allow, to the list being edited: nothing is applied before Apply,
 * with its trial period.
 */
export function ServicePicker({ host, app, onAdd, onClose }: { host: boolean; app?: string; onAdd: (r: Rule[]) => void; onClose: () => void }) {
  const q = useQuery({ queryKey: ["ports"], queryFn: () => api.get<PortsInfo>("/api/system/ports") });
  const [picked, setPicked] = useState<string[]>([]);
  const [from, setFrom] = useState("lan");
  const d = q.data;
  const services: Item[] = (host ? [...(d?.services ?? [])].sort((a, b) => Number(b.on) - Number(a.on)) : GUEST_SERVICES).map((s) => ({ key: s.id, name: serviceName(s.id), sets: s.ports, on: s.on }));
  const programs: Item[] = host
    ? (d?.others ?? []).filter((a) => a.name).map((a) => ({ key: `app:${a.name}`, name: a.name, sets: appSets(a), on: true }))
    : (d?.apps ?? []).map((a) => ({ name: a.name, ports: a.ports.filter((p) => app && p.in === app) })).filter((a) => a.ports.length > 0).map((a) => ({ key: `app:${a.name}`, name: a.name, sets: appSets(a, true) }));
  const items = [...services, ...programs];
  const chosen = items.filter((i) => picked.includes(i.key));
  const add = () => {
    onAdd(chosen.flatMap((i) => serviceRules(i.name, i.sets, from)));
    onClose();
  };
  const list = (l: Item[]) => (
    <ul className="divide-y divide-line rounded-xl border border-line">
      {l.map((i) => (
        <li key={i.key} className="px-3 py-2">
          <Checkbox checked={picked.includes(i.key)} onChange={(v) => setPicked(v ? [...picked, i.key] : picked.filter((k) => k !== i.key))}
            label={<span className="min-w-0"><span className="flex flex-wrap items-center gap-2 text-[13px]">{i.name}{host && i.on && <Badge tone="ok">{tr("in use")}</Badge>}</span><span className="mono block break-all text-[11.5px] text-muted">{portsText(i.sets)}</span></span>} />
        </li>
      ))}
    </ul>
  );
  return (
    <Modal open onClose={onClose} title={tr("Allow services")} footer={
      <><Button onClick={onClose}>{tr("Cancel")}</Button><Button variant="primary" data-add-services disabled={chosen.length === 0} onClick={add}>{chosen.length > 1 ? trn(chosen.length, "Add {n} service", "Add {n} services") : tr("Add to the rules")}</Button></>
    }>
      <div className="space-y-4" data-service-picker>
        <p className="text-[13px] text-muted">{tr("Tick what must be reachable: the protocol and the ports are filled in for you. The rules join the list, where you can still change them, and nothing takes effect before you save.")}</p>
        <Field label={tr("Who may connect")}>
          <Select value={from} onChange={(e) => setFrom(e.target.value)}>
            <option value="lan">{tr("Only the local network")}</option>
            <option value="">{tr("Everyone, the Internet included")}</option>
          </Select>
        </Field>
        {from === "" && <Notice tone="warn">{tr("Open to everyone only what has to be reached from outside, and with strong passwords.")}</Notice>}
        <ErrorBox error={q.error} />
        {q.isLoading ? <Spinner /> : <>
          {list(services)}
          {programs.length > 0 && <div><h4 className="mb-2 text-[13px] font-semibold">{host ? tr("Other programs of this NAS") : tr("This app")}</h4>{list(programs)}</div>}
          {host && (d?.apps ?? []).length > 0 && (
            <Notice>{tr("The ports of your Docker apps do not go through the firewall of the NAS, so they need no rule here: {0}. To filter one, open its own firewall under “VMs and containers”.", d!.apps.map((a) => `${a.name} (${portsText(appSets(a))})`).join(", "))}</Notice>
          )}
        </>}
      </div>
    </Modal>
  );
}
