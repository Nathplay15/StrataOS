import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Power } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import { Badge, Button, Field, Input, Modal, Notice } from "../../components/ui";
import type { Dashboard } from "./FleetHealth";

// "Wake another NAS" (0.19.1): a magic packet sent from this NAS to a NAS of
// the console (its addresses reported while it was on), to a device saved in
// the Power page, or to an address typed here.

type Device = { name: string; mac: string };
const macRe = /^([0-9a-f]{2}[:-]){5}[0-9a-f]{2}$/i;

export function WakeNASDialog({ open, onClose, nas }: { open: boolean; onClose: () => void; nas: Dashboard["rows"] }) {
  const energy = useQuery({ queryKey: ["energy"], queryFn: () => api.get<{ config: { devices?: Device[] } }>("/api/energy"), enabled: open });
  const [mac, setMac] = useState("");
  const member = useAction((id: string) => api.post(`/api/fleet/${id}/wake`), { success: tr("Wake packet sent") });
  const device = useAction((m: string) => api.post("/api/energy/wake", { mac: m }), { success: tr("Wake packet sent") });
  const devices = energy.data?.config.devices ?? [];
  return (
    <Modal open={open} onClose={onClose} title={<span className="flex items-center gap-2"><Power size={16} />{tr("Wake another NAS")}</span>}>
      <div className="space-y-4">
        <p className="text-muted text-[13px]">{tr("This NAS sends a wake-up packet (Wake-on-LAN) on its local network. The other NAS must be on the same network, with Wake-on-LAN turned on in its Power page.")}</p>
        {nas.length > 0 && <div className="space-y-1.5">
          <div className="text-[12.5px] font-medium text-muted">{tr("NAS of the console")}</div>
          {nas.map((r) => (
            <div key={r.id} className="flex items-center gap-2 text-[13px]">
              <span className="flex-1 truncate">{r.name} <span className="mono text-muted text-[12px]">{r.host}</span></span>
              {r.online ? <Badge tone="ok" dot>{tr("On")}</Badge> : !r.wakeable && <span className="text-muted text-[12px]">{tr("Wake-on-LAN unknown")}</span>}
              <Button size="sm" disabled={r.online || !r.wakeable} loading={member.isPending && member.variables === r.id} onClick={() => member.mutate(r.id)}>{tr("Wake")}</Button>
            </div>
          ))}
        </div>}
        {devices.length > 0 && <div className="space-y-1.5">
          <div className="text-[12.5px] font-medium text-muted">{tr("Devices saved in the Power page")}</div>
          {devices.map((d) => (
            <div key={d.mac} className="flex items-center gap-2 text-[13px]">
              <span className="flex-1 truncate">{d.name} <span className="mono text-muted text-[12px]">{d.mac}</span></span>
              <Button size="sm" loading={device.isPending && device.variables === d.mac} onClick={() => device.mutate(d.mac)}>{tr("Wake")}</Button>
            </div>
          ))}
        </div>}
        <Field label={tr("Other NAS: its MAC address")} hint={tr("Shown in the Power page of that NAS, next to its network card.")}>
          <div className="flex gap-2">
            <Input className="mono" placeholder="aa:bb:cc:dd:ee:ff" value={mac} onChange={(e) => setMac(e.target.value.trim())} />
            <Button disabled={!macRe.test(mac)} loading={device.isPending && device.variables === mac} onClick={() => device.mutate(mac)}>{tr("Wake")}</Button>
          </div>
        </Field>
        {nas.some((r) => !r.online && !r.wakeable) && <Notice>{tr("A NAS of the console can be woken up once it has reported its network card while it was on.")}</Notice>}
      </div>
    </Modal>
  );
}
