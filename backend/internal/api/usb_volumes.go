package api

import (
	"slices"
	"sync"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
)

// USB disks mounted as volumes (a backup disk imported by "To a USB disk")
// are kept apart from the data volumes: the space of the NAS, the place of
// a new shared folder and the root of Files in simple mode leave them out.

// usbBlock is what lsblk says of the USB disks: their partitions' UUIDs
// and paths. Cached a few seconds (lsblk per request is slow).
type usbBlock struct {
	uuids, paths map[string]bool
}

var usbCache struct {
	sync.Mutex
	at time.Time
	b  usbBlock
}

func usbBlockDevices() usbBlock {
	usbCache.Lock()
	defer usbCache.Unlock()
	if time.Since(usbCache.at) < 10*time.Second && usbCache.b.uuids != nil {
		return usbCache.b
	}
	b := usbBlock{uuids: map[string]bool{}, paths: map[string]bool{}}
	if block, err := storage.ListBlock(); err == nil {
		b = usbOf(block)
	}
	usbCache.at, usbCache.b = time.Now(), b
	return b
}

// usbOf collects the UUIDs and paths of the USB disks and their partitions.
func usbOf(block []storage.BlockDevice) usbBlock {
	b := usbBlock{uuids: map[string]bool{}, paths: map[string]bool{}}
	var visit func(d storage.BlockDevice)
	visit = func(d storage.BlockDevice) {
		if d.UUID != "" {
			b.uuids[d.UUID] = true
		}
		b.paths[d.Path] = true
		for _, c := range d.Children {
			visit(c)
		}
	}
	for _, d := range block {
		if d.Transport == "usb" {
			visit(d)
		}
	}
	return b
}

// isUSB says whether a volume lives on a USB disk.
func (b usbBlock) isUSB(v store.Volume) bool {
	if v.USB {
		return true
	}
	if v.UUID != "" && b.uuids[v.UUID] {
		return true
	}
	return len(v.Devices) > 0 && !slices.ContainsFunc(v.Devices, func(d string) bool { return !b.paths[d] })
}

// rememberUSB marks the volumes seen on a USB disk (store.Volume.USB): an
// unplugged backup disk is then not taken for a data volume gone.
func (s *Server) rememberUSB(ids []string) {
	if len(ids) == 0 {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		for _, v := range st.Volumes {
			if slices.Contains(ids, v.ID) {
				v.USB = true
			}
		}
		return nil
	})
}

// blockOrNil: the block devices now (lsblk, not cached: a disk just plugged).
func blockOrNil() []storage.BlockDevice {
	b, _ := storage.ListBlock()
	return b
}
