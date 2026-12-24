import { lazy } from "react";
import { Boxes, CloudUpload, Copy, Database, HardDrive, HardDriveUpload, Layers, Network, PieChart, Server, TrendingUp, Usb } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef } from "../appTypes";

// Storage Manager suite. B4 (Storage) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.
// Side menu: Overview (home), the storage itself (volumes, drives, external
// disks), the space tools, then the expert layers under "Advanced" (hidden in
// simple mode).

const Overview = lazy(() => import("../../pages/storage/Overview"));
const Disks = lazy(() => import("../../pages/storage/Disks"));
const External = lazy(() => import("../../pages/storage/External"));
const Raid = lazy(() => import("../../pages/storage/Raid"));
const Volumes = lazy(() => import("../../pages/storage/Volumes"));
const Zfs = lazy(() => import("../../pages/storage/Zfs"));
const Lvm = lazy(() => import("../../pages/storage/Lvm"));
const Iscsi = lazy(() => import("../../pages/storage/Iscsi"));
const SpaceAnalyzer = lazy(() => import("../../pages/storage/SpaceAnalyzer"));
const Duplicates = lazy(() => import("../../pages/storage/Duplicates"));
const Trends = lazy(() => import("../../pages/storage/Trends"));
const Ceph = lazy(() => import("../../pages/storage/Ceph"));
const Tiering = lazy(() => import("../../pages/system/Tiering"));

const tools = tr("Space tools");
const advanced = tr("Advanced");

export const storageApps: AppDef[] = [
  {
    id: "storage", title: tr("Storage Manager"), icon: HardDrive, colors: ["#0ea5e9", "#2563eb"], admin: true, size: [1120, 760],
    home: page(Overview),
    sections: [
      { id: "volumes", label: tr("Volumes"), icon: <Database size={16} />, component: page(Volumes), path: "/storage/volumes" },
      { id: "disks", label: tr("Disks"), icon: <HardDrive size={16} />, component: page(Disks), path: "/storage/disks" },
      { id: "external", label: tr("External storage"), icon: <Usb size={16} />, component: page(External), path: "/storage/external" },
      { id: "analyzer", group: tools, label: tr("Space analyzer"), icon: <PieChart size={16} />, component: page(SpaceAnalyzer), path: "/storage/analyzer" },
      { id: "duplicates", group: tools, label: tr("Duplicates"), icon: <Copy size={16} />, component: page(Duplicates), path: "/storage/duplicates" },
      { id: "raid", group: advanced, label: "RAID", icon: <Layers size={16} />, component: page(Raid), path: "/storage/raid", level: "advanced" },
      { id: "zfs", group: advanced, label: "ZFS", icon: <Boxes size={16} />, component: page(Zfs), path: "/storage/zfs", level: "advanced" },
      { id: "lvm", group: advanced, label: "LVM", icon: <Server size={16} />, component: page(Lvm), path: "/storage/lvm", level: "advanced" },
      { id: "iscsi", group: advanced, label: tr("Block storage (iSCSI)"), icon: <HardDriveUpload size={16} />, component: page(Iscsi), path: "/storage/iscsi", level: "advanced" },
      { id: "ceph", group: advanced, label: tr("Cluster storage (Ceph)"), icon: <Network size={16} />, component: page(Ceph), path: "/storage/ceph", level: "advanced" },
      { id: "tiering", group: advanced, label: tr("Cloud tiering"), icon: <CloudUpload size={16} />, component: page(Tiering), path: "/storage/tiering", level: "advanced" },
      { id: "trends", group: advanced, label: tr("Trends"), icon: <TrendingUp size={16} />, component: page(Trends), path: "/storage/trends", level: "advanced" },
    ],
  },
];
