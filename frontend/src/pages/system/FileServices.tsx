import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Calendar, Globe, KeyRound, Plug, Server } from "lucide-react";
import { api } from "../../lib/api";
import { useAction } from "../../lib/hooks";
import { Button, Card, ErrorBox, Field, Input, Notice, Spinner, Switch } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { S3Service } from "../../components/S3Service";
import { LockedFilesCard } from "../../components/files/LockLabels";
import type { Me } from "../../lib/types";
import { simpleMode, useUILevel } from "../../lib/uilevel";
import { CalDavHelp, FtpHelp, SftpHelp, WebDavHelp } from "../../components/ProtocolHelp";
import { ApplyBar } from "./cp/Module";

type Config = { webdav: boolean; calDAV?: boolean; ftp: boolean; ftpRequireTls: boolean; ftpPassiveMin: number; ftpPassiveMax: number; sftp: boolean };
type Data = { config: Config; ftpInstalled: boolean; sftpInstalled: boolean; httpsPort: string };

/** Which part of the file services a tab of Control Panel › File sharing
 *  protocols shows: WebDAV and calendars, FTP and SFTP, or the rest (S3,
 *  locked files). Each tab is the settings, then the help blocks, then the
 *  Apply bar. */
export type FileServicesPart = "webdav" | "ftp" | "other";

export function FileServicesTab({ part }: { part: FileServicesPart }) {
  const { data, isLoading, error } = useQuery({ queryKey: ["fileservices"], queryFn: () => api.get<Data>("/api/fileservices") });
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.get<Me>("/api/me"), staleTime: 60000 });
  const advanced = !simpleMode(useUILevel(me.data));
  const [c, setC] = useState<Config | null>(null);
  const save = useAction(() => api.put("/api/fileservices", c), { success: tr("File services applied") });
  const installFTP = useAction(() => api.post("/api/system/components/ftp/install"));
  useEffect(() => { if (data) setC(data.config); }, [data]);
  if (part === "other") {
    return (
      <div className="space-y-5">
        <S3Service />
        <LockedFilesCard advanced={advanced} />
      </div>
    );
  }
  if (isLoading || !data || !c) return <div><ErrorBox error={error} /><Spinner /></div>;
  const set = (k: Partial<Config>) => setC({ ...c, ...k });
  const dirty = JSON.stringify(c) !== JSON.stringify(data.config);

  return (
    <div>
      <ErrorBox error={error || save.error} />
      <div className="mb-4"><Notice>{tr("Each user sees the shared folders they have access to, read-only or read-write, as with SMB. Disabled accounts have no access.")}</Notice></div>
      {part === "webdav" ? <>
        <div className="space-y-5">
        <Card title={<span className="flex items-center gap-2"><Globe size={16} className="text-accent" />WebDAV</span>}>
          <div className="space-y-4">
            <Switch checked={c.webdav} onChange={(v) => set({ webdav: v })} label={tr("Enable WebDAV")} hint={tr("Mount shares as a network drive on Windows, macOS, Linux, or from a mobile app")} />
          </div>
        </Card>

        <Card title={<span className="flex items-center gap-2"><Calendar size={16} className="text-accent" />{tr("CalDAV / CardDAV")}</span>}>
          <div className="space-y-4">
            <Switch checked={c.calDAV ?? false} onChange={(v) => set({ calDAV: v })} label={tr("Enable calendars and address books (CalDAV / CardDAV)")} hint={tr("Sync the calendars and contacts of the accounts natively with iPhone, Android and Thunderbird, without another server.")} />
          </div>
        </Card>

        </div>
        <WebDavHelp off={!data.config.webdav} />
        <CalDavHelp off={!data.config.calDAV} />
      </> : <>
        <div className="space-y-5">
        <Card title={<span className="flex items-center gap-2"><Server size={16} className="text-accent" />{tr("FTP / FTPS")}</span>}>
          {!data.ftpInstalled ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="text-muted text-[13px]">{tr("The FTP server (vsftpd) is not installed.")}</div>
              <Button icon={<Plug size={15} />} loading={installFTP.isPending} onClick={() => installFTP.mutate()}>{tr("Install")}</Button>
            </div>
          ) : (
            <div className="space-y-4">
              <Switch checked={c.ftp} onChange={(v) => set({ ftp: v })} label={tr("Enable FTP server")} hint={tr("Port 21. Useful for cameras, scanner-printers and old software")} />
              {c.ftp && (
                <>
                  <Switch checked={c.ftpRequireTls} onChange={(v) => set({ ftpRequireTls: v })} label={tr("Require encryption (explicit FTPS)")} hint={tr("Recommended: without encryption, passwords are sent in clear text. Disable only for a device that does not support FTPS")} />
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={tr("Passive ports — start")}><Input type="number" min={1024} max={65535} value={c.ftpPassiveMin} onChange={(e) => set({ ftpPassiveMin: +e.target.value })} /></Field>
                    <Field label={tr("Passive ports — end")} hint={tr("To forward on your router for access from the Internet")}><Input type="number" min={1024} max={65535} value={c.ftpPassiveMax} onChange={(e) => set({ ftpPassiveMax: +e.target.value })} /></Field>
                  </div>
                </>
              )}
            </div>
          )}
        </Card>

        <Card title={<span className="flex items-center gap-2"><KeyRound size={16} className="text-accent" />SFTP</span>}>
          {!data.sftpInstalled ? <div className="text-muted text-[13px]">{tr("The SSH server (openssh-server) is not installed.")}</div> : (
            <div className="space-y-4">
              <Switch checked={c.sftp} onChange={(v) => set({ sftp: v })} label={tr("Allow SFTP for all users")} hint={tr("Transfer encrypted over SSH (port 22), with FileZilla, WinSCP, Cyberduck…")} />
              <div className="text-muted text-[12.5px]">{tr("Users without \"SSH access\" only get SFTP, confined to the NAS storage. Those with SSH access (administrators) keep their full shell, SFTP included. Uploaded files can be modified by other authorized members, unless the client software enforces its own permissions (as with the command-line sftp client).")}</div>
            </div>
          )}
        </Card>
        </div>
        {data.ftpInstalled && <FtpHelp off={!data.config.ftp} tls={data.config.ftpRequireTls} />}
        {data.sftpInstalled && <SftpHelp off={!data.config.sftp} />}
      </>}
      <ApplyBar dirty={dirty} busy={save.isPending} onApply={() => save.mutate()} onCancel={() => setC(data.config)} />
    </div>
  );
}
