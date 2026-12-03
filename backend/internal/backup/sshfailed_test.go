package backup

import (
	"strings"
	"testing"

	"strataos/internal/i18n"
	"strataos/internal/plainerr"
	"strataos/internal/store"
	"strataos/internal/sys"
)

func TestSSHFailed(t *testing.T) {
	task := &store.BackupTask{Host: "192.0.2.10", User: "backup"}
	const key = "SSH connection failed (is the StrataOS public key in ~/.ssh/authorized_keys of %s?)"
	timeout := &sys.CmdError{Cmd: "ssh", Code: 255, Stderr: "ssh: connect to host 192.0.2.10 port 22: Connection timed out"}
	err := sshFailed(task, timeout, key)
	msg := err.Error()
	if !strings.Contains(msg, "does not answer on port 22") || strings.Contains(msg, "authorized_keys") || strings.Contains(msg, "ssh: ssh:") {
		t.Errorf("unreachable host: %q", msg)
	}
	pe := plainerr.Of(err)
	if pe == nil || pe.Code != "timeout" || strings.Contains(pe.Detail, "ssh: ssh:") || !strings.Contains(pe.Detail, "Connection timed out") {
		t.Errorf("detail: %+v", pe)
	}
	if fr := i18n.T("fr", msg); fr == msg || !strings.Contains(fr, "192.0.2.10") {
		t.Errorf("not translated: %q", fr)
	}
	denied := &sys.CmdError{Cmd: "ssh", Code: 255, Stderr: "backup@192.0.2.10: Permission denied (publickey)."}
	if m := sshFailed(task, denied, key).Error(); !strings.Contains(m, "authorized_keys of backup") {
		t.Errorf("refused key: %q", m)
	}
	task.SSHPassword = "x"
	if m := sshFailed(task, denied, key).Error(); !strings.Contains(m, "password") {
		t.Errorf("refused password: %q", m)
	}
	other := &sys.CmdError{Cmd: "ssh", Code: 1, Stderr: "zfs: dataset does not exist"}
	if m := sshFailed(task, other, key).Error(); !strings.HasPrefix(m, "SSH connection failed (is the StrataOS public key in ~/.ssh/authorized_keys of backup?): ") {
		t.Errorf("other failure: %q", m)
	}
	for _, m := range []string{
		"The SSH server 192.0.2.10 refuses connections on port 22: check the port and that SSH runs on that server.",
		"The SSH server 192.0.2.10 cannot be reached: check the address and the network.",
		"The name nas.invalid is unknown: check the address of the SSH server.",
		"The SSH server 192.0.2.10 refused the sign-in of backup: check the user name and the password.",
		"The SSH server 192.0.2.10 refused the StrataOS key: add the StrataOS public key to ~/.ssh/authorized_keys of backup on that server.",
	} {
		if i18n.T("fr", m) == m {
			t.Errorf("not translated: %q", m)
		}
	}
}
