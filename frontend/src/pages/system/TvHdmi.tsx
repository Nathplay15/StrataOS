import { Bluetooth, CloudSun, Gamepad2, LayoutGrid, Tv, Users } from "lucide-react";
import { Badge, Card } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { ApplianceConsoleCard, HDMIOutputCard, TvRemotePad } from "../../components/ApplianceConsole";
import { TvAccessoriesCard, TvAppsCard, TvCecCard, TvProfilesCard, TvScreensaverCard, useHdmiInfo } from "../../components/TvSettings";
import { TvFlathubCard } from "../../components/TvFlathub";
import { SideMenuApp } from "./module";

// TV & HDMI app (route /system/tv): the media menu the NAS shows on a TV
// plugged into its HDMI output, gathered from the cards that were in
// Settings › General (they keep their ids, so the old #settings-tv-* links
// and the search still find them in Settings until the Control Panel drops them).

export default function TvHdmi() {
  const info = useHdmiInfo();
  const d = info.data;
  return (
    <SideMenuApp label={tr("TV & HDMI")} title={tr("TV & HDMI")} subtitle={tr("The media menu on a TV plugged into the NAS")} icon={<Tv size={20} />}
      actions={d?.installed && (d.active ? <Badge tone="ok" dot>{tr("On")}</Badge> : <Badge>{tr("Off")}</Badge>)}
      items={[
        { id: "status", label: tr("Status"), icon: <Tv size={16} />, render: () => <div className="space-y-5"><HDMIOutputCard /><ApplianceConsoleCard /></div> },
        { id: "apps", label: tr("Apps on the TV"), icon: <LayoutGrid size={16} />, render: () => <div className="@container space-y-5"><TvAppsCard /><TvFlathubCard /></div> },
        { id: "profiles", label: tr("Profiles"), icon: <Users size={16} />, render: () => <TvProfilesCard /> },
        { id: "screensaver", label: tr("Screen saver"), icon: <CloudSun size={16} />, render: () => <TvScreensaverCard /> },
        { id: "accessories", label: tr("Remotes and accessories"), icon: <Bluetooth size={16} />, render: () => <div className="space-y-5"><TvCecCard /><TvAccessoriesCard /></div> },
        { id: "remote", label: tr("Remote control"), icon: <Gamepad2 size={16} />, render: () => <Remote /> },
      ]} />
  );
}

/** The on-screen remote: keys sent to the menu shown on the TV. */
function Remote() {
  return (
    <Card title={<span className="flex items-center gap-2"><Gamepad2 size={16} />{tr("Remote control")}</span>}>
      <p className="mb-4 text-[12.5px] text-muted">{tr("Send a key to the menu shown on the TV.")}</p>
      <div className="mx-auto max-w-md"><TvRemotePad big /></div>
    </Card>
  );
}
