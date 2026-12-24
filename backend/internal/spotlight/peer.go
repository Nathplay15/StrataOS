package spotlight

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// ProcNetTCP is the kernel's table of IPv4 TCP sockets (overridable for tests).
var ProcNetTCP = "/proc/net/tcp"

// RootOnly accepts a connection only from a socket of the root account on
// the NAS itself, or from Samba's Spotlight server (rpcd_mdssvc, started by
// root: it queries with the effective uid of the connected account, so its
// socket belongs to that account), never a local user or a container
// (whose loopback is its own). The client's side of a loopback connection
// is listed in /proc/net/tcp with its owner and inode.
func RootOnly(remote string) bool {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil || !ap.Addr().Unmap().IsLoopback() {
		return false
	}
	f, err := os.Open(ProcNetTCP)
	if err != nil {
		return false
	}
	defer f.Close()
	uid, inode, err := socketEntry(f, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
	if err != nil {
		return false
	}
	return uid == 0 || sambaSocket(inode)
}

// ProcDir and MdssvcExe are where processes and Samba's Spotlight server
// are (overridable for tests).
var (
	ProcDir   = "/proc"
	MdssvcExe = "/usr/libexec/samba/rpcd_mdssvc"
)

// sambaSocket tells whether the socket inode belongs to Samba's Spotlight
// server run by root: its executable, and a real and saved uid of root
// (only root can switch its effective uid to another account and back; an
// account running its own copy has its own uid there).
func sambaSocket(inode string) bool {
	if inode == "" || inode == "0" {
		return false
	}
	want := "socket:[" + inode + "]"
	procs, err := os.ReadDir(ProcDir)
	if err != nil {
		return false
	}
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil {
			continue
		}
		dir := ProcDir + "/" + p.Name()
		if exe, err := os.Readlink(dir + "/exe"); err != nil || exe != MdssvcExe {
			continue
		}
		if !rootStarted(dir + "/status") {
			continue
		}
		fds, err := os.ReadDir(dir + "/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if l, err := os.Readlink(dir + "/fd/" + fd.Name()); err == nil && l == want {
				return true
			}
		}
	}
	return false
}

// rootStarted reads the Uid line of /proc/<pid>/status: real, effective,
// saved, filesystem; the real and saved ones must be root.
func rootStarted(status string) bool {
	b, err := os.ReadFile(status)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 4 && f[0] == "Uid:" {
			return f[1] == "0" && f[3] == "0"
		}
	}
	return false
}

// socketOwner finds the uid of the socket whose local address is local in a
// /proc/net/tcp table.
func socketOwner(r io.Reader, local netip.AddrPort) (int, error) {
	uid, _, err := socketEntry(r, local)
	return uid, err
}

// socketEntry finds the uid and inode of the socket whose local address is
// local in a /proc/net/tcp table.
func socketEntry(r io.Reader, local netip.AddrPort) (int, string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue // header
		}
		f := strings.Fields(sc.Text())
		if len(f) < 8 {
			continue
		}
		ap, err := parseHexAddr(f[1])
		if err != nil || ap != local {
			continue
		}
		uid, err := strconv.Atoi(f[7])
		inode := ""
		if len(f) > 9 {
			inode = f[9]
		}
		return uid, inode, err
	}
	if err := sc.Err(); err != nil {
		return -1, "", err
	}
	return -1, "", errors.New("socket not found")
}

// parseHexAddr reads "0100007F:1F90" (IPv4 in host byte order, little
// endian on the architectures StrataOS runs on, and the port in hex).
func parseHexAddr(s string) (netip.AddrPort, error) {
	a, p, ok := strings.Cut(s, ":")
	if !ok || len(a) != 8 {
		return netip.AddrPort{}, fmt.Errorf("bad address %q", s)
	}
	b, err := hex.DecodeString(a)
	if err != nil {
		return netip.AddrPort{}, err
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.AddrPort{}, err
	}
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}), uint16(port)), nil
}
