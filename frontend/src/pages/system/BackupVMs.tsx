import { useQuery } from "@tanstack/react-query";
import { api } from "../../lib/api";
import type { BackupTask } from "../../lib/types";
import { Checkbox, Field, Select } from "../../components/ui";
import { tr } from "../../lib/i18n";
import { simpleMode, useUILevel } from "../../lib/uilevel";

type VMList = { installed: boolean; vms: { name: string; template: boolean; state: string }[] };
type CTList = { installed: boolean; containers: { name: string }[] };

// Virtual machines of a backup task: definition and disks, copied consistently.
export function BackupVMPicker({ b, set }: { b: BackupTask; set: (k: Partial<BackupTask>) => void }) {
  const { data } = useQuery({ queryKey: ["vms"], queryFn: () => api.get<VMList>("/api/vms") });
  const cts = useQuery({ queryKey: ["lxc-list"], queryFn: () => api.get<CTList>("/api/lxc") });
  const ctPicker = <><BackupContainerPicker b={b} set={set} list={cts.data?.installed ? cts.data.containers : []} /><BackupStackPicker b={b} set={set} /><BackupMediaServerPicker b={b} set={set} /><BackupSyncthingPicker b={b} set={set} /></>;
  if (!data?.installed || data.vms.length === 0) return ctPicker;
  const chosen = b.vms ?? [];
  return (
    <div className="space-y-4">
      <div>
      <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Virtual machines")}</div>
      <div className="grid gap-2 sm:grid-cols-2">
        {data.vms.map((vm) => (
          <Checkbox key={vm.name} checked={chosen.includes(vm.name)} onChange={(v) => set({ vms: v ? [...chosen, vm.name] : chosen.filter((x) => x !== vm.name) })}
            label={<span className="text-[13px]">{vm.name}{vm.template && <span className="text-muted text-[11px]"> · {tr("template")}</span>}</span>} />
        ))}
      </div>
      {chosen.length > 0 && (
        <Field label={tr("Running VMs")} className="mt-3" hint={b.destType === "datastore" ? tr("Each disk is read as an image while the VM is held still, then the definition and the UEFI variables are stored with it.") : tr("The definition, the disks and the UEFI variables are copied into a \"vms\" folder at the destination.")}>
          <Select value={b.vmMode ?? ""} onChange={(e) => set({ vmMode: e.target.value as BackupTask["vmMode"] })}>
            <option value="">{tr("Live snapshot (file systems frozen by the guest agent when available)")}</option>
            <option value="suspend">{tr("Pause the VM during the copy")}</option>
            <option value="shutdown">{tr("Shut the VM down during the copy")}</option>
          </Select>
        </Field>
      )}
      </div>
      {ctPicker}
    </div>
  );
}

// LXC containers of a backup task: a tar.zst archive each, taken from a snapshot when they run.
function BackupContainerPicker({ b, set, list }: { b: BackupTask; set: (k: Partial<BackupTask>) => void; list: { name: string }[] }) {
  if (list.length === 0) return null;
  const chosen = b.containers ?? [];
  return (
    <div>
      <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Containers (LXC)")}</div>
      <div className="grid gap-2 sm:grid-cols-2">
        {list.map((c) => (
          <Checkbox key={c.name} checked={chosen.includes(c.name)} onChange={(v) => set({ containers: v ? [...chosen, c.name] : chosen.filter((x) => x !== c.name) })} label={<span className="text-[13px]">{c.name}</span>} />
        ))}
      </div>
      {chosen.length > 0 && <div className="text-muted mt-2 text-[12px]">{b.destType === "datastore" ? tr("Each container is stored as an archive cut into blocks (from a snapshot when it runs on Btrfs, ZFS or a disk image).") : tr("Each container is written as lxc/<name>.tar.zst at the destination (from a snapshot when it runs on Btrfs, ZFS or a disk image).")}</div>}
    </div>
  );
}

// Docker compose stacks of a backup task: compose file, .env, volumes and app
// folders (not the shared folders), in a "stacks" folder at the destination.
function BackupStackPicker({ b, set }: { b: BackupTask; set: (k: Partial<BackupTask>) => void }) {
  const { data } = useQuery({ queryKey: ["stacks"], queryFn: () => api.get<{ name: string }[]>("/api/docker/stacks") });
  const ui = useUILevel();
  if (!data?.length || b.destType === "datastore" || (simpleMode(ui) && !b.stacks?.length)) return null;
  const chosen = b.stacks ?? [];
  return (
    <div>
      <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Docker stacks")}</div>
      <div className="grid gap-2 sm:grid-cols-2">
        {data.map((s) => (
          <Checkbox key={s.name} checked={chosen.includes(s.name)} onChange={(v) => set({ stacks: v ? [...chosen, s.name] : chosen.filter((x) => x !== s.name) })} label={<span className="text-[13px]">{s.name}</span>} />
        ))}
      </div>
      {(chosen.length > 0 || (b.mediaServers?.length ?? 0) > 0) && (
        <Field label={tr("Running stacks")} className="mt-3" hint={tr("The compose file, the .env, the named volumes and the app folders are copied into a \"stacks\" folder at the destination. Shared folders (your files, media) are backed up as shares, not with the stack.")}>
          <Select value={b.stackMode ?? ""} onChange={(e) => set({ stackMode: e.target.value as BackupTask["stackMode"] })}>
            <option value="">{tr("Stop the stack during the copy (safest for databases)")}</option>
            <option value="live">{tr("Copy it running")}</option>
          </Select>
        </Field>
      )}
    </div>
  );
}

// Media servers installed as packages (Jellyfin, Plex): their settings,
// accounts and libraries, in a "mediaservers" folder at the destination (the
// media themselves are shared folders). In a container, they go with their stack.
function BackupMediaServerPicker({ b, set }: { b: BackupTask; set: (k: Partial<BackupTask>) => void }) {
  const { data } = useQuery({ queryKey: ["mediaservers"], queryFn: () => api.get<{ id: string; name: string; mode: string }[]>("/api/mediaservers") });
  const list = (data ?? []).filter((m) => m.mode === "native" || b.mediaServers?.includes(m.id));
  if (list.length === 0 || b.destType === "datastore") return null;
  const chosen = b.mediaServers ?? [];
  return (
    <div>
      <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("Media servers")}</div>
      <div className="grid gap-2 sm:grid-cols-2">
        {list.map((m) => (
          <Checkbox key={m.id} checked={chosen.includes(m.id)} onChange={(v) => set({ mediaServers: v ? [...chosen, m.id] : chosen.filter((x) => x !== m.id) })} label={<span className="text-[13px]">{m.name}</span>} />
        ))}
      </div>
      {chosen.length > 0 && <div className="text-muted mt-2 text-[12px]">{tr("Their settings, accounts and libraries are copied into a \"mediaservers\" folder at the destination, the server stopped for a moment. Your films and music are backed up with their shared folders.")}</div>}
    </div>
  );
}

// Syncthing installed as a package: its settings, device keys and database,
// in the same "mediaservers" folder at the destination (the folders it
// syncs are shared folders, backed up as such).
function BackupSyncthingPicker({ b, set }: { b: BackupTask; set: (k: Partial<BackupTask>) => void }) {
  const { data } = useQuery({ queryKey: ["syncthing"], queryFn: () => api.get<{ installed: boolean }>("/api/syncthing") });
  const chosen = b.mediaServers ?? [];
  const on = chosen.includes("syncthing");
  if ((!data?.installed && !on) || b.destType === "datastore") return null;
  return (
    <div>
      <div className="mb-2 text-[12.5px] font-medium text-muted">{tr("File sync")}</div>
      <Checkbox checked={on} onChange={(v) => set({ mediaServers: v ? [...chosen, "syncthing"] : chosen.filter((x) => x !== "syncthing") })} label={<span className="text-[13px]">Syncthing</span>} />
      {on && <div className="text-muted mt-2 text-[12px]">{tr("Its settings and device ID are copied into a \"mediaservers\" folder at the destination, Syncthing stopped for a moment. The folders it syncs are backed up with their shared folders.")}</div>}
    </div>
  );
}
