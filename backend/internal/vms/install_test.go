package vms

import (
	"fmt"
	"strings"
	"testing"
)

// The virt-install arguments never carry the invalid listen=unix:<path>
// (virt-install reads listen as an address and rejects it, which broke VM
// creation in e2e): the placeholder is listen=socket, virt-install only
// prints the XML, and defineAndStart rewrites the console to the exact
// socket before defining or starting anything.
func TestInstallArgs(t *testing.T) {
	for _, c := range []struct {
		name string
		req  CreateReq
		spec installSpec
		want []string
	}{
		{"import", CreateReq{Name: "web", OS: "linux", VCPUs: 2, MemoryMB: 2048, Network: "nat", Firmware: "uefi"},
			installSpec{import_: true, disks: []string{"path=/srv/strata/main/VMs/web/disk0.qcow2,size=20,format=qcow2,bus=virtio"}},
			[]string{"--graphics", "vnc,listen=socket", "--import", "--boot", "uefi", "--print-xml"}},
		{"iso", CreateReq{Name: "win", OS: "windows", VCPUs: 4, MemoryMB: 8192},
			installSpec{cdrom: "/srv/strata/main/ISOs/win.iso", disks: []string{"path=/srv/strata/main/VMs/win/disk0.qcow2,size=64,format=qcow2,bus=sata"}},
			[]string{"--graphics", "vnc,listen=socket", "--cdrom", "/srv/strata/main/ISOs/win.iso", "--os-variant", "win10", "--print-xml"}},
	} {
		args, err := installArgs(c.req, c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		joined := strings.Join(args, " ")
		for _, bad := range []string{"listen=unix", VNCSockPath(c.req.Name), "--wait", "--noautoconsole", "0.0.0.0", "127.0.0.1"} {
			if strings.Contains(joined, bad) {
				t.Errorf("%s: args contain %q: %s", c.name, bad, joined)
			}
		}
		for _, want := range c.want {
			if !strings.Contains(joined, want) {
				t.Errorf("%s: args miss %q: %s", c.name, want, joined)
			}
		}
		if args[len(args)-1] != "--print-xml" {
			t.Errorf("%s: --print-xml is not last: %s", c.name, joined)
		}
	}
	if _, err := installArgs(CreateReq{Name: "web", Network: "bad network!"}, installSpec{import_: true}); err == nil {
		t.Error("invalid network accepted")
	}
	if _, err := installArgs(CreateReq{Name: "web", CPUModel: "bad;model"}, installSpec{import_: true}); err == nil {
		t.Error("invalid CPU model accepted")
	}
}

// printedDomain is one --print-xml document, with the placeholder graphics
// virt-install generates for listen=socket (marker distinguishes the steps).
func printedDomain(name, marker string) string {
	return `<domain type='kvm'><name>` + name + `</name><uuid>11111111-2222-3333-4444-555555555555</uuid>` +
		`<os><type arch='x86_64'>hvm</type><boot dev='` + marker + `'/></os><devices>` +
		`<graphics type='vnc'><listen type='socket'/></graphics>` +
		`<video><model type='virtio'/></video></devices></domain>`
}

func TestDefineAndStart(t *testing.T) {
	oldDefine, oldCreate, oldStart, oldUndefine := defineDomainXML, createDomainXML, startDomain, undefineDomain
	defer func() {
		defineDomainXML, createDomainXML, startDomain, undefineDomain = oldDefine, oldCreate, oldStart, oldUndefine
	}()
	var events []string
	var startErr error
	defineDomainXML = func(doc string) error { events = append(events, "define:"+doc); return nil }
	createDomainXML = func(doc string) error { events = append(events, "create:"+doc); return startErr }
	startDomain = func(name string) error { events = append(events, "start:"+name); return startErr }
	undefineDomain = func(name string) { events = append(events, "undefine:"+name) }
	exact := `<graphics type="vnc" socket="/run/strataos-vms/web.vnc"/>`

	// Import: one document, defined (with the exact socket) then started.
	events, startErr = nil, nil
	if err := defineAndStart("web", printedDomain("web", "hd")); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || !strings.HasPrefix(events[0], "define:") || events[1] != "start:web" {
		t.Fatalf("import flow: %v", events)
	}
	if !strings.Contains(events[0], exact) || strings.Contains(events[0], "<listen") {
		t.Errorf("defined XML does not carry only the safe socket: %s", events[0])
	}

	// ISO install: the final config is defined, the install step is started
	// as a one-time configuration, both with the exact socket.
	events = nil
	out := printedDomain("web", "cdrom") + "\n" + printedDomain("web", "hd")
	if err := defineAndStart("web", out); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || !strings.HasPrefix(events[0], "define:") || !strings.HasPrefix(events[1], "create:") {
		t.Fatalf("install flow: %v", events)
	}
	if !strings.Contains(events[0], `<boot dev="hd"/>`) || !strings.Contains(events[1], `<boot dev="cdrom"/>`) {
		t.Errorf("final config must be defined and install step started: %v", events)
	}
	for _, e := range events {
		if !strings.Contains(e, exact) || strings.Contains(e, "<listen") {
			t.Errorf("document without only the safe socket: %s", e)
		}
	}

	// A failed start removes the definition again.
	events, startErr = nil, fmt.Errorf("boom")
	if err := defineAndStart("web", printedDomain("web", "hd")); err == nil {
		t.Fatal("start failure accepted")
	}
	if len(events) != 3 || events[2] != "undefine:web" {
		t.Errorf("start failure flow: %v", events)
	}
	startErr = nil

	// Nothing is defined or started when the output is not the expected
	// domain documents, or carries no console to rewrite.
	for _, bad := range []string{
		"",
		"Starting install...\n" + printedDomain("web", "hd"),
		printedDomain("web", "hd") + printedDomain("web", "hd") + printedDomain("web", "hd"),
		`<domain><name>web</name><devices><video/></devices></domain>`,
		printedDomain("db", "hd"),
	} {
		events = nil
		if err := defineAndStart("web", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
		if len(events) != 0 {
			t.Errorf("defined or started something for %q: %v", bad, events)
		}
	}
}
