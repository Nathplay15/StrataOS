import { Flame } from "lucide-react";
import { tr } from "../../../lib/i18n";
import { SubHead } from "../module";
import { FirewallTab } from "./FirewallTab";

/** The firewall as a page: a tab of Control Panel › Security (it used to be a
 *  tab of Network). Old links to /system/network#firewall still show it. */
export default function FirewallPage() {
  return (
    <div>
      <SubHead title={tr("Firewall")} subtitle={tr("Which addresses and ports may reach the NAS, its virtual machines and its containers")} icon={<Flame size={20} />} />
      <FirewallTab />
    </div>
  );
}
