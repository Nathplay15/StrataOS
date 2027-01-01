# shellcheck shell=bash
# Sourced by vm/e2e-test.sh and vm/e2e-section.sh (uses their vm, FAILS).
# The NAS's side of a failed section, printed right after it so a failure
# on a CI runner can be understood from the log alone: the StrataOS
# daemon's log since the section began, the failed units, the errors of
# every service, then what the section adds in E2E_DIAG (a command run in
# the VM: the journal of its service, the logs of its container...).
# Its lines start with "    | ": CI leaves them out of the result lines and
# gives them their own annotation.
#   diag_begin <section file>   before a section
#   diag_end                    after it: prints only when a check failed
diag_begin() {
  E2E_DIAG="" E2E_DIAG_NAME=$(basename "$1") E2E_DIAG_FAILS=$FAILS
  # The VM's clock follows this machine's (kvm-clock); a few seconds early.
  E2E_DIAG_SINCE=$(($(date +%s) - 5))
}
diag_end() {
  [ "$FAILS" -gt "${E2E_DIAG_FAILS:-$FAILS}" ] || return 0
  local since="--since @$E2E_DIAG_SINCE"
  printf '  ---- NAS diagnostics after %s (%s failed) ----\n' "$E2E_DIAG_NAME" $((FAILS - E2E_DIAG_FAILS))
  vm "echo '-- StrataOS log:'; sudo journalctl --no-pager -o short-precise $since -u strata -n 60
echo '-- failed units:'; systemctl --failed --no-legend --plain 2>&1 | head -20
echo '-- errors of every service:'; sudo journalctl --no-pager -o short-precise $since -p err -n 40
${E2E_DIAG:+echo '-- section:'; $E2E_DIAG}" 2>&1 | cut -c1-300 | sed 's/^/    | /'
  E2E_DIAG_FAILS=$FAILS
}
