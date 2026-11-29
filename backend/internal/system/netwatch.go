package system

import (
	"log/slog"
	"sync"

	"golang.org/x/sys/unix"
)

// NetChanges returns a channel that receives (without blocking the sender,
// so several changes may come as one) when a network interface appears,
// goes, changes state, or gets or loses an address: rtnetlink events of the
// kernel, instead of polling /sys/class/net. ok is false when the netlink
// socket could not be opened; the caller then polls.
func NetChanges() (ch <-chan struct{}, ok bool) {
	netWatch.Do(startNetWatch)
	if netWatch.err != nil {
		return nil, false
	}
	c := make(chan struct{}, 1)
	netWatch.mu.Lock()
	netWatch.subs = append(netWatch.subs, c)
	netWatch.mu.Unlock()
	return c, true
}

var netWatch struct {
	sync.Once
	mu   sync.Mutex
	subs []chan struct{}
	err  error
}

func startNetWatch() {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err == nil {
		err = unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK,
			Groups: unix.RTMGRP_LINK | unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR})
		if err != nil {
			unix.Close(fd)
		}
	}
	if err != nil {
		netWatch.err = err
		slog.Warn("network change events unavailable, polling instead", "err", err)
		return
	}
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, _, err := unix.Recvfrom(fd, buf, 0)
			if err == unix.EINTR || err == unix.ENOBUFS {
				// ENOBUFS: events were lost, which is a change too.
			} else if err != nil {
				slog.Warn("network change events stopped", "err", err)
				return
			} else if n <= 0 {
				continue
			}
			netWatch.mu.Lock()
			for _, c := range netWatch.subs {
				select {
				case c <- struct{}{}:
				default:
				}
			}
			netWatch.mu.Unlock()
		}
	}()
}
