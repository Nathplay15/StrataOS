// The page a guest opens with a pass (/g/<token>), without a NAS account:
// the Wi-Fi with its QR code, the house instructions and the emergency
// contacts the pass shows. It calls only GET /api/g/<token>.
import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { CalendarClock, Copy, DoorOpen, Eye, EyeOff, MessageSquareText, NotebookPen, Phone, Siren, Wifi, X } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { dateTime } from "../lib/format";
import { telLink } from "../lib/guests";
import { tr } from "../lib/i18n";
import { Button, Card, Empty, Spinner } from "../components/ui";
import { LangSwitch } from "../components/LangSwitch";
import logo from "../logo.svg";

type GuestWiFi = { ssid: string; password?: string; security: string; hidden?: boolean; qr: string };
type Contact = { name: string; phone: string; note?: string };
type GuestView = { title: string; name: string; note?: string; expires: string; wifi?: GuestWiFi; instructions?: string; contacts: Contact[] };

function WiFiCard({ wifi }: { wifi: GuestWiFi }) {
  const [qr, setQr] = useState("");
  const [show, setShow] = useState(false);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    QRCode.toDataURL(wifi.qr, { margin: 1, width: 240 }).then(setQr).catch(() => setQr(""));
  }, [wifi.qr]);
  return (
    <Card title={<span className="flex items-center gap-2"><Wifi size={16} className="text-accent" />{tr("Wi-Fi")}</span>}>
      <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
        {qr && <img src={qr} alt={tr("QR code of the Wi-Fi")} width={200} height={200} className="rounded-xl bg-white p-2" />}
        <div className="min-w-0 flex-1 space-y-3 text-[14px]">
          <p className="text-muted text-[13px]">{tr("Point your phone's camera at the code to join the network, or type the name and password.")}</p>
          <div>
            <div className="text-muted text-[12px]">{tr("Network name")}</div>
            <div className="break-all text-[17px] font-semibold">{wifi.ssid}</div>
            {wifi.hidden && <div className="text-muted text-[12px]">{tr("Hidden network: add it by its name.")}</div>}
          </div>
          {wifi.password ? (
            <div>
              <div className="text-muted text-[12px]">{tr("Password")}</div>
              <div className="flex flex-wrap items-center gap-2">
                <code className="break-all rounded-lg bg-panel-2 px-2 py-1 text-[16px]">{show ? wifi.password : "•".repeat(Math.min(wifi.password.length, 16))}</code>
                <Button size="sm" variant="ghost" icon={show ? <EyeOff size={14} /> : <Eye size={14} />} onClick={() => setShow(!show)}>{show ? tr("Hide") : tr("Show")}</Button>
                <Button size="sm" variant="ghost" icon={<Copy size={14} />} onClick={async () => setCopied(await copyText(wifi.password!))}>{copied ? tr("Copied") : tr("Copy")}</Button>
              </div>
            </div>
          ) : <div className="text-muted text-[13px]">{tr("Open network: no password.")}</div>}
        </div>
      </div>
    </Card>
  );
}

/** Page opened by a guest pass (/g/<token>), without an account. */
export default function GuestPass({ token }: { token: string }) {
  const { data, isLoading, error } = useQuery({ queryKey: ["guest", token], queryFn: () => api.get<GuestView>(`/api/g/${token}`), retry: false, refetchInterval: 5 * 60_000 });
  useEffect(() => {
    document.title = data?.title || tr("Welcome");
    // The address is the key: keep it out of the referrer of any link.
    const m = document.createElement("meta");
    m.name = "referrer";
    m.content = "no-referrer";
    document.head.appendChild(m);
    return () => m.remove();
  }, [data?.title]);

  let body;
  if (isLoading) body = <Spinner />;
  else if (error || !data) {
    const busy = error instanceof ApiError && error.status === 429;
    body = (
      <Card>
        <Empty icon={<X />} title={busy ? tr("Too many tries") : tr("This guest pass has expired or was removed")}
          text={busy ? tr("Wait a moment, then open the link again.") : tr("Ask the person who gave it to you for a new one.")} />
      </Card>
    );
  } else {
    const nothing = !data.wifi && !data.instructions && !data.contacts.length && !data.note;
    body = (
      <div className="space-y-4">
        <div className="flex items-center gap-2 text-muted text-[13px]">
          <CalendarClock size={15} />
          {tr("This pass works until {0}.", dateTime(data.expires))}
        </div>
        {data.note && (
          <Card>
            <div className="flex items-start gap-3">
              <MessageSquareText size={18} className="mt-0.5 shrink-0 text-accent" />
              <p className="whitespace-pre-wrap break-words text-[14px]">{data.note}</p>
            </div>
          </Card>
        )}
        {data.wifi && <WiFiCard wifi={data.wifi} />}
        {data.contacts.length > 0 && (
          <Card title={<span className="flex items-center gap-2"><Siren size={16} className="text-danger" />{tr("Emergency contacts")}</span>}>
            <ul className="divide-y divide-line">
              {data.contacts.map((c, i) => {
                const tel = telLink(c.phone);
                return (
                  <li key={i} className="flex flex-wrap items-center gap-3 py-3 first:pt-0 last:pb-0">
                    <div className="min-w-0 flex-1">
                      <div className="font-medium">{c.name}</div>
                      {c.note && <div className="text-muted text-[13px]">{c.note}</div>}
                      {c.phone && <div className="text-[14px]">{c.phone}</div>}
                    </div>
                    {tel && <a href={tel}><Button variant="primary" icon={<Phone size={15} />}>{tr("Call")}</Button></a>}
                  </li>
                );
              })}
            </ul>
          </Card>
        )}
        {data.instructions && (
          <Card title={<span className="flex items-center gap-2"><NotebookPen size={16} className="text-accent" />{tr("House instructions")}</span>}>
            <p className="whitespace-pre-wrap break-words text-[14.5px] leading-relaxed">{data.instructions}</p>
          </Card>
        )}
        {nothing && <Card><Empty title={tr("Nothing to show on this pass")} /></Card>}
      </div>
    );
  }

  return (
    <div className="min-h-screen bg-bg">
      <header className="flex items-center gap-3 border-b border-line px-5 py-3">
        <img src={logo} alt="" className="h-7 w-7" />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2 truncate font-semibold"><DoorOpen size={16} className="text-accent" />{data?.title || tr("Welcome")}</div>
          {data && <div className="truncate text-muted text-[12px]">{tr("Guest pass for {0}", data.name)}</div>}
        </div>
        <LangSwitch className="flex items-center gap-1.5 text-muted text-[12.5px]" />
      </header>
      <main className="mx-auto max-w-2xl p-4 sm:p-6">{body}</main>
    </div>
  );
}
