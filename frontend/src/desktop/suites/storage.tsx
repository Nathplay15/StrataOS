import { lazy } from "react";
import { Boxes, Database, HardDrive, Layers, Network, Server, HardDriveUpload, PieChart, TrendingUp, Copy } from "lucide-react";
import { tr } from "../../lib/i18n";
import { page, type AppDef } from "../appTypes";

// Storage Manager suite. B4 (Storage) owns this file.
// Listed on the desktop in the order of DEFAULT_ORDER (desktop/apps.tsx); a new app
// added here and not listed there comes after the others.

const Disks = lazy(() => import("../../pages/storage/Disks"));
const Raid = lazy(() => import("../../pages/storage/Raid"));
const Volumes = lazy(() => import("../../pages/storage/Volumes"));
const Zfs = lazy(() => import("../../pages/storage/Zfs"));
const Lvm = lazy(() => import("../../pages/storage/Lvm"));
const Iscsi = lazy(() => import("../../pages/storage/Iscsi"));
const SpaceAnalyzer = lazy(() => import("../../pages/storage/SpaceAnalyzer"));
const Duplicates = lazy(() => import("../../pages/storage/Duplicates"));
const Trends = lazy(() => import("../../pages/storage/Trends"));
const Ceph = lazy(() => import("../../pages/storage/Ceph"));

export const storageApps: AppDef[] = [
  {
    id: "storage", title: tr("Storage Manager"), icon: HardDrive, colors: ["#0ea5e9", "#2563eb"], admin: true, size: [1120, 760],
    sections: [
      { id: "volumes", label: tr("Volumes"), icon: <Database size={16} />, component: page(Volumes), path: "/storage/volumes" },
      { id: "raid", label: "RAID", icon: <Layers size={16} />, component: page(Raid), path: "/storage/raid", level: "advanced" },
      { id: "zfs", label: "ZFS", icon: <Boxes size={16} />, component: page(Zfs), path: "/storage/zfs", level: "advanced" },
      { id: "lvm", label: "LVM", icon: <Server size={16} />, component: page(Lvm), path: "/storage/lvm", level: "advanced" },
      { id: "iscsi", label: "iSCSI", icon: <HardDriveUpload size={16} />, component: page(Iscsi), path: "/storage/iscsi", level: "advanced" },
      { id: "ceph", label: "Ceph", icon: <Network size={16} />, component: page(Ceph), path: "/storage/ceph", level: "advanced" },
      { id: "disks", label: tr("Disks"), icon: <HardDrive size={16} />, component: page(Disks), path: "/storage/disks" },
      { id: "analyzer", label: tr("Space analyzer"), icon: <PieChart size={16} />, component: page(SpaceAnalyzer), path: "/storage/analyzer" },
      { id: "duplicates", label: tr("Duplicates"), icon: <Copy size={16} />, component: page(Duplicates), path: "/storage/duplicates" },
      { id: "trends", label: tr("Trends"), icon: <TrendingUp size={16} />, component: page(Trends), path: "/storage/trends", level: "advanced" },
    ],
  },
];
