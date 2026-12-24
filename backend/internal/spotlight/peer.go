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
// the NAS itself: Samba's Spotlight server, never a local user or a
// container (whose loopback is its own). The client's side of a loopback
// connection is listed in /proc/net/tcp with its owner.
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
	uid, err := socketOwner(f, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
	return err == nil && uid == 0
}

// socketOwner finds the uid of the socket whose local address is local in a
// /proc/net/tcp table.
func socketOwner(r io.Reader, local netip.AddrPort) (int, error) {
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
		return strconv.Atoi(f[7])
	}
	if err := sc.Err(); err != nil {
		return -1, err
	}
	return -1, errors.New("socket not found")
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
