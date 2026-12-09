package main

import (
	"slices"
	"testing"
)

func TestNativeEventStreamsOnlyUseFixedReadOnlyLibvirtSubscriptions(t *testing.T) {
	for source, event := range map[string]string{
		"libvirt-events":                "lifecycle",
		"libvirt-device-added-events":   "device-added",
		"libvirt-device-removed-events": "device-removed",
	} {
		cmd := nativeEventStream(source)
		want := []string{"/usr/bin/stdbuf", "-oL", "/usr/bin/virsh", "--readonly", "--connect", "qemu:///system", "event", "--event", event, "--loop"}
		if cmd == nil || cmd.Path != want[0] || !slices.Equal(cmd.Args, want) || !slices.Contains(cmd.Env, "LC_ALL=C") {
			t.Fatalf("invalid stream for a fixed event: %v", cmd)
		}
	}
	for _, source := range []string{"libvirt-all-events", "libvirt", "--all", "libvirt-device-added-events --all"} {
		if cmd := nativeEventStream(source); cmd != nil {
			t.Fatalf("unrecognized source widened the event surface: %v", cmd)
		}
	}
}
