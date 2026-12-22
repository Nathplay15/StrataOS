import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import QRCode from "qrcode";
import { Download, Laptop, Smartphone, TabletSmartphone } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { tr } from "../../lib/i18n";
import type { Me } from "../../lib/types";
import { Button, Card, ErrorBox, Notice, Spinner, Tabs } from "../../components/ui";
import { copyText } from "../../lib/clipboard";

interface SyncInfo { calDAV: boolean; user: string; host: string; port: string; server: string; caldav: string; carddav: string }

type Device = "iphone" | "android" | "computer";

const isIOS = () => /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
const isAndroid = () => /Android/.test(navigator.userAgent);

function Value({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-wrap items-center gap-2 text-[13px]">
      <span className="w-40 shrink-0 text-muted">{label}</span>
      <code className="min-w-0 flex-1 break-all rounded-md bg-panel-2 px-2 py-1 text-[12.5px]">{value}</code>
      <Button size="sm" onClick={() => void copyText(value)}>{tr("Copy")}</Button>
    </div>
  );
}

function Steps({ children }: { children: React.ReactNode }) {
  return <ol className="list-decimal space-y-2.5 pl-5 text-[13.5px] marker:font-semibold marker:text-accent">{children}</ol>;
}

/** A QR code that opens this guide on the phone. */
function OpenOnPhone({ hash }: { hash: string }) {
  const [src, setSrc] = useState("");
  useEffect(() => {
    void QRCode.toDataURL(`${location.origin}/agenda#${hash}`, { margin: 1, width: 220 }).then(setSrc);
  }, [hash]);
  if (!src) return null;
  return (
    <div className="flex items-center gap-4 rounded-xl border border-line p-3">
      <img src={src} alt="" className="h-[150px] w-[150px] rounded-lg bg-white p-1" />
      <p className="text-[13px] text-muted">{tr("Scan this code with the phone's camera: it opens this page on the phone. Sign in there with your NAS account, then follow the steps.")}</p>
    </div>
  );
}

/** "Sync with my phone": the NAS's calendars and contacts in the phone's
 * own apps, through CalDAV / CardDAV. */
export function SyncPane({ me, calDAV }: { me: Me; calDAV: boolean }) {
  const qc = useQueryClient();
  const [device, setDevice] = useState<Device>(() => (isIOS() ? "iphone" : isAndroid() ? "android" : "iphone"));
  const info = useQuery({ queryKey: ["agenda-sync"], queryFn: () => api.get<SyncInfo>("/api/agenda/sync") });
  const enable = useAction(() => api.post("/api/agenda/sync/enable"), { success: tr("Phone sync is on"), onDone: () => { qc.invalidateQueries({ queryKey: ["agenda"] }); qc.invalidateQueries({ queryKey: ["agenda-sync"] }); } });
  const onPhone = isIOS() || isAndroid();
  if (info.isLoading) return <Spinner />;
  if (info.error) return <ErrorBox error={info.error} />;
  const s = info.data!;
  const on = calDAV || s.calDAV;

  return (
    <div className="max-w-3xl space-y-5">
      {!on && (
        me.role === "admin" ? (
          <Card>
            <div className="flex flex-wrap items-center gap-3">
              <p className="min-w-0 flex-1 text-[13.5px]">{tr("Phone sync is off on this NAS. Turn it on to see your calendars and contacts in the phone's own apps.")}</p>
              <Button variant="primary" loading={enable.isPending} onClick={() => enable.mutate()}>{tr("Turn on phone sync")}</Button>
            </div>
          </Card>
        ) : <Notice tone="warn">{tr("Phone sync is off on this NAS: ask an administrator to turn it on (Agenda, Sync with my phone).")}</Notice>
      )}
      {me.twoFactor && <Notice tone="warn">{tr("Your account uses two-step sign-in: phones cannot sync with it, because their calendar apps only send a password. Use another account for the phone, or turn two-step sign-in off.")}</Notice>}

      <Tabs<Device>
        value={device}
        onChange={setDevice}
        tabs={[
          { id: "iphone", label: <span className="flex items-center gap-1.5"><TabletSmartphone size={14} />{tr("iPhone or iPad")}</span> },
          { id: "android", label: <span className="flex items-center gap-1.5"><Smartphone size={14} />Android</span> },
          { id: "computer", label: <span className="flex items-center gap-1.5"><Laptop size={14} />{tr("Computer")}</span> },
        ]}
      />

      {device === "iphone" && (
        <Card title={tr("On an iPhone or iPad")}>
          <div className="space-y-4">
            {!onPhone && <OpenOnPhone hash="sync" />}
            <Steps>
              <li>
                {tr("On the iPhone, open this page in Safari and tap:")}
                <div className="mt-2"><a href="/api/agenda/sync/apple.mobileconfig" className="inline-flex items-center gap-2 rounded-lg bg-accent px-3.5 py-2 text-[13px] font-medium text-white"><Download size={15} />{tr("Download the iPhone profile")}</a></div>
              </li>
              <li>{tr("Open Settings: a line “Profile downloaded” is at the top. Tap it, then Install.")}</li>
              <li>{tr("Enter the password of your NAS account ({0}) when asked, twice: once for the calendars, once for the contacts.", s.user)}</li>
              <li>{tr("Open Calendar and Contacts: the calendars of the NAS (yours, the family's and those shared with you) appear after a minute.")}</li>
            </Steps>
            <details className="text-[12.5px] text-muted">
              <summary className="cursor-pointer">{tr("Without the profile (by hand)")}</summary>
              <div className="mt-2 space-y-2">
                <p>{tr("Settings → Calendar → Accounts → Add Account → Other → Add CalDAV Account, then the same with Add CardDAV Account:")}</p>
                <Value label={tr("Server")} value={`${s.host}:${s.port}`} />
                <Value label={tr("User name")} value={s.user} />
              </div>
            </details>
          </div>
        </Card>
      )}

      {device === "android" && (
        <Card title={tr("On an Android phone")}>
          <div className="space-y-4">
            {!onPhone && <OpenOnPhone hash="sync" />}
            <Steps>
              <li>{tr("Install the free DAVx⁵ app (Google Play or F-Droid).")}</li>
              <li>{tr("In DAVx⁵, tap +, then “Log in with URL and user name”, and enter:")}
                <div className="mt-2 space-y-2">
                  <Value label={tr("Base URL")} value={s.server} />
                  <Value label={tr("User name")} value={s.user} />
                </div>
                <p className="mt-1 text-[12.5px] text-muted">{tr("…and the password of your NAS account.")}</p>
              </li>
              <li>{tr("If DAVx⁵ asks whether to trust the certificate of the NAS, check that it names this NAS and accept it.")}</li>
              <li>{tr("Tick the calendars and the address book to sync. They then appear in the phone's Calendar and Contacts apps.")}</li>
            </Steps>
          </div>
        </Card>
      )}

      {device === "computer" && (
        <Card title={tr("On a computer (Thunderbird, macOS Calendar…)")}>
          <div className="space-y-4">
            <Steps>
              <li>{tr("Thunderbird: New Calendar → On the Network, and paste the calendar address. For contacts: New CardDAV Address Book with the contacts address.")}</li>
              <li>{tr("macOS: System Settings → Internet Accounts → Add Other Account → CalDAV account (and CardDAV account), type Advanced, with the addresses below.")}</li>
            </Steps>
            <div className="space-y-2">
              <Value label={tr("Calendar address")} value={s.caldav} />
              <Value label={tr("Contacts address")} value={s.carddav} />
              <Value label={tr("User name")} value={s.user} />
            </div>
          </div>
        </Card>
      )}

      <p className="text-[12.5px] text-muted">{tr("Changes made on a phone show here, and the other way round. Reminders set here also ring on the phones.")}</p>
    </div>
  );
}
