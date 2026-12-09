package hostevents

import (
	"strings"
	"testing"
)

func TestNativeEventDecodersProduceOnlyRefreshHints(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		line string
		want Event
		ok   bool
	}{
		{`["container","rename","` + id + `",null]`, Event{Kind: "docker", Target: id}, true},
		{`["network","connect","network","` + id + `"]`, Event{Kind: "docker", Target: id}, true},
		{`["container","exec_start","ignored",""]`, Event{}, false},
		{`["container","start","--unsafe-value",""]`, Event{Kind: "docker"}, true},
		{`{"unexpected":"raw private text"}`, Event{Kind: "docker"}, true},
	} {
		if got, ok := DockerEvent(tc.line); got != tc.want || ok != tc.ok {
			t.Fatalf("Docker event: got %+v, %v want %+v, %v", got, ok, tc.want, tc.ok)
		}
	}
	if got, ok := LibvirtEvent("event 'lifecycle' for domain 'test domain': Started Booted"); !ok || got.Kind != "libvirt" || got.Target != "test domain" {
		t.Fatalf("lifecycle target missing: %+v", got)
	}
	for _, name := range []string{"device-added", "device-removed"} {
		if got, ok := LibvirtEvent("event '" + name + "' for domain 'test domain': virtio-disk0"); !ok || got != (Event{Kind: "libvirt", Target: "test domain"}) {
			t.Fatalf("%s did not select its domain: %+v", name, got)
		}
	}
	if got, ok := LibvirtEvent("event 'lifecycle' for domain 'name'with quote': Started Booted"); !ok || got != (Event{Kind: "libvirt"}) {
		t.Fatalf("ambiguous lifecycle result should require full discovery: %+v", got)
	}
	if got, ok := LibvirtEvent("event 'device-removed' for domain '': virtio-disk0"); !ok || got != (Event{Kind: "libvirt"}) {
		t.Fatalf("invalid device-event domain should require full discovery: %+v", got)
	}
	if _, ok := LibvirtEvent("event 'balloon-change' for domain 'test domain': 200KiB"); ok {
		t.Fatal("unrelated libvirt event requested a refresh")
	}
	if got, ok := ConfigEvent("/boot/config/shares", "sample.cfg"); !ok || got != (Event{Kind: "storage"}) {
		t.Fatalf("share configuration change not scoped: %+v", got)
	}
	if _, ok := ConfigEvent("/boot/config", "unrelated.cfg"); ok {
		t.Fatal("unrelated configuration change was observed")
	}
	if !HardwareEvent([]byte("remove@/devices/test\x00SUBSYSTEM=block\x00ACTION=remove\x00")) ||
		HardwareEvent([]byte("add@/devices/test\x00SUBSYSTEM=net\x00ACTION=add\x00")) {
		t.Fatal("hardware input was not restricted to block devices")
	}
	if got, ok := SyslogEvent("kernel: md: private-path and private-event-output"); !ok || got != (Event{Kind: "array-log"}) {
		t.Fatalf("unsafe log projection: %+v", got)
	}
}
