import { Tv } from "lucide-react";
import { Card, PageHeader } from "../components/ui";
import { TvRemotePad } from "../components/ApplianceConsole";
import { tr } from "../lib/i18n";

/** /tv-remote: the phone remote of the TV menu, opened by the QR code of the
 * TV screen saver (the phone signs in first, as for any page). */
export default function TvRemotePage() {
  return (
    <div className="mx-auto max-w-md">
      <PageHeader title={tr("TV remote")} subtitle={tr("Drives the menu shown on the TV plugged into the NAS.")} icon={<Tv size={20} />} />
      <Card><TvRemotePad big /></Card>
    </div>
  );
}
