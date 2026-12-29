import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import { tr } from "../lib/i18n";
import type { Share } from "../lib/types";
import { addressesFor, addressList, nasNames, type ConnectInfo, type Proto, type ServiceAddress } from "../lib/serviceAddresses";
import { AppLink } from "./AppLink";
import { ServiceHelp, useConnectInfo } from "./ServiceHelp";

// The "What it does / How to use it" blocks of each way into the NAS (Control
// Panel › File sharing protocols, Network, Remote access), built on
// ServiceHelp with the real addresses of this NAS.

const labels = () => ({ name: tr("By name"), local: tr("By its network name (.local)"), ip: tr("By IP address (if the name is not found)") });

/** The addresses of a protocol, undefined while the NAS answers. */
function useAddresses(proto: Proto, opts?: { path?: string; port?: string | number }, withName = false): ServiceAddress[] | undefined {
  const q = useConnectInfo();
  if (!q.data) return q.isError ? [] : undefined;
  const l = labels();
  return addressList(addressesFor(proto, q.data, opts), withName ? l : { local: l.local, ip: l.ip });
}

const useShares = () => useQuery({ queryKey: ["shares"], queryFn: () => api.get<Share[]>("/api/shares"), staleTime: 30_000 });

const signIn = () => tr("Sign in with your NAS user name and password.");

export function SmbHelp({ off }: { off?: boolean }) {
  const addresses = useAddresses("smb", undefined, true);
  const shares = useShares();
  const info = useConnectInfo();
  const first = shares.data?.find((s) => s.smb)?.name;
  const example = first && info.data ? addressesFor("smb", info.data, { path: first }).name : "";
  return (
    <ServiceHelp id="smb" off={off} addresses={addresses}
      what={<>
        <p>{tr("SMB is how Windows, macOS and Linux open the shared folders of the NAS like a drive of the computer: you open, save and copy files directly.")}</p>
        <p>{tr("Each person sees only the folders they are allowed to open.")}</p>
      </>}
      steps={{
        windows: [tr("Open the File Explorer and right-click “This PC” → “Map network drive”."), tr("Paste the first address above, then click “Browse” or add the folder name at the end."), signIn()],
        mac: [tr("In the Finder, menu Go → Connect to Server (⌘K)."), tr("Paste the smb:// address above and click Connect."), signIn()],
        linux: [tr("In the file manager, open “Other Locations” (or “Network”)."), tr("Paste the smb:// address above in “Connect to Server”."), signIn()],
        phone: [tr("iPhone and iPad: in the Files app, tap ⋯ → Connect to Server and paste the smb:// address."), tr("Android: in a file manager that can open network folders (SMB), add a network location with this address.")],
      }}
      note={example ? tr("To open one folder directly, add its name at the end, for example {0}", example) : undefined} />
  );
}

export function NfsHelp() {
  const info = useConnectInfo();
  const shares = useShares();
  const nfs = (shares.data ?? []).filter((s) => s.nfs);
  const addresses: ServiceAddress[] | undefined = !info.data || !shares.data ? undefined : nfs.flatMap((s) => {
    const a = addressesFor("nfs", info.data as ConnectInfo, { path: s.path });
    return [{ label: s.name, value: a.local }, ...(a.ip ? [{ label: tr("{0} (by IP address)", s.name), value: a.ip }] : [])];
  });
  const { local } = nasNames(info.data ?? { hostname: "", ips: [] });
  return (
    <ServiceHelp id="nfs" addresses={addresses}
      what={<>
        <p>{tr("NFS shares folders with Linux computers, media players and virtualisation servers. It trusts the address of the computer instead of asking for a password, so keep it for devices of your home network.")}</p>
        <p>{tr("NFS is turned on folder by folder, in the settings of each shared folder.")}</p>
      </>}
      steps={{
        linux: [tr("Install the NFS client (package nfs-common or nfs-utils)."), tr("Mount the folder: sudo mount -t nfs {0} /mnt/nas", nfs[0] ? `${local}:${nfs[0].path}` : `${local}:/srv/…`), tr("To mount it at each start, add the same line to /etc/fstab.")],
        mac: [tr("In the Finder, menu Go → Connect to Server (⌘K)."), tr("Type nfs:// followed by the address above, for example {0}", nfs[0] ? `nfs://${local}${nfs[0].path}` : `nfs://${local}/srv/…`)],
        windows: [tr("Windows needs the “Client for NFS” feature (Pro editions); SMB is simpler on Windows.")],
      }}
      note={nfs.length === 0 && shares.data ? <>{tr("No folder is shared over NFS yet.")} <AppLink to="/shares" className="text-accent underline">{tr("Open the shared folders")}</AppLink></> : undefined} />
  );
}

export function WebDavHelp({ off }: { off?: boolean }) {
  const addresses = useAddresses("webdav");
  return (
    <ServiceHelp id="webdav" off={off} addresses={addresses}
      what={<p>{tr("WebDAV opens the shared folders over the web (HTTPS), from a computer or from phone apps. It goes through firewalls more easily than SMB, but it is slower for big files.")}</p>}
      steps={{
        windows: [tr("Open the File Explorer and right-click “This PC” → “Map network drive”."), tr("Paste the address above and tick “Connect using different credentials”."), signIn()],
        mac: [tr("In the Finder, menu Go → Connect to Server (⌘K)."), tr("Paste the address above and click Connect."), signIn()],
        linux: [tr("In the file manager, use “Connect to Server” and replace https:// with davs://."), signIn()],
        phone: [tr("Use a file app that supports WebDAV and paste the address above.")],
      }}
      note={tr("Accounts with two-factor authentication cannot use WebDAV (the protocol has no field for the code).")} />
  );
}

export function CalDavHelp({ off }: { off?: boolean }) {
  const q = useConnectInfo();
  const addresses = q.data ? [
    ...addressList(addressesFor("caldav", q.data), { local: tr("Calendars (CalDAV)"), ip: tr("Calendars, by IP address") }),
    ...addressList(addressesFor("carddav", q.data), { local: tr("Contacts (CardDAV)"), ip: tr("Contacts, by IP address") }),
  ] : undefined;
  return (
    <ServiceHelp id="caldav" off={off} addresses={addresses}
      what={<p>{tr("Keeps the calendars and contacts of each account on the NAS, in sync with phones and mail apps, without another online account.")}</p>}
      steps={{
        phone: [tr("iPhone: Settings → Calendar → Accounts → Add Account → Other → Add CalDAV Account, then paste the calendar address."), tr("Android: install a CalDAV/CardDAV sync app (for example DAVx⁵) and paste the address.")],
        mac: [tr("Calendar → Settings → Accounts → + → Other CalDAV account, then paste the calendar address.")],
        windows: [tr("Thunderbird: New → Calendar → On the network, then paste the calendar address.")],
        linux: [tr("Thunderbird or GNOME Calendar: add a network calendar and paste the calendar address.")],
      }}
      note={tr("Sign in with the NAS account and its password; each account gets one calendar and one address book, named « default ».")} />
  );
}

export function FtpHelp({ off, tls }: { off?: boolean; tls?: boolean }) {
  const addresses = useAddresses("ftp");
  return (
    <ServiceHelp id="ftp" off={off} addresses={addresses}
      what={<p>{tr("FTP is an old way to send files, still used by scanners, cameras and some software. Prefer SMB or SFTP for everything else.")}</p>}
      steps={{
        windows: [tr("Install an FTP client such as FileZilla or WinSCP."), tr("Paste the address above in the host field and sign in with your NAS user name and password."), ...(tls ? [tr("Choose “Require explicit FTP over TLS” as encryption.")] : [])],
        mac: [tr("Install an FTP client such as FileZilla or Cyberduck."), tr("Paste the address above in the host field and sign in with your NAS user name and password."), ...(tls ? [tr("Choose “Require explicit FTP over TLS” as encryption.")] : [])],
        linux: [tr("Use FileZilla, or lftp in a terminal."), tr("Paste the address above in the host field and sign in with your NAS user name and password.")],
        phone: [tr("On a scanner or a camera: enter the name or IP address of the NAS, port 21, a NAS user name and its password.")],
      }} />
  );
}

export function SftpHelp({ off }: { off?: boolean }) {
  const addresses = useAddresses("sftp");
  return (
    <ServiceHelp id="sftp" off={off} addresses={addresses}
      what={<p>{tr("SFTP sends files encrypted over SSH. It suits transfers from outside the home and scripts.")}</p>}
      steps={{
        windows: [tr("Install WinSCP or FileZilla, choose the SFTP protocol and paste the address above."), signIn()],
        mac: [tr("Install Cyberduck or FileZilla, choose SFTP and paste the address above."), signIn()],
        linux: [tr("In the file manager, use “Connect to Server” with the address above, or type sftp user@address in a terminal."), signIn()],
        phone: [tr("Use a file app that supports SFTP and paste the address above.")],
      }} />
  );
}

/** Network › General: how to reach the interface on the local network. */
export function WebAccessHelp() {
  const addresses = useAddresses("web");
  return (
    <ServiceHelp id="web" addresses={addresses}
      what={<>
        <p>{tr("Every device of your home network can open this interface with the network name of the NAS, without remembering its IP address.")}</p>
        <p>{tr("The name ends with .local; the router can change the IP address, the name stays.")}</p>
      </>}
      steps={{
        windows: [tr("Open a web browser and paste the first address above."), tr("If the page does not open, use the IP address instead.")],
        mac: [tr("Open Safari or another browser and paste the first address above.")],
        linux: [tr("Open a web browser and paste the first address above (the .local name needs Avahi, installed on most systems).")],
        phone: [tr("Open the browser of the phone, connected to the home Wi-Fi, and paste the address above. Or install the StrataOS app.")],
      }} />
  );
}

/** Remote access › Overview: the ways in from outside the home. */
export function RemoteHelp({ ddns }: { ddns?: string }) {
  const httpsPort = useConnectInfo().data?.httpsPort;
  const addresses: ServiceAddress[] = ddns ? [{ label: tr("From outside (dynamic DNS name)"), value: `https://${ddns}${httpsPort && httpsPort !== "443" ? `:${httpsPort}` : ""}` }] : [];
  return (
    <ServiceHelp id="remote" addresses={addresses}
      what={<>
        <p>{tr("Remote access lets you reach the NAS when you are away from home: your files, photos and apps, as if you were at home.")}</p>
        <p>{tr("The safest way is a VPN or Tailscale: nothing of the NAS is open to the whole Internet.")}</p>
      </>}
      steps={{
        phone: [tr("Install the StrataOS app or the WireGuard / Tailscale app, then add this NAS (a QR code is shown when you add a device).")],
        windows: [tr("Install WireGuard or Tailscale, import the device file made here, then open the usual address of the NAS.")],
        mac: [tr("Install WireGuard or Tailscale, import the device file made here, then open the usual address of the NAS.")],
        linux: [tr("Install WireGuard or Tailscale, import the device file made here, then open the usual address of the NAS.")],
      }}
      note={ddns ? tr("This address answers from outside only when your router forwards the port to the NAS. With a VPN or Tailscale, use the usual address of the NAS instead.") : tr("Not sure which method to use? Start the assistant above.")} />
  );
}
