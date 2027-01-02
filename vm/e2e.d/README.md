Sections of the end-to-end test, sourced by `vm/e2e-test.sh` in name order
after its setup (setup wizard, storage, users and shares, file manager
security, injection and limits). They use the helpers of e2e-test.sh
(`section`, `check`, `c`, `u`, `py`, `vm`, `job`) and the state of the setup:
volumes `main` (ext4 on RAID 5) and `fast` (Btrfs RAID 1), user `alice`
(group `famille`), share `Photos`.

- `001-` to `027-`: the main sections (full suite only). `001-docker-apps`
  (Uptime Kuma) and `002-zfs` (pool `tank`, share `Media`) build state most
  of the others use: every shard runs them.
- `10-` to `99u-`: feature sections. Several are in the smoke subset
  (`SMOKE_SECTIONS` in e2e-test.sh).
- `z1-restore-points`, `z2-reboot`, `z3-missing-disks`: last, they restart
  the NAS (full suite only).

Clean up what you create. A section that needs the state of another one
(besides the setup, `001-` and `002-`) says so in `vm/e2e-shards.txt`
(`with:<file>`), so the sharded CI run keeps both in the same shard, in this
order. Give a new section its duration there too (the `(time)` line the test
prints after it); without one it counts as 60 s.

When a check of a section fails, `vm/e2e-diag.sh` prints the NAS's side
right after it (lines starting with `    | `, also a "NAS diagnostics"
annotation in CI): the StrataOS daemon's journal since the section began,
the failed units and the errors of every service. A section whose feature
has its own service or container adds a command run in the VM for it:
`E2E_DIAG="sudo journalctl -u jellyfin --no-pager -n 40"` at its top.

Wait for the real condition (a job's end, a service answering, a file
present) in a bounded loop rather than sleeping a fixed time: the CI
runners are shared and much slower at times than a workstation.
