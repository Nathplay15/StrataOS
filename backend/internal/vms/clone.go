package vms

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// cloneOpts describes how a domain definition is rewritten for a copy.
type cloneOpts struct {
	Name    string
	OldDir  string            // folder of the source VM
	NewDir  string            // folder of the copy
	Disks   map[string]string // source disk path -> copy (qcow2)
	NVRAM   string            // NVRAM file of the copy ("" = let libvirt create one)
	Seed    string            // cloud-init seed of the copy ("" = eject seeds of the source)
	MAC     func() string
	KeepUSB bool // keep USB passthrough (VM restored from a backup)
	// KeepIdentity keeps UUID and MAC addresses (a VM restored in place of the original).
	KeepIdentity bool
}

// refuseHostCode rejects the parts of a domain definition that name code
// or confinement on the host, before anything is rewritten. A cloned or
// restored definition is not trusted (backup, import): an emulator or a
// firmware loader pointing at a file in a share would run that file as
// qemu/firmware on the NAS, a direct kernel reads a host file, and a
// seclabel of type none/static switches off or fixes the confinement
// label. The standard values of a real dumpxml (qemu-system-* of the
// distribution, OVMF/AAVMF loader, dynamic seclabel) pass unchanged; this
// is not the full element whitelist, only the host-code refusals.
func refuseHostCode(root *node) error {
	if osn := root.child("os"); osn != nil {
		for _, name := range []string{"kernel", "initrd", "dtb"} {
			if osn.child(name) != nil {
				return fmt.Errorf("direct kernel boot (<%s>) is not cloned or restored: boot from the disk instead", name)
			}
		}
		if loader := osn.child("loader"); loader != nil {
			p := filepath.Clean(strings.TrimSpace(loader.text()))
			ok := false
			for _, dir := range []string{"/usr/share/OVMF/", "/usr/share/AAVMF/", "/usr/share/edk2/", "/usr/share/qemu/"} {
				if strings.HasPrefix(p, dir) {
					ok = true
				}
			}
			if !ok {
				return fmt.Errorf("firmware loader %q is not a distribution firmware, refusing the copy", p)
			}
			if ro := loader.attr("readonly"); ro != "" && ro != "yes" {
				return fmt.Errorf("firmware loader %q is writable, refusing the copy", p)
			}
		}
	}
	if devs := root.child("devices"); devs != nil {
		if emu := devs.child("emulator"); emu != nil {
			p := filepath.Clean(strings.TrimSpace(emu.text()))
			base := filepath.Base(p)
			if !(filepath.Dir(p) == "/usr/bin" && strings.HasPrefix(base, "qemu-system-")) &&
				p != "/usr/libexec/qemu-kvm" && p != "/usr/bin/qemu-kvm" {
				return fmt.Errorf("emulator %q is not the distribution qemu, refusing the copy", p)
			}
		}
	}
	var bad error
	root.walk(func(n *node) {
		if bad != nil || n.name != "seclabel" {
			return
		}
		switch n.attr("type") {
		case "dynamic", "":
			if n.attr("relabel") == "no" {
				bad = fmt.Errorf("seclabel with relabel=no fixes the confinement label, refusing the copy")
			}
		default: // none, static, anything else
			bad = fmt.Errorf("seclabel type %q disables or fixes confinement, refusing the copy", n.attr("type"))
		}
	})
	return bad
}

// rewriteClone turns the inactive XML of a VM into the definition of a copy:
// new name, no UUID (libvirt generates one, hence a new TPM state too), new
// MAC addresses, copied disks (flattened qcow2, without the backing chain of
// external snapshots), own NVRAM, no PCI passthrough and no template flag.
func rewriteClone(doc string, o cloneOpts) (string, error) {
	root, err := parseXML(doc)
	if err != nil {
		return "", err
	}
	if root.name != "domain" {
		return "", fmt.Errorf("not a libvirt domain")
	}
	if err := refuseHostCode(root); err != nil {
		return "", err
	}
	root.delAttr("id")
	oldName := root.ensure("name").text()
	root.ensure("name").setText(o.Name)
	if !o.KeepIdentity {
		root.remove(func(c *node) bool { return c.name == "uuid" })
	}
	if md := root.child("metadata"); md != nil {
		md.remove(func(c *node) bool {
			return strings.HasSuffix(c.name, ":vm") && c.attr("xmlns:"+strings.TrimSuffix(c.name, ":vm")) == StrataNS
		})
	}
	if osn := root.child("os"); osn != nil {
		if nv := osn.child("nvram"); nv != nil {
			if o.NVRAM != "" {
				nv.setText(o.NVRAM)
			} else {
				osn.remove(func(c *node) bool { return c == nv })
			}
		}
	}
	// qemu:commandline lives at domain level in real dumpxml output.
	root.remove(func(c *node) bool { return c.isQEMU() || (c.ns != "" && c.name != "metadata") })
	devs := root.child("devices")
	if devs == nil {
		return "", fmt.Errorf("domain without devices")
	}
	drop := map[*node]bool{}
	for _, d := range devs.children("disk") {
		src := d.child("source")
		file := ""
		if src != nil {
			file = src.attr("file")
		}
		rbd := ""
		if src != nil && d.attr("type") == "network" && src.attr("protocol") == "rbd" {
			rbd = RBDPrefix + src.attr("name")
		}
		// Whitelist: only a copied file disk, a restored Ceph disk turned
		// into a file, and a cdrom (seed replaced, anything else ejected).
		// Every other shape — block, dir, volume, nvme, network, host file
		// cdrom, floppy, lun… — is dropped, not enumerated.
		switch {
		case d.attr("device") == "disk" && rbd != "" && o.Disks[rbd] != "":
			// A disk on Ceph restored from an image backup: a qcow2 file now.
			src.attrs = nil
			src.kids = nil
			src.setAttr("file", o.Disks[rbd])
			d.setAttr("type", "file")
			d.remove(func(c *node) bool { return c.name == "auth" || c.name == "backingStore" })
			if drv := d.child("driver"); drv != nil {
				drv.setAttr("type", "qcow2")
			}
		case d.attr("device") == "disk" && d.attr("type") == "file" && file != "" &&
			src.attr("dev") == "" && src.attr("dir") == "" && src.attr("name") == "" && src.attr("pool") == "" && src.attr("volume") == "":
			n, ok := o.Disks[file]
			if !ok {
				return "", fmt.Errorf("disk %s was not copied", file)
			}
			src.attrs = nil
			src.kids = nil
			src.setAttr("file", n)
			if drv := d.child("driver"); drv != nil {
				drv.setAttr("type", "qcow2")
			}
			d.remove(func(c *node) bool { return c.name == "backingStore" || c.name == "auth" })
		case d.attr("device") == "cdrom":
			if file != "" && o.OldDir != "" && strings.HasPrefix(file, o.OldDir+"/") {
				if o.Seed == "" {
					d.setAttr("type", "file")
					d.remove(func(c *node) bool { return c.name == "source" || c.name == "backingStore" || c.name == "auth" })
				} else {
					// The cloud-init seed of the source: the copy gets its own
					// (new instance id, so cloud-init renames it and
					// regenerates its SSH host keys).
					d.setAttr("type", "file")
					src.attrs = nil
					src.kids = nil
					src.setAttr("file", o.Seed)
				}
			} else if d.attr("type") == "file" && strings.HasPrefix(file, "/srv/strata/") {
				// An ISO from the volumes (the ISO library): kept read-only.
				src.attrs = nil
				src.kids = nil
				src.setAttr("file", file)
				d.remove(func(c *node) bool { return c.name == "backingStore" || c.name == "auth" })
			} else {
				// Any other cdrom source (host ISO, /dev/sr0…): ejected.
				d.setAttr("type", "file")
				d.remove(func(c *node) bool { return c.name == "source" || c.name == "backingStore" || c.name == "auth" })
			}
		default:
			drop[d] = true
		}
	}
	for _, n := range devs.children("interface") {
		switch n.attr("type") {
		case "network", "bridge", "user":
		default:
			// hostdev (PCI passthrough by interface), direct, ethernet,
			// vhostuser, vdpa, socket types…: not a StrataOS network.
			drop[n] = true
			continue
		}
		if !o.KeepIdentity || n.child("mac") == nil {
			n.ensure("mac").setAttr("address", o.MAC())
		}
		n.remove(func(c *node) bool { return c.name == "target" || c.name == "alias" })
	}
	// An imported, restored or cloned definition is not trusted: host block
	// devices, non-Ceph network disks, virtiofs mounts, arbitrary qemu
	// command lines and PCI/SCSI/block host devices are dropped (a StrataOS
	// VM uses file disks inside the volumes, and USB hostdevs only).
	devs.remove(func(c *node) bool {
		if drop[c] {
			return true
		}
		switch {
		case c.name == "filesystem", c.name == "redirdev", c.name == "smartcard",
			c.name == "shmem", c.name == "lease":
			return true
		case c.ns != "" || c.isQEMU():
			return true
		case c.name == "hostdev":
			return c.attr("type") != "usb" || !o.KeepUSB
		case c.name == "input":
			// evdev/passthrough read a host input device.
			switch c.attr("type") {
			case "tablet", "mouse", "keyboard":
				return false
			}
			return true
		case c.name == "rng":
			b := c.child("backend")
			if b == nil || b.attr("type") != "random" {
				return true
			}
			dev := strings.TrimSpace(b.text())
			return dev != "/dev/urandom" && dev != "/dev/random" && dev != ""
		case c.name == "tpm":
			b := c.child("backend")
			return b != nil && b.attr("type") == "passthrough"
		case c.name == "serial", c.name == "parallel", c.name == "console":
			// Only a pty/null/vc console: a dev/file/pipe/udp source is a
			// host path or socket handed to the guest.
			switch c.attr("type") {
			case "pty", "null", "vc", "stdio", "":
				c.remove(func(k *node) bool { return k.name == "source" })
				return false
			}
			return true
		case c.name == "channel":
			// Guest-agent channel only, without a host socket path.
			if tgt := c.child("target"); tgt != nil && tgt.attr("name") != "" &&
				tgt.attr("name") != "org.qemu.guest_agent.0" {
				return true
			}
			if s := c.child("source"); s != nil {
				s.delAttr("path")
			}
			return false
		}
		return false
	})
	// The copy gets its own console socket: the source's graphics (its
	// socket, a legacy TCP port, SPICE…) never carry over.
	sanitizeVNCGraphics(devs, o.Name)
	// Runtime paths (guest agent socket) and files of the source folder (console log).
	root.walk(func(n *node) {
		if n.name == "channel" {
			if s := n.child("source"); s != nil {
				s.delAttr("path")
			}
		}
		if n.name == "log" && oldName != "" && n.attr("file") == consoleLogPath(oldName) {
			n.setAttr("file", consoleLogPath(o.Name))
		}
		for _, a := range n.attrs {
			if o.OldDir != "" && strings.HasPrefix(a.Value, o.OldDir+"/") && o.NewDir != "" {
				n.setAttr(rawName(a.Name), o.NewDir+strings.TrimPrefix(a.Value, o.OldDir))
			}
		}
	})
	return root.String(), nil
}

// nvramPath is where libvirt keeps the UEFI variables of a VM.
func nvramPath(name string) string {
	return filepath.Join("/var/lib/libvirt/qemu/nvram", name+"_VARS.fd")
}

// nvramOf returns the NVRAM file declared in a domain definition.
func nvramOf(doc string) string {
	root, err := parseXML(doc)
	if err != nil {
		return ""
	}
	for _, n := range root.path("os/nvram") {
		return n.text()
	}
	return ""
}

// CloneReq asks for a full copy of a stopped VM (or a template).
type CloneReq struct {
	Name    string `json:"name"`
	Storage string `json:"storage"` // folder that will hold the copy ("" = next to the source)
	Start   bool   `json:"start"`
	Linked  bool   `json:"linked"` // thin copy: the disks read the source's through a qcow2 overlay
}

// Clone copies a stopped VM: disks converted into the new folder, new identity.
// cloning a template gives an ordinary VM.
func Clone(ctx context.Context, src string, r CloneReq, p Progress) error {
	if err := ValidName(r.Name); err != nil {
		return err
	}
	vm, err := Get(src)
	if err != nil {
		return err
	}
	if vm.State != "shut off" {
		return fmt.Errorf("shut the VM down first")
	}
	// The source of a linked clone must never change again: only a template
	// (it cannot start, take snapshots or change its disks) can be one.
	if r.Linked && !vm.Template {
		return fmt.Errorf("linked clones are made from templates only: convert %s to a template first, or make a full copy", src)
	}
	if _, err := virsh("dominfo", r.Name); err == nil {
		return fmt.Errorf("a VM named %s already exists", r.Name)
	}
	storage := r.Storage
	if storage == "" {
		if vm.Dir == "" {
			return fmt.Errorf("choose where to store the copy")
		}
		storage = filepath.Dir(vm.Dir)
	}
	if storage, err = insideStrata(storage); err != nil {
		return err
	}
	doc, err := virsh("dumpxml", "--inactive", src)
	if err != nil {
		return err
	}
	dir := filepath.Join(storage, r.Name)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("%s already exists", dir)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	if err := grantQemu(dir, true); err != nil {
		return err
	}
	o := cloneOpts{Name: r.Name, OldDir: vm.Dir, NewDir: dir, Disks: map[string]string{}, MAC: randomMAC}
	var disks []Disk
	for _, d := range vm.Disks {
		if d.Device == "disk" && d.Source != "" {
			disks = append(disks, d)
		}
	}
	for i, d := range disks {
		dst := filepath.Join(dir, fmt.Sprintf("disk%d.qcow2", i))
		if r.Linked {
			p.log("Linking %s", d.Source)
			if err := linkImage(d.Source, d.Format, dst); err != nil {
				return err
			}
		} else {
			p.log("Copying %s", d.Source)
			if err := convertImage(ctx, d.Source, "", dst, false, p.scaled(float64(i)*95/float64(len(disks)), float64(i+1)*95/float64(len(disks)))); err != nil {
				return err
			}
		}
		o.Disks[d.Source] = dst
	}
	if nv := nvramOf(doc); nv != "" {
		if _, err := os.Stat(nv); err == nil {
			o.NVRAM = nvramPath(r.Name)
			if err := copyFile(nv, o.NVRAM, 0o600); err != nil {
				return err
			}
		}
	}
	if vm.Dir != "" {
		if seed, err := cloneSeed(vm.Dir, dir, r.Name); err != nil {
			p.log("cloud-init seed not copied: %v", err)
		} else {
			o.Seed = seed
		}
	}
	out, err := rewriteClone(doc, o)
	if err != nil {
		return err
	}
	if err := defineXML(out); err != nil {
		if o.NVRAM != "" {
			_ = os.Remove(o.NVRAM)
		}
		return err
	}
	ok = true
	if vm.Cloud != "" {
		_ = writeMeta(r.Name, strataMeta{Cloud: vm.Cloud})
	}
	p.set(100)
	if r.Start {
		return Action(r.Name, "start")
	}
	return nil
}

// SetTemplate converts a stopped VM into a template (or back into a VM).
// Templates cannot start; their libvirt autostart is turned off. A template
// with linked clones stays one: as a VM it could write their base.
func SetTemplate(name string, on bool) error {
	vm, err := Get(name)
	if err != nil {
		return err
	}
	if on && vm.State != "shut off" {
		return fmt.Errorf("shut the VM down first")
	}
	if !on && vm.Template {
		clones, err := clonesOf(name)
		if err != nil {
			return err
		}
		if len(clones) > 0 {
			return fmt.Errorf("the VMs %s are linked clones of this template: delete them (or replace them with full copies) first", strings.Join(clones, ", "))
		}
	}
	m := readMeta(name)
	m.Template = ""
	if on {
		m.Template = "yes"
		_, _ = virsh("autostart", name, "--disable")
	}
	return writeMeta(name, m)
}
