// The names of the other NAS systems (Synology, QNAP, UGREEN, TerraMaster)
// and where the same thing is here: one table for the global search and the
// "Coming from…" section of Help. No imports, so it is unit tested as it is
// (otherNas.test.ts): the texts go through the tr given by the caller (the
// identity by default), which also marks them for the translation check.

export type Brand = "Synology" | "QNAP" | "UGREEN" | "TerraMaster";

export const BRANDS: Brand[] = ["Synology", "QNAP", "UGREEN", "TerraMaster"];

export interface OtherName {
  /** "" for a plain question ("free space"), not the name of another NAS. */
  brand: Brand | "";
  /** The name over there, as people type it. */
  name: string;
  /** Other spellings and the translated names of the other NAS's own interface. */
  aka?: string[];
  /** The route here. */
  target: string;
  /** The name of the place here. */
  label: string;
  /** A short hint when the match is not one for one. */
  note?: string;
}

type T = (en: string) => string;

/** The table, with its texts in the language of tr. */
export function otherNames(tr: T = (s) => s): OtherName[] {
  const here = tr("This interface (StrataOS)");
  const files = tr("Files");
  const photos = tr("Photos");
  const media = tr("Videos");
  const backup = tr("Backup");
  const apps = tr("App Center");
  const docker = tr("Docker");
  const vms = tr("Virtual machines");
  const surveillance = tr("Surveillance");
  const remote = tr("Remote access");
  const storage = tr("Storage Manager");
  const migration = tr("Migration");
  const sync = tr("Folders kept in sync by the StrataOS app for computers (Help → The app for computers).");
  const snapshots = tr("Snapshots (previous versions) are made per volume, in Storage Manager → Volumes.");
  const pcBackup = tr("Computers back themselves up with the StrataOS app for computers; virtual machines from Backup.");
  const brandRow = (brand: Brand): OtherName => ({ brand, name: brand, target: "/migration", label: migration, note: tr("Copy the files of your old NAS here, at your pace.") });
  return [
    brandRow("Synology"),
    { brand: "Synology", name: "DSM", aka: ["DiskStation Manager"], target: "/", label: here },
    { brand: "Synology", name: "File Station", target: "/files", label: files },
    { brand: "Synology", name: "Hyper Backup", target: "/backup", label: backup },
    { brand: "Synology", name: "Active Backup for Business", aka: ["Active Backup", "ABB"], target: "/backup", label: backup, note: pcBackup },
    { brand: "Synology", name: "Snapshot Replication", target: "/storage/volumes", label: storage, note: snapshots },
    { brand: "Synology", name: "Synology Drive", aka: ["Drive"], target: "/files", label: files, note: sync },
    { brand: "Synology", name: "Synology Photos", aka: ["Moments"], target: "/photos", label: photos },
    { brand: "Synology", name: "Photo Station", target: "/photos", label: photos },
    { brand: "Synology", name: "Video Station", target: "/media", label: media },
    { brand: "Synology", name: "Audio Station", target: "/music", label: tr("Music") },
    { brand: "Synology", name: "Download Station", target: "/downloads", label: tr("Downloads") },
    { brand: "Synology", name: "Package Center", aka: [tr("Package Center")], target: "/apps", label: apps },
    { brand: "Synology", name: "Container Manager", target: "/docker/containers", label: docker },
    { brand: "Synology", name: "Virtual Machine Manager", aka: ["VMM"], target: "/vms", label: vms },
    { brand: "Synology", name: "Surveillance Station", target: "/surveillance", label: surveillance },
    { brand: "Synology", name: "QuickConnect", target: "/system/remote", label: remote },
    { brand: "Synology", name: "Storage Manager", target: "/storage/volumes", label: storage },
    { brand: "Synology", name: "Storage Pool", aka: [tr("Storage Pool")], target: "/storage/volumes", label: storage, note: tr("Disks are grouped into volumes, with their protection (RAID), in Storage Manager.") },
    { brand: "Synology", name: "Control Panel", aka: [tr("Control Panel")], target: "/shares", label: tr("Control Panel") },
    brandRow("QNAP"),
    { brand: "QNAP", name: "QTS", aka: ["QuTS hero"], target: "/", label: here },
    { brand: "QNAP", name: "Hybrid Backup Sync", aka: ["HBS", "HBS 3"], target: "/backup", label: backup },
    { brand: "QNAP", name: "myQNAPcloud", target: "/system/remote", label: remote },
    { brand: "QNAP", name: "Qfinder Pro", aka: ["Qfinder"], target: "/help", label: tr("Help"), note: tr("No tool to install: open http://NAME.local:7070 in a browser, or use the StrataOS app for computers.") },
    { brand: "QNAP", name: "Container Station", target: "/docker/containers", label: docker },
    { brand: "QNAP", name: "Virtualization Station", target: "/vms", label: vms },
    { brand: "QNAP", name: "QuMagie", target: "/photos", label: photos },
    { brand: "QNAP", name: "Qsync", target: "/files", label: files, note: sync },
    { brand: "QNAP", name: "App Center", target: "/apps", label: apps },
    { brand: "QNAP", name: "Storage & Snapshots", aka: ["Storage and Snapshots"], target: "/storage/volumes", label: storage, note: snapshots },
    { brand: "QNAP", name: "QVR Pro", aka: ["QVR"], target: "/surveillance", label: surveillance },
    { brand: "QNAP", name: "File Station", target: "/files", label: files },
    brandRow("UGREEN"),
    { brand: "UGREEN", name: "UGOS", aka: ["UGOS Pro"], target: "/", label: here },
    { brand: "UGREEN", name: "UGREENlink", aka: ["UGREEN link"], target: "/system/remote", label: remote },
    { brand: "UGREEN", name: "Photos", aka: ["UGREEN Photos"], target: "/photos", label: photos },
    { brand: "UGREEN", name: "Docker", target: "/docker/containers", label: docker },
    { brand: "UGREEN", name: "Sync & Backup", aka: ["Sync and Backup"], target: "/backup", label: backup },
    brandRow("TerraMaster"),
    { brand: "TerraMaster", name: "TOS", target: "/", label: here },
    { brand: "TerraMaster", name: "TNAS.online", aka: ["TNAS online"], target: "/system/remote", label: remote },
    { brand: "TerraMaster", name: "Duple Backup", target: "/backup", label: backup },
    { brand: "TerraMaster", name: "Centralized Backup", target: "/backup", label: backup, note: pcBackup },
    { brand: "TerraMaster", name: "TerraSync", target: "/files", label: files, note: sync },
    { brand: "TerraMaster", name: "Snapshot", target: "/storage/volumes", label: storage, note: snapshots },
    // Questions in plain words.
    { brand: "", name: tr("Recycle bin"), aka: [tr("deleted files"), tr("trash"), tr("recover a deleted file")], target: "/files", label: files, note: tr("Open the shared folder, then Recycle bin.") },
    { brand: "", name: tr("Replace a disk"), aka: [tr("broken disk"), tr("failed disk")], target: "/storage/disks", label: tr("Disks") },
    { brand: "", name: tr("Free space"), aka: [tr("disk full"), tr("what takes space")], target: "/storage/analyzer", label: tr("Space analyzer") },
    { brand: "", name: tr("Update the NAS"), aka: [tr("install updates")], target: "/system/updates", label: tr("Updates") },
    { brand: "", name: tr("Forgotten password"), aka: [tr("lost password"), tr("reset password")], target: "/help#section-21", label: tr("Help") },
  ];
}

/** The rows of one brand, for the Help table. */
export const namesOf = (brand: Brand, tr?: T) => otherNames(tr).filter((n) => n.brand === brand && n.name !== brand);
