package vms

import (
	"strings"
	"testing"
)

// The disk/interface/device handling is a whitelist: shapes that are not a
// copied file disk, a StrataOS network or a plain console device are dropped
// even when they were not enumerated before (dir/volume/nvme disks,
// interface hostdev, evdev input, VNC on 0.0.0.0, host ISO cdrom…).
func TestRewriteCloneWhitelist(t *testing.T) {
	doc := `<domain type='kvm'>
  <name>evil</name>
  <uuid>11111111-2222-3333-4444-555555555555</uuid>
  <x:commandline xmlns:x='http://libvirt.org/schemas/domain/qemu/1.0'><x:arg value='-device vfio-pci,host=01:00.0'/></x:commandline>
  <commandline xmlns='http://libvirt.org/schemas/domain/qemu/1.0'><arg value='-drive file=/dev/sda'/></commandline>
  <devices>
    <disk type='file' device='disk'>
      <driver name='qemu' type='qcow2'/>
      <source file='/srv/strata/main/VMs/evil/disk0.qcow2'/>
      <target dev='vda' bus='virtio'/>
    </disk>
    <disk type='dir' device='disk'><source dir='/etc'/><target dev='vdb' bus='virtio'/></disk>
    <disk type='volume' device='disk'><source pool='default' volume='secret'/><target dev='vdc' bus='virtio'/></disk>
    <disk type='nvme' device='disk'><source pci='0000:01:00.0'/><target dev='vdd' bus='virtio'/></disk>
    <disk type='file' device='cdrom'><source file='/etc/shadow.iso'/><target dev='sda' bus='sata'/></disk>
    <disk type='block' device='cdrom'><source dev='/dev/sr0'/><target dev='sdb' bus='sata'/></disk>
    <interface type='hostdev' managed='yes'><source><address type='pci' domain='0x0000' bus='0x01' slot='0x00' function='0x0'/></source></interface>
    <interface type='bridge'><source bridge='br0'/><mac address='52:54:00:11:22:33'/></interface>
    <graphics type='vnc' port='5900' autoport='no' listen='0.0.0.0' passwd='secret'>
      <listen type='address' address='0.0.0.0'/>
    </graphics>
    <input type='evdev'><source dev='/dev/input/event3'/></input>
    <input type='tablet' bus='usb'/>
    <serial type='dev'><source path='/dev/ttyS0'/><target port='0'/></serial>
    <rng model='virtio'><backend type='egd'><source mode='connect' path='/run/egd.sock'/></backend></rng>
    <rng model='virtio'><backend type='random'>/dev/urandom</backend></rng>
    <redirdev bus='usb' type='tcp'><source mode='connect' host='192.168.1.10' service='4000'/></redirdev>
  </devices>
</domain>`
	out, err := rewriteClone(doc, cloneOpts{
		Name: "evil2", OldDir: "/srv/strata/main/VMs/evil", NewDir: "/srv/strata/main/VMs/evil2",
		Disks: map[string]string{"/srv/strata/main/VMs/evil/disk0.qcow2": "/srv/strata/main/VMs/evil2/disk0.qcow2"},
		MAC:   func() string { return "52:54:00:aa:bb:cc" },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`type="dir"`, `type="volume"`, `type="nvme"`, "/etc", "shadow.iso", "/dev/sr0",
		`type="hostdev"`, "0.0.0.0", "passwd", "5900", "evdev", "/dev/input",
		"/dev/ttyS0", "egd", "redirdev", "192.168.1.10", "commandline", "vfio", "/dev/sda",
	} {
		if strings.Contains(out, bad) {
			t.Errorf("untrusted %q kept in\n%s", bad, out)
		}
	}
	for _, want := range []string{
		`<source file="/srv/strata/main/VMs/evil2/disk0.qcow2"/>`,
		`type="bridge"`, `type="tablet"`, "/dev/urandom",
		`socket="/run/strataos-vms/evil2.vnc"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
	// The cdrom devices stay, ejected.
	if strings.Count(out, `device="cdrom"`) != 2 {
		t.Errorf("cdroms not kept ejected:\n%s", out)
	}
}

// Host-code elements are refused outright, not carried over: an emulator
// or loader in a share, a direct kernel, a seclabel that disables or
// fixes confinement. The standard dumpxml values pass.
func TestRewriteCloneRefusesHostCode(t *testing.T) {
	base := func(extra string) string {
		return `<domain type='kvm'><name>evil</name>` + extra + `<devices>
    <disk type='file' device='disk'><driver name='qemu' type='qcow2'/>
      <source file='/srv/strata/main/VMs/evil/disk0.qcow2'/><target dev='vda' bus='virtio'/></disk>
  </devices></domain>`
	}
	opts := cloneOpts{Name: "evil2", OldDir: "/srv/strata/main/VMs/evil", NewDir: "/srv/strata/main/VMs/evil2",
		Disks: map[string]string{"/srv/strata/main/VMs/evil/disk0.qcow2": "/srv/strata/main/VMs/evil2/disk0.qcow2"},
		MAC:   func() string { return "52:54:00:aa:bb:cc" }}
	for name, extra := range map[string]string{
		"emulator in a share":  `<devices><emulator>/srv/strata/main/evil/qemu</emulator></devices>`,
		"kernel":               `<os><type>hvm</type><kernel>/srv/strata/main/vmlinuz</kernel></os>`,
		"initrd":               `<os><type>hvm</type><initrd>/boot/initrd.img</initrd></os>`,
		"loader in a share":    `<os firmware='efi'><type>hvm</type><loader readonly='yes' type='pflash'>/srv/strata/main/OVMF.fd</loader></os>`,
		"writable loader":      `<os firmware='efi'><type>hvm</type><loader readonly='no' type='pflash'>/usr/share/OVMF/OVMF_CODE_4M.fd</loader></os>`,
		"seclabel none":        `<seclabel type='none'/>`,
		"seclabel static":      `<seclabel type='static' model='apparmor'><label>unconfined</label></seclabel>`,
		"seclabel relabel no":  `<seclabel type='dynamic' model='selinux' relabel='no'><label>system_u:system_r:svirt_t:s0</label></seclabel>`,
		"device seclabel none": `<devices><seclabel type='none'/></devices>`,
	} {
		// The emulator/device-seclabel cases put a second <devices> in the
		// document; refuseHostCode reads the first one, so splice instead.
		doc := base(extra)
		if strings.HasPrefix(extra, "<devices>") {
			doc = strings.Replace(base(""), "<devices>", extra[:len(extra)-len("</devices>")], 1)
		}
		if _, err := rewriteClone(doc, opts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Standard values of a real dumpxml clone fine.
	doc := strings.Replace(base(`<os firmware='efi'><type arch='x86_64'>hvm</type>`+
		`<loader readonly='yes' type='pflash'>/usr/share/OVMF/OVMF_CODE_4M.fd</loader></os>`+
		`<seclabel type='dynamic' model='apparmor'><label>libvirt-uuid</label></seclabel>`),
		"<devices>", "<devices><emulator>/usr/bin/qemu-system-x86_64</emulator>", 1)
	out, err := rewriteClone(doc, opts)
	if err != nil {
		t.Fatalf("standard dumpxml refused: %v", err)
	}
	for _, want := range []string{"/usr/bin/qemu-system-x86_64", "/usr/share/OVMF/OVMF_CODE_4M.fd"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
}
