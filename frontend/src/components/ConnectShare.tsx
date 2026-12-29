import { useQuery } from "@tanstack/react-query";
import { Copy, Laptop } from "lucide-react";
import { api } from "../lib/api";
import { tr } from "../lib/i18n";
import { copyText } from "../lib/clipboard";
import type { ConnectInfo } from "../lib/serviceAddresses";
import { openAccountDialog } from "../lib/intent";
import { Button, Modal, Spinner, useUI } from "./ui";

// "Open on my computer": the address of a shared folder as computers of the
// local network reach it — the NAS name from the server (GET /api/connect),
// never the address of the browser bar, which may be localhost, a domain,
// a tunnel or a proxy — with short steps for Windows, macOS, Linux and
// phones, and its local IP address when the name is not found. Open to
// every account, from the shared folders, Files and the home page.

export type { ConnectInfo };

/** The addresses of a shared folder: Windows (UNC) and smb:// URLs. */
export function shareAddresses(info: ConnectInfo, share: string) {
  const enc = encodeURIComponent(share);
  const ip = info.ips[0];
  return {
    windows: `\\\\${info.hostname}\\${share}`,
    mac: `smb://${info.hostname}.local/${enc}`,
    ipWindows: ip ? `\\\\${ip}\\${share}` : "",
    ipUrl: ip ? `smb://${ip}/${enc}` : "",
  };
}

/** One address to type, with its copy button. */
export function Address({ text }: { text: string }) {
  const { toast } = useUI();
  return (
    <div className="flex items-center gap-2">
      <code className="mono min-w-0 flex-1 break-all rounded-lg bg-panel-2 px-3 py-2 text-[13px]">{text}</code>
      <Button size="sm" icon={<Copy size={14} />} aria-label={tr("Copy {0}", text)} onClick={async () => toast((await copyText(text)) ? tr("Copied") : tr("Select the address and copy it by hand"))}>{tr("Copy")}</Button>
    </div>
  );
}

function Steps({ items }: { items: string[] }) {
  return <ol className="list-decimal space-y-0.5 pl-5 text-[12.5px] text-muted">{items.map((s) => <li key={s}>{s}</li>)}</ol>;
}

/** The window: how to open one shared folder from a computer or a phone. */
export function ConnectShare({ name, onClose }: { name: string; onClose: () => void }) {
  const q = useQuery({ queryKey: ["connect"], queryFn: () => api.get<ConnectInfo>("/api/connect"), staleTime: 60_000 });
  const a = q.data ? shareAddresses(q.data, name) : null;
  return (
    <Modal open onClose={onClose} title={tr("Open {0} on my computer", name)} footer={<Button onClick={onClose}>{tr("Close")}</Button>}>
      {!a ? <Spinner /> : (
        <div className="space-y-5 text-[13px]">
          <section className="space-y-2">
            <h4 className="font-semibold">{tr("From Windows")}</h4>
            <Address text={a.windows} />
            <Steps items={[tr("Open the File Explorer and right-click “This PC” → “Map network drive”."), tr("Paste the address above and tick “Reconnect at sign-in”."), tr("Click Finish, then sign in with your NAS user name and password.")]} />
          </section>
          <section className="space-y-2">
            <h4 className="font-semibold">{tr("From a Mac")}</h4>
            <Address text={a.mac} />
            <Steps items={[tr("In the Finder, menu Go → Connect to Server (⌘K)."), tr("Paste the address above and click “+” to keep it in the list."), tr("Click Connect, then sign in with your NAS user name and password.")]} />
          </section>
          <section className="space-y-2">
            <h4 className="font-semibold">{tr("From Linux")}</h4>
            <Address text={a.mac} />
            <Steps items={[tr("In the file manager, open “Other Locations” (or “Network”)."), tr("Paste the address above in “Connect to Server”, then sign in with your NAS user name and password.")]} />
          </section>
          <section className="space-y-2">
            <h4 className="font-semibold">{tr("From a phone or a tablet")}</h4>
            <p className="text-[12.5px] text-muted">{tr("iPhone and iPad: in the Files app, tap ⋯ → Connect to Server and paste the address. Android: in a file manager that can open network folders (SMB), add a network location with this address.")}</p>
            <Address text={a.ipUrl || a.mac} />
          </section>
          {a.ipWindows && (
            <section className="space-y-2 rounded-xl bg-panel-2 px-3 py-3">
              <h4 className="font-semibold">{tr("If it does not work")}</h4>
              <p className="text-[12.5px] text-muted">{tr("Use the address of the NAS on your local network instead of its name:")}</p>
              <Address text={a.ipWindows} />
              <Address text={a.ipUrl} />
            </section>
          )}
          <section className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
            <Laptop size={18} className="text-accent" />
            <span className="min-w-0 flex-1 text-[12.5px]">{tr("To keep a folder of your computer in sync with the NAS, use the StrataOS desktop app.")}</span>
            <Button size="sm" onClick={() => { onClose(); openAccountDialog("devices"); }}>{tr("Desktop app")}</Button>
          </section>
        </div>
      )}
    </Modal>
  );
}
