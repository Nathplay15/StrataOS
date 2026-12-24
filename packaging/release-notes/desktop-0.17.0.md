StrataOS desktop app 0.17.0: backup plans set by the NAS, whole-computer restore, locked files and search inside files; the app finds this update by itself.

- **Backup plans from the NAS**: when an administrator makes a backup plan (StrataOS 0.21, Backup → Computers), this computer follows it within minutes and its backup turns on by itself. A locked plan cannot be paused or turned off here.
- **More backup settings** (More settings): the hours when backups may run, how many versions of each file to keep, and files to leave out.
- **Files in use and cloud files**: files open in another program (Outlook, databases) are named and tried again at the next backup; OneDrive and iCloud files that are only in the cloud are left out instead of being downloaded; a file changed while it was sent is sent again.
- **Restore a whole computer, at a date, or onto a new computer**: everything at once, the files as they were on a chosen date, or the backup of your old computer onto this one (Documents to Documents, Desktop to Desktop). Nothing is overwritten without asking.
- **Locked files**: a file locked by someone else on the NAS becomes read-only on this computer, and writable again once unlocked. A change made anyway waits, listed as not synchronized, and is sent after the unlock. To lock a file yourself, use Files in the web interface.
- **Search inside files**: the Files search also finds words inside the files ("Found inside files"), with the words highlighted.
- **Tray icon**: its tooltip and menu also show the NAS's free space, the state of its RAID and its last backup.

Works with StrataOS 0.18.x, 0.19.x and 0.20.x; backup plans, the new ways to restore, locked files and the details on the tray icon need StrataOS 0.21.
