# Upgrading StrataOS

This page explains what happens when StrataOS updates itself, what is kept,
and how to go back if a new version does not suit you.

## In short

- Go to **Updates → Update StrataOS** (or let **automatic updates** do it at
  night). There is nothing else to do: no command, no manual step.
- Your files, accounts, shared folders, tasks, apps and settings are kept.
- If the new version does not start properly, the NAS goes back to the
  previous version by itself.

## Which versions can update directly

| Installed version | Update to the current version |
|---|---|
| 0.20 or later | Directly, in one step. Tested for every release (see below). |
| 0.5 to 0.19 | Directly, in one step. Not tested any more: save a configuration backup first (Settings → Configuration backup). |
| 0.4 or earlier | Install the 0.5 package once by hand (`sudo apt install ./strataos_0.5.0_<arch>.deb`), then update from the interface. |

You never need to install the versions in between: the new version brings
the settings of any older version up to date by itself, in one go.

## What is kept

Everything you set up:

- **Data**: volumes, shared folders and every file in them (names, dates,
  permissions and contents are not touched).
- **Accounts**: administrators and users, their passwords, groups and rights.
  People who were signed in stay signed in.
- **Tasks**: backup tasks and their history, snapshot and other scheduled
  tasks.
- **Apps**: apps from the App Center and your own apps keep running; their
  data stays where it was.
- **Settings**: every setting of the Control Panel, notifications, security
  protections, update choices, the interface level.

A new version may add features. They start turned off or with safe defaults
on an updated NAS, so nothing changes for you until you choose to use them.

## How the update keeps you safe

1. **Restore point.** Just before the update, a restore point of the system
   is taken: a snapshot of the system disk when it allows one (Btrfs or LVM,
   as with the StrataOS installer), otherwise a copy of the programs about to
   change.
2. **Self-check.** After the update, the new version checks that it answers
   and that its services run. If it has not confirmed this within 10 minutes
   (it did not start, the machine restarted in the middle…), the NAS installs
   the previous version again by itself and tells you.
3. **Settings migrated once, with a copy** (since 0.27). When a new version changes the
   way settings are stored, it converts them at its first start and keeps a
   copy of the settings as they were (`/var/lib/strata/state.json.schema<N>`),
   so the previous version can still start if you go back.
4. **Never read settings from the future** (since 0.27). StrataOS never
   rewrites settings saved by a newer version in a format it does not know.
   It starts from the copy described above, or, if there is none, refuses to
   start and says why in the system log, without changing anything:
   installing the newer version again is then enough.

## Going back to the previous version

- **Automatically**: see "Self-check" above. Nothing to do.
- **With a restore point**: in Updates, choose the restore point taken
  before the update (its name starts with `before-update`) and press
  **Restore**. The system and its programs go back to that moment after a
  restart. Your data and your StrataOS settings are not rolled back.
- **By hand** (any NAS, for an administrator at ease with the command line):
  `sudo apt install --allow-downgrades strataos=<previous version>`.

When you go back, settings you changed with the newer version are kept as
long as the older version understands them. Settings of features that only
the newer version has are not kept by the older one; set them again after
updating once more. If the newer version had changed the way settings are
stored, the older version starts from the copy taken at the update: changes
made in between are no longer in use (they are kept aside in
`state.json.schema<N>`). Check your accounts then: a user or an access key
deleted since the update is back.

## The promise from 1.0 on

From StrataOS 1.0, within the 1.x versions:

- Settings and stored data are always migrated forward **automatically**.
  Updating from any 1.x to any later 1.x **never needs a manual step**, and
  never needs the versions in between.
- Nothing you set up is removed or reset by an update.
- Every release is tested, before it is published, by updating a NAS with
  real data from the release before it.

A major version (2.0) may need more, and would say so clearly before you
update.

## For developers

- The settings file `/var/lib/strata/state.json` carries a format number
  (`schema`). `backend/internal/store/store.go` holds the current number and
  an ordered list of migration steps, one per format. A change that the
  previous version cannot read as it is (a field renamed, moved, split or
  given another meaning) adds a step and raises the number; a new field
  whose empty value means "as before" does not need one. Steps are never
  removed or reordered.
- `vm/upgrade-test.sh` installs an older release in a VM (`OLD_VER=0.24.5`,
  `OLD_VER=latest`, or `OLD_REF=<git ref>` to build it), creates volumes,
  users, shares with files, a snapshot task, a backup, an app in a container
  and changed settings, updates through the old version's own update button
  (from an APT repository built in the VM), then checks that everything is
  kept and works, after a reboot, after going back to the old version and
  after updating again. CI runs it from the latest release every night and
  for every release tag.
- `make upgrade-matrix` (`vm/upgrade-matrix.sh`) runs it from several
  releases, oldest first (0.20.1, 0.24.5, 0.25.2 and the latest), about
  20 minutes each.
