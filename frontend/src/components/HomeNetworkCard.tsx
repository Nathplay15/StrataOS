import { Home } from "lucide-react";
import { tr } from "../lib/i18n";
import { homeAddresses } from "../lib/serviceAddresses";
import { Address } from "./ConnectShare";
import { useConnectInfo } from "./ServiceHelp";
import { Card, ErrorBox, Spinner } from "./ui";

/** Remote access › Overview: how to open the NAS from home, before the ways
 *  in from outside. */
export function HomeNetworkCard() {
  const q = useConnectInfo();
  const a = q.data ? homeAddresses(q.data) : null;
  return (
    <Card data-home-network title={<span className="flex items-center gap-2"><Home size={16} className="text-accent" />{tr("On your home network")}</span>}>
      <div className="space-y-4">
        <p className="text-[13px] text-muted">{tr("At home, nothing to set up: open one of these addresses in the browser of a device connected to the same network.")}</p>
        <ErrorBox error={q.error} />
        {q.isLoading && <Spinner />}
        {a && (
          <div className="grid gap-4 md:grid-cols-2">
            <div className="space-y-1.5"><div className="text-[12.5px] font-medium">{tr("By its network name (.local)")}</div><Address text={a.name} /><p className="text-[11.5px] text-muted">{tr("It stays the same when the router gives the NAS another IP address.")}</p></div>
            {a.ips.length > 0 && <div className="space-y-1.5"><div className="text-[12.5px] font-medium">{tr("By IP address (if the name is not found)")}</div>{a.ips.map((ip) => <Address key={ip} text={ip} />)}</div>}
          </div>
        )}
      </div>
    </Card>
  );
}
