StrataOS desktop app 0.15.1: safer sync folders and downloads, and published apps over HTTPS with a StrataOS 0.18.4 NAS; the app finds this update by itself.

- **Sync roots refuse symlinks**: a sync folder, its parents or the config folder being a symlink is now refused instead of silently syncing through it.
- **Downloads and saves**: the save dialog is bound to the action that opened it, and downloading a file to this computer goes through the system shell instead of an arbitrary path.
- **Apps**: apps published by the NAS (reverse proxy or Cloudflare Tunnel, StrataOS 0.18.4) open at their HTTPS address; cross-origin framing of the NAS interface is blocked by full origin.
- **Pairing**: the full fingerprint and account are shown when pairing a NAS.
