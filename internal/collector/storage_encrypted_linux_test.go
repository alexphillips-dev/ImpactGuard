package collector

import (
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestEncryptedBtrfsAliasesRequireMountedKernelDeviceNumbers(t *testing.T) {
	first, second, unrelated := unix.Mkdev(253, 2), unix.Mkdev(253, 3), unix.Mkdev(253, 9)
	const mountAlias = "/dev/mapper/cache-first"
	const memberAlias = "/dev/mapper/cache-second"
	partitions := map[uint64]string{first: "/dev/nvme0n1p1", second: "/dev/nvme1n1p1"}
	members := []poolMember{{device: "/dev/dm-2"}, {device: memberAlias}}
	for _, tc := range []struct {
		name, mountID  string
		source, member uint64
		verified       bool
	}{
		{name: "anonymous Btrfs root", mountID: "0:52", source: first, member: second, verified: true},
		{name: "matching block device number", mountID: "253:2", source: first, member: second, verified: true},
		{name: "same name remapped outside mounted filesystem", mountID: "0:52", source: unrelated, member: second},
		{name: "member alias remapped outside mounted filesystem", mountID: "0:52", source: first, member: unrelated},
		{name: "member names now resolve to same device", mountID: "0:52", source: first, member: first},
		{name: "mountinfo block identity changed", mountID: "253:4", source: first, member: second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aliases := map[string]uint64{mountAlias: tc.source, memberAlias: tc.member, "/dev/dm-2": first}
			result, verified := verifyBtrfsMapperAliases(storageMount{source: mountAlias, device: tc.mountID}, members, partitions,
				func(name string) (uint64, bool) { device, ok := aliases[name]; return device, ok })
			if verified != tc.verified || verified && !slices.Equal(result, []string{"/dev/nvme0n1p1", "/dev/nvme1n1p1"}) {
				t.Fatalf("unexpected result: %v, %v", result, verified)
			}
		})
	}
}

func TestEncryptedBtrfsUsesCryptsetupLUKSDeviceUUID(t *testing.T) {
	const uuid = "cd35dd4dbda343c2a8228a27e886134f"
	for value, valid := range map[string]bool{
		"CRYPT-LUKS1-" + uuid + "-pool-name": true,
		"CRYPT-LUKS2-" + uuid + "-pool-name": true,
		"CRYPT-PLAIN-" + uuid + "-pool-name": false,
		"LVM-" + uuid + "-pool-name":         false,
		"CRYPT-LUKS2-" + uuid[:31] + "-bad":  false,
		"CRYPT-LUKS2-x" + uuid[1:] + "-bad":  false,
	} {
		if validCryptUUID(value) != valid {
			t.Errorf("unexpected crypt UUID classification for %q", value)
		}
	}
}
