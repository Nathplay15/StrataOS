package storage

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Where a disk is plugged in, read from /dev/disk/by-path: the SATA port,
// the NVMe slot, the SAS phy or USB. It helps to find the disk to pull when
// the NAS has no bay numbers (the serial number on the label is the sure way).

var (
	ataPortRe = regexp.MustCompile(`-ata-(\d+)(?:\.\d+)?$`)
	sasPortRe = regexp.MustCompile(`-sas-(?:exp[^-]*-)?phy(\d+)-lun-\d+$`)
	nvmePort  = regexp.MustCompile(`-nvme-(\d+)$`)
)

// PortOf reads a /dev/disk/by-path name: "sata:3", "sas:2", "nvme:1",
// "usb", or "" when it says nothing a person can use (virtual disks).
func PortOf(name string) string {
	if strings.Contains(name, "-part") {
		return ""
	}
	if m := ataPortRe.FindStringSubmatch(name); m != nil {
		return "sata:" + m[1]
	}
	if m := sasPortRe.FindStringSubmatch(name); m != nil {
		return "sas:" + m[1]
	}
	if m := nvmePort.FindStringSubmatch(name); m != nil {
		return "nvme:" + m[1]
	}
	if strings.Contains(name, "-usb-") {
		return "usb"
	}
	return ""
}

// DiskPorts maps the disks (/dev/sdX, /dev/nvmeXnY) to their port.
func DiskPorts() map[string]string {
	out := map[string]string{}
	links, _ := filepath.Glob("/dev/disk/by-path/*")
	for _, l := range links {
		p := PortOf(filepath.Base(l))
		if p == "" {
			continue
		}
		if dev, err := os.Readlink(l); err == nil {
			out[filepath.Join("/dev", filepath.Base(dev))] = p
		}
	}
	return out
}
