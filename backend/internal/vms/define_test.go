package vms

import (
	"strings"
	"testing"
)

// A definition received from another member (migration, HA copy) may not
// carry host code or host devices: the clone refusals apply, plus the
// shapes a cluster VM never has. A standard dumpxml passes.
func TestCheckDefineDocRefusesHostCode(t *testing.T) {
	base := func(extra string) string {
		return `<domain type='kvm'><name>vm1</name>` + extra + `<devices>
    <emulator>/usr/bin/qemu-system-x86_64</emulator>
    <disk type='file' device='disk'><driver name='qemu' type='qcow2'/>
      <source file='/srv/strata/main/VMs/vm1/disk0.qcow2'/><target dev='vda' bus='virtio'/></disk>
    <disk type='network' device='disk'><driver name='qemu' type='raw'/>
      <source protocol='rbd' name='rbd/vm1-disk1'/><target dev='vdb' bus='virtio'/></disk>
    <interface type='bridge'><source bridge='br0'/><mac address='52:54:00:11:22:33'/></interface>
    <serial type='pty'><target port='0'/></serial>
    <channel type='unix'><source mode='bind' path='/var/lib/libvirt/qemu/channel/target/vm1/org.qemu.guest_agent.0'/>
      <target type='virtio' name='org.qemu.guest_agent.0'/></channel>
    <rng model='virtio'><backend type='random'>/dev/urandom</backend></rng>
  </devices></domain>`
	}
	out, err := checkDefineDoc(base(`<os firmware='efi'><type arch='x86_64'>hvm</type>` +
		`<loader readonly='yes' type='pflash'>/usr/share/OVMF/OVMF_CODE_4M.fd</loader>` +
		`<nvram>/var/lib/libvirt/qemu/nvram/vm1_VARS.fd</nvram></os>` +
		`<seclabel type='dynamic' model='apparmor'><label>libvirt-uuid</label></seclabel>`))
	if err != nil {
		t.Fatalf("standard dumpxml refused: %v", err)
	}
	if strings.Contains(out, "channel/target") {
		t.Errorf("guest-agent socket path kept:\n%s", out)
	}
	// The macOS qemu arguments StrataOS generates pass; others do not.
	mac := base(`<qemu:commandline xmlns:qemu='http://libvirt.org/schemas/domain/qemu/1.0'>` +
		`<qemu:arg value='-cpu Penryn'/><qemu:arg value='-device isa-applesmc,osk=abc'/>` +
		`<qemu:arg value='-smbios type=2'/></qemu:commandline>`)
	if _, err := checkDefineDoc(mac); err != nil {
		t.Fatalf("macOS command line refused: %v", err)
	}
	for name, doc := range map[string]string{
		"emulator in a share": strings.Replace(base(""), "/usr/bin/qemu-system-x86_64", "/srv/strata/main/evil/qemu", 1),
		"kernel":              base(`<os><type>hvm</type><kernel>/srv/strata/main/vmlinuz</kernel></os>`),
		"loader in a share":   base(`<os firmware='efi'><type>hvm</type><loader readonly='yes' type='pflash'>/srv/strata/main/OVMF.fd</loader></os>`),
		"seclabel none":       base(`<seclabel type='none'/>`),
		"seclabel unconfined": base(`<seclabel type='static' model='apparmor'><label>unconfined</label></seclabel>`),
		"qemu commandline":    base(`<qemu:commandline><qemu:arg value='-device vfio-pci,host=01:00.0'/></qemu:commandline>`),
		"nvram outside":       base(`<os><type>hvm</type><nvram>/etc/cron.d/vm1</nvram></os>`),
		"block disk":          strings.Replace(base(""), `<disk type='file' device='disk'>`, `<disk type='block' device='disk'>`, 1),
		"dev disk":            strings.Replace(base(""), `file='/srv/strata/main/VMs/vm1/disk0.qcow2'`, `file='/dev/sda'`, 1),
		"dir disk":            strings.Replace(base(""), `<disk type='file' device='disk'>`, `<disk type='dir' device='disk'>`, 1),
		"nfs disk":            strings.Replace(base(""), `protocol='rbd'`, `protocol='nfs'`, 1),
		"hostdev":             strings.Replace(base(""), "</devices>", `<hostdev mode='subsystem' type='pci' managed='yes'><source><address domain='0x0000' bus='0x01' slot='0x00' function='0x0'/></source></hostdev></devices>`, 1),
		"filesystem":          strings.Replace(base(""), "</devices>", `<filesystem type='mount' accessmode='passthrough'><source dir='/'/><target dir='host'/></filesystem></devices>`, 1),
		"interface hostdev":   strings.Replace(base(""), `<interface type='bridge'>`, `<interface type='hostdev' managed='yes'>`, 1),
		"evdev input":         strings.Replace(base(""), "</devices>", `<input type='evdev'><source dev='/dev/input/event3'/></input></devices>`, 1),
		"serial dev":          strings.Replace(base(""), `<serial type='pty'>`, `<serial type='dev'><source path='/dev/ttyS0'/>`, 1),
		"tpm passthrough":     strings.Replace(base(""), "</devices>", `<tpm model='tpm-crb'><backend type='passthrough'><device path='/dev/tpm0'/></backend></tpm></devices>`, 1),
		"qemu other prefix":   base(`<x:commandline xmlns:x='http://libvirt.org/schemas/domain/qemu/1.0'><x:arg value='-device vfio-pci,host=01:00.0'/></x:commandline>`),
		"qemu default ns":     base(`<commandline xmlns='http://libvirt.org/schemas/domain/qemu/1.0'><arg value='-drive file=/dev/sda'/></commandline>`),
		"file disk outside":   strings.Replace(base(""), `file='/srv/strata/main/VMs/vm1/disk0.qcow2'`, `file='/etc/passwd'`, 1),
		"rng egd":             strings.Replace(base(""), `<backend type='random'>/dev/urandom</backend>`, `<backend type='egd'><source mode='connect' path='/run/egd.sock'/></backend>`, 1),
	} {
		if _, err := checkDefineDoc(doc); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if err := DefineDoc(doc); err == nil {
			t.Errorf("%s: DefineDoc accepted", name)
		}
	}
}
