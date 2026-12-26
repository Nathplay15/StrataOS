# smartctl JSON samples of SAS/SCSI disks

Used by `selftest_scsi_test.go`. Trimmed to the keys the parser reads (serial
numbers and machine details removed); the self-test entries are as published.

Real disks, from `smartctl --json` output posted in public issues:

- `smartctl-scsi-seagate-st20000nm002d-passed.json`: SEAGATE ST20000NM002D (SAS),
  smartctl 7.4, 20 entries, newest a passed short test.
  https://github.com/AnalogJ/scrutiny/issues/698
- `smartctl-scsi-seagate-st20000nm002d-aborted-before.json`: same model, smartctl 7.4,
  newest entry passed, the one before "Aborted (device reset ?)".
  https://github.com/AnalogJ/scrutiny/issues/717
- `smartctl-scsi-ibm-s7aq3p0-failed.json`: IBM-SSG S7AQ3P0 (SAS SSD), smartctl 7.3,
  newest entry "Failed in segment" (medium error).
  https://github.com/prometheus-community/smartctl_exporter/issues/265

Derived (`-derived`), written the way smartmontools 7.3 to 7.5 write them
(`smartmontools/scsiprint.cpp`: `scsiPrintSelfTest` for the `scsi_self_test_<n>`
entries, `self_test_in_progress` and result 15 for a running test; the `-n`
power check of `scsiPrintMain` for the "Device is in ... mode" messages; exit
status bit 2 when the self-test log page is not supported):

- `smartctl-scsi-running-derived.json`: the passed sample with a short test running.
- `smartctl-scsi-nolog-derived.json`: a disk without the self-test log (QEMU scsi-hd).
- `smartctl-scsi-standby-derived.json`, `smartctl-scsi-lowpower-derived.json`:
  `-n standby` stopping on a sleeping disk.
