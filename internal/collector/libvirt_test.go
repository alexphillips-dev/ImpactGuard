package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	testVM1 = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	testVM2 = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
)

func TestCollectLibvirtKeepsSourceEvidenceAndOmitsSecrets(t *testing.T) {
	raw1 := `<domain type="kvm" id="3">
		<name>Home &amp; office</name><uuid>` + testVM1 + `</uuid>
		<metadata><app xmlns="urn:unit-test">private-password</app></metadata>
		<devices>
			<disk type="file" device="disk"><source file="/mnt/cache_apps/domain path/vm.qcow2"/><target dev="vda"/>
				<backingStore type="file"><source file="/mnt/cache_data/template.qcow2"/><backingStore/></backingStore>
			</disk>
			<disk type="network" device="disk"><source protocol="rbd" name="private-image"><host name="private-backend"/></source></disk>
			<interface type="bridge"><source bridge="default"/><mac address="00:00:00:aa:bb:cc"/></interface>
			<interface type="network"><source network="default"/></interface>
			<interface type="bridge"><source bridge="remote-bridge"/><backenddomain name="other-vm"/></interface>
			<graphics type="vnc" passwd="private-graphics"/>
		</devices>
	</domain>`
	raw2 := `<domain type="kvm">
		<name>Stopped</name><uuid>` + testVM2 + `</uuid>
		<devices>
			<disk type="file" device="disk"><source file="/mnt/user/domains/stopped.img"/><target dev="vda"/></disk>
			<disk type="file" device="cdrom"><target dev="sda"/></disk>
		</devices>
	</domain>`
	run := func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case reflect.DeepEqual(args, []string{"list", "--all", "--uuid"}):
			return []byte(testVM1 + "\n" + testVM2), nil
		case reflect.DeepEqual(args, []string{"dumpxml", testVM1}):
			return []byte(raw1), nil
		case reflect.DeepEqual(args, []string{"dumpxml", testVM2}):
			return []byte(raw2), nil
		case reflect.DeepEqual(args, []string{"dominfo", testVM1}):
			return []byte("State: running\nPersistent: no\nAutostart: enable\nOther: private-state"), nil
		case reflect.DeepEqual(args, []string{"dominfo", testVM2}):
			return []byte("State: shut off\nAutostart: disable"), nil
		default:
			t.Fatalf("unexpected VM command: %v", args)
			return nil, errors.New("unreachable")
		}
	}
	g, err := collectLibvirt(context.Background(), run, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 7 || len(g.Edges) != 5 || len(g.Coverage) != 2 || g.Coverage[0].Status != "complete" || g.Coverage[1].Status != "partial" {
		t.Fatalf("unexpected VM graph: %+v", g)
	}
	stoppedID := model.StableID("vm", testVM2)
	runningID := model.StableID("vm", testVM1)
	nodes := map[string]model.Node{}
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	if nodes[stoppedID].Attributes["state"] != "shut off" || nodes[runningID].Attributes["autostart"] != "enable" || nodes[runningID].Name != "Home & office" {
		t.Fatalf("VM state or escaped label lost: %+v", nodes)
	}
	deps := map[string]string{}
	for _, e := range g.Edges {
		if e.Evidence[0].ObservedAt == "" || e.Confidence != "observed" {
			t.Fatalf("missing observed evidence: %+v", e)
		}
		deps[e.To] = e.Evidence[0].Detail
	}
	if !strings.Contains(deps[model.StableID("mount", "bind", "/mnt/cache_data/template.qcow2")], "backing image") ||
		!strings.Contains(deps[model.StableID("mount", "bind", "/mnt/user/domains/stopped.img")], "saved definition") ||
		deps[model.StableID("network", "libvirt", "bridge", "default")] == "" ||
		deps[model.StableID("network", "libvirt", "network", "default")] == "" {
		t.Fatalf("missing VM dependency distinction: %+v", deps)
	}
	encoded, err := json.Marshal(g)
	if err != nil || strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "00:00:00:aa:bb:cc") {
		t.Fatalf("unapproved metadata escaped: %s", encoded)
	}
}

func TestVMNetworkAttachmentRequiresCurrentDefinition(t *testing.T) {
	for _, test := range []struct {
		name, id, state, persistence, relation string
		unresolved                             bool
	}{
		{name: "current", id: "3", state: "running", relation: "attached_to"},
		{name: "saved", state: "shut off", relation: "configured_for"},
		{name: "stopped between reads", id: "3", state: "shut off", unresolved: true},
		{name: "started between reads", state: "running", persistence: "yes", relation: "configured_for", unresolved: true},
		{name: "invalid domain id", id: "-1", state: "shut off", unresolved: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := func(_ context.Context, args ...string) ([]byte, error) {
				switch args[0] {
				case "list":
					return []byte(testVM1), nil
				case "dominfo":
					persistence := test.persistence
					if persistence == "" {
						persistence = "no"
					}
					return []byte("State: " + test.state + "\nPersistent: " + persistence), nil
				case "dumpxml":
					id := ""
					if test.id != "" {
						id = ` id="` + test.id + `"`
					}
					return []byte("<domain" + id + `><name>Guest</name><uuid>` + testVM1 +
						`</uuid><devices><interface type="bridge"><source bridge="br0"/></interface></devices></domain>`), nil
				default:
					return nil, errors.New("unexpected command")
				}
			}
			g, err := collectLibvirt(context.Background(), run, false)
			if err != nil || test.relation != "" && (len(g.Edges) != 1 || g.Edges[0].Relation != test.relation) ||
				test.relation == "" && len(g.Edges) != 0 {
				t.Fatalf("unexpected network observation: %+v, %v", g, err)
			}
			if got := len(g.Coverage) > 1 && g.Coverage[1].Source == "libvirt-dependencies"; got != test.unresolved {
				t.Fatalf("unexpected dependency coverage: %+v", g.Coverage)
			}
		})
	}
}

func TestVMTransitionKeepsPlannerImpactTiedToCoherentDiskDefinition(t *testing.T) {
	const activeDisk = "/mnt/cache_apps/domains/live.qcow2"
	const savedDisk = "/mnt/cache_data/domains/saved.qcow2"
	domain := func(id, disk string) string {
		return "<domain" + id + `><name>guest</name><uuid>` + testVM1 + `</uuid><devices>
			<disk type="file" device="disk"><source file="` + disk + `"/><target dev="vda"/></disk></devices></domain>`
	}
	liveXML, savedXML := domain(` id="2"`, activeDisk), domain("", savedDisk)
	for _, tc := range []struct {
		name, firstXML, retryXML, state, observedID, reference string
		wantImpact, incomplete                                 bool
	}{
		{"coherent running control", liveXML, "", "running", "2", activeDisk, true, false},
		{"start resolved by retry", domain("", activeDisk), liveXML, "running", "2", activeDisk, true, false},
		{"stop resolved by retry", liveXML, savedXML, "shut off", "-", savedDisk, false, false},
		{"start remains inconsistent", domain("", activeDisk), domain("", activeDisk), "running", "2", activeDisk, false, true},
		{"stop remains inconsistent", liveXML, liveXML, "shut off", "-", savedDisk, false, true},
		{"stop retry fails", liveXML, "", "shut off", "-", savedDisk, false, true},
		{"running ID changes and resolves", liveXML, domain(` id="3"`, savedDisk), "running", "3", savedDisk, false, false},
		{"running ID remains inconsistent", liveXML, liveXML, "running", "3", savedDisk, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, now, dir := context.Background(), time.Now().UTC(), t.TempDir()
			open := func(name string, _ int64) (*os.File, error) { return os.Open(filepath.Join(dir, name)) }
			reads := 0
			providers := inventory.Providers{
				Docker: func(context.Context) (model.Graph, error) {
					return model.Graph{Origin: "docker", SchemaVersion: "1.0", CollectedAt: now.Format(time.RFC3339Nano),
						Coverage: []model.Coverage{{Source: "docker", Status: "complete"}}}, nil
				},
				Libvirt: func(ctx context.Context) (model.Graph, error) {
					return collectLibvirt(ctx, func(_ context.Context, args ...string) ([]byte, error) {
						switch {
						case slices.Equal(args, []string{"list", "--all", "--uuid"}):
							return []byte(testVM1), nil
						case slices.Equal(args, []string{"dumpxml", testVM1, "--inactive"}):
							return []byte(savedXML), nil
						case slices.Equal(args, []string{"dumpxml", testVM1}):
							reads++
							if reads == 1 {
								return []byte(tc.firstXML), nil
							}
							if reads == 2 && tc.retryXML != "" {
								return []byte(tc.retryXML), nil
							}
							return nil, vmDiscoveryFailed
						case slices.Equal(args, []string{"dominfo", testVM1}):
							return []byte("Id: " + tc.observedID + "\nState: " + tc.state + "\nPersistent: yes\n"), nil
						default:
							return nil, errors.New("unexpected libvirt read")
						}
					}, false)
				},
				Storage: func(ctx context.Context, paths []model.Node) (model.Graph, error) {
					return collectStorage(ctx, paths, fixtureStorageReader(storageTestDisks, storageTestShares, storageTestMounts),
						func(name string) (fs.FileInfo, error) {
							if name == activeDisk || name == savedDisk {
								return simpleStorageInfo{}, nil
							}
							return simpleStorageInfo{mode: fs.ModeDir}, nil
						}, nil, nil)
				},
			}
			g, err := inventory.Capture(ctx, dir, providers, now, open)
			if err != nil {
				t.Fatal(err)
			}
			wantReads := 2
			if tc.name == "coherent running control" {
				wantReads = 1
			}
			if reads != wantReads || slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool {
				return row.Source == "libvirt-dependencies" && row.Status == "partial"
			}) != tc.incomplete {
				t.Fatalf("transition retry or coverage not reflected: %d reads, %+v", reads, g.Coverage)
			}
			vmID, referenceID := model.StableID("vm", testVM1), model.StableID("mount", "bind", tc.reference)
			wantRelation := "disk_on"
			if tc.incomplete {
				wantRelation = "configured_for"
			}
			if !slices.ContainsFunc(g.Edges, func(edge model.Edge) bool {
				return edge.From == vmID && edge.To == referenceID && edge.Relation == wantRelation
			}) {
				t.Fatalf("last usable definition missing from the graph: %+v", g.Edges)
			}
			result, err := analysis.Simulate(g, model.StableID("pool", "cache_apps"), "offline_pool")
			if err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(result.Components, func(affected analysis.SimulationComponent) bool {
				return affected.ID == vmID && affected.State == "affected"
			}) != tc.wantImpact {
				t.Fatalf("simulated VM impact does not follow the captured definition: %+v", result.Components)
			}
		})
	}
}

func TestLibvirtCapturesNextStartDefinitionOfRunningPersistentGuest(t *testing.T) {
	const liveDisk = "/mnt/cache/domains/live.qcow2"
	const savedDisk = "/mnt/cache/domains/saved.qcow2"
	const liveXML = `<domain id="2"><name>guest</name><uuid>` + testVM1 + `</uuid><devices>
		<disk type="file" device="disk"><source file="` + liveDisk + `"/><target dev="vda"/></disk>
		<interface type="bridge"><source bridge="br0"/></interface></devices></domain>`
	const savedXML = `<domain><name>guest</name><uuid>` + testVM1 + `</uuid><devices>
		<disk type="file" device="disk"><source file="` + savedDisk + `"/><target dev="vda"/></disk>
		<interface type="bridge"><source bridge="br1"/></interface></devices></domain>`
	for _, tc := range []struct {
		name, persistence, xml, saved string
		reads                         int
		failure                       error
	}{
		{name: "persistent", persistence: "yes", xml: savedXML, saved: "complete", reads: 1},
		{name: "empty persistent config", persistence: "yes", xml: `<domain><name>guest</name><uuid>` + testVM1 + `</uuid></domain>`, saved: "complete", reads: 1},
		{name: "failed saved read", persistence: "yes", saved: "partial", failure: context.DeadlineExceeded, reads: 1},
		{name: "invalid saved domain UUID", persistence: "yes", xml: strings.ReplaceAll(savedXML, testVM1, testVM2), saved: "partial", reads: 1},
		{name: "live XML returned as saved", persistence: "yes", xml: liveXML, saved: "partial", reads: 1},
		{name: "unresolved saved disk", persistence: "yes", xml: strings.Replace(savedXML, `type="file"`, `type="network"`, 1), saved: "partial", reads: 1},
		{name: "transient", persistence: "no", saved: "transient"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			g, err := collectLibvirt(context.Background(), func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case slices.Equal(args, []string{"list", "--all", "--uuid"}):
					return []byte(testVM1 + "\n"), nil
				case slices.Equal(args, []string{"dumpxml", testVM1}):
					return []byte(liveXML), nil
				case slices.Equal(args, []string{"dumpxml", testVM1, "--inactive"}):
					reads++
					return []byte(tc.xml), tc.failure
				case slices.Equal(args, []string{"dominfo", testVM1}):
					return []byte("State: running\nPersistent: " + tc.persistence + "\n"), nil
				default:
					t.Fatalf("unexpected libvirt call %v", args)
					return nil, errors.New("unexpected call")
				}
			}, false)
			if err != nil || reads != tc.reads {
				t.Fatalf("capture or read count failed: %v, %d", err, reads)
			}
			if g.Coverage[0].Status != "complete" || (len(g.Coverage) == 2 && g.Coverage[1].Status == "partial") != (tc.saved == "partial") {
				t.Fatalf("saved read changed live coverage or hid incomplete dependencies: %+v", g.Coverage)
			}
			relations := map[string]model.Edge{}
			for _, edge := range g.Edges {
				relations[edge.To] = edge
			}
			vmID := model.StableID("vm", testVM1)
			if i := slices.IndexFunc(g.Nodes, func(n model.Node) bool { return n.ID == vmID }); i < 0 || g.Nodes[i].Attributes["vm_saved_definition"] != tc.saved {
				t.Fatalf("incorrect saved definition state: %+v", g.Nodes)
			}
			live := relations[model.StableID("mount", "bind", liveDisk)]
			saved := relations[model.StableID("mount", "bind", savedDisk)]
			if live.Relation != "disk_on" || live.Confidence != "observed" || !strings.Contains(live.Evidence[0].Detail, "vda in the current definition") {
				t.Fatalf("incorrect live storage evidence: %+v", live)
			}
			if tc.name == "persistent" && (saved.Relation != "configured_for" || saved.Confidence != "observed" ||
				!strings.Contains(saved.Evidence[0].Detail, "vda in the saved definition") ||
				relations[model.StableID("network", "libvirt", "bridge", "br1")].Relation != "configured_for") {
				t.Fatalf("incorrect next-start evidence: %+v", g.Edges)
			}
			if tc.name != "persistent" && saved.To != "" {
				t.Fatalf("unverified saved disk was published: %+v", saved)
			}
		})
	}
}

func TestCollectLibvirtUnavailableAndPartial(t *testing.T) {
	g, err := collectLibvirt(context.Background(), func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("sensitive libvirt error")
	}, false)
	if err != nil || len(g.Nodes) != 0 || g.Coverage[0].Status != "unavailable" ||
		g.Coverage[0].Reason != "vm_discovery_failed" || strings.Contains(g.Coverage[0].Detail, "sensitive") {
		t.Fatalf("unexpected unavailable result: %+v, %v", g, err)
	}
	g, err = collectLibvirt(context.Background(), func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "list":
			return []byte("--security-info " + testVM1 + " " + testVM2), nil
		case "dumpxml":
			if args[1] == testVM2 {
				return []byte("<domain><name>wrong</name><uuid>" + testVM1 + "</uuid></domain>"), nil
			}
			return []byte("<domain><name>kept</name><uuid>" + testVM1 + "</uuid></domain>"), nil
		case "dominfo":
			return nil, context.DeadlineExceeded
		default:
			t.Fatalf("unexpected command: %v", args)
			return nil, errors.New("unreachable")
		}
	}, false)
	if err != nil || len(g.Nodes) != 1 || g.Nodes[0].Name != "kept" ||
		g.Coverage[0].Status != "partial" || g.Coverage[0].Reason != "vm_discovery_timeout" {
		t.Fatalf("unexpected partial result: %+v, %v", g, err)
	}
}

func TestLibvirtManagerDisabledRequiresExplicitUnraidSetting(t *testing.T) {
	tests := []struct {
		name     string
		config   string
		disabled bool
	}{
		{name: "Unraid setting", config: "IMAGE_FILE=\"/mnt/user/system/libvirt/libvirt.img\"\nSERVICE=\"disable\"\n", disabled: true},
		{name: "CRLF", config: "# VM settings\r\nSERVICE=\"disable\"\r\n", disabled: true},
		{name: "enabled", config: "SERVICE=\"enable\"\n"},
		{name: "missing key", config: "DISABLE=\"yes\"\n"},
		{name: "comment", config: ";SERVICE=\"disable\"\n"},
		{name: "unknown value", config: "SERVICE=\"off\"\n"},
		{name: "duplicate key", config: "SERVICE=\"disable\"\nSERVICE=\"disable\"\n"},
		{name: "different value", config: "SERVICE=\"disable\"\nSERVICE = \"enable\"\n"},
		{name: "malformed config", config: "SERVICE=\"disable\"\nIMAGE_FILE=\"unfinished"},
		{name: "multiline false match", config: "IMAGE_FILE=\"\nSERVICE=\"disable\"\n\""},
		{name: "oversized config", config: "SERVICE=\"disable\"\n#" + strings.Repeat("x", libvirtMaxConfig)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "domain.cfg")
			if err := os.WriteFile(file, []byte(test.config), 0600); err != nil {
				t.Fatal(err)
			}
			if disabled := libvirtManagerDisabled(context.Background(), file); disabled != test.disabled {
				t.Errorf("disabled = %v, want %v", disabled, test.disabled)
			}
		})
	}
	if libvirtManagerDisabled(context.Background(), filepath.Join(t.TempDir(), "domain.cfg")) {
		t.Error("missing config was reported as disabled")
	}
}

func TestClassifyVirshFailureUsesSpecificBoundedErrors(t *testing.T) {
	exitError := &exec.ExitError{}
	missingSocket := "error: failed to connect to the hypervisor\n" +
		"error: Failed to connect socket to '/var/run/libvirt/libvirt-sock-ro': No such file or directory\n"
	tests := []struct {
		name       string
		err        error
		contextErr error
		tooLarge   bool
		stderr     string
		reason     vmDiscoveryFailure
	}{
		{name: "socket missing", err: exitError, stderr: missingSocket, reason: vmServiceUnreachable},
		{name: "connection refused", err: exitError, stderr: "error: Failed to connect socket to '/run/libvirt/virtqemud-sock-ro': Connection refused\n", reason: vmServiceUnreachable},
		{name: "socket access denied", err: exitError, stderr: "error: Failed to connect socket to '/var/run/libvirt/libvirt-sock-ro': Permission denied\n", reason: vmAccessDenied},
		{name: "client access denied", err: os.ErrPermission, reason: vmAccessDenied},
		{name: "client missing", err: os.ErrNotExist, reason: vmClientUnavailable},
		{name: "blanket connection message", err: exitError, stderr: "error: failed to connect to the hypervisor", reason: vmDiscoveryFailed},
		{name: "unrelated permission error", err: exitError, stderr: "error: failed to load a private file: Permission denied", reason: vmDiscoveryFailed},
		{name: "oversized stderr", err: exitError, stderr: missingSocket + strings.Repeat("x", libvirtMaxStderr), reason: vmDiscoveryFailed},
		{name: "command timeout", err: exitError, contextErr: context.DeadlineExceeded, reason: vmDiscoveryTimeout},
		{name: "command wait interrupted", err: exec.ErrWaitDelay, reason: vmDiscoveryTimeout},
		{name: "oversized stdout", err: exitError, tooLarge: true, reason: vmInventoryTooLarge},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyVirshFailure(test.err, test.contextErr, test.tooLarge, []byte(test.stderr)); got != test.reason {
				t.Errorf("reason = %v, want %v", got, test.reason)
			}
		})
	}
	var stderr virshStderr
	if _, err := io.WriteString(&stderr, strings.Repeat("x", libvirtMaxStderr*2)); err != nil || len(stderr.sample) != libvirtMaxStderr+1 {
		t.Errorf("stderr sample length = %d, error = %v", len(stderr.sample), err)
	}
}

func TestCollectLibvirtDiscoveryCoverage(t *testing.T) {
	tests := []struct {
		name     string
		disabled bool
		raw      string
		runErr   error
		status   string
		reason   string
	}{
		{name: "disabled", disabled: true, status: "unavailable", reason: "vm_manager_disabled"},
		{name: "empty", raw: "\n", status: "complete", reason: "vm_no_domains"},
		{name: "service unreachable", runErr: vmServiceUnreachable, status: "unavailable", reason: "vm_service_unreachable"},
		{name: "client missing", runErr: vmClientUnavailable, status: "unavailable", reason: "vm_client_unavailable"},
		{name: "access denied", runErr: vmAccessDenied, status: "unavailable", reason: "vm_access_denied"},
		{name: "timeout", runErr: context.DeadlineExceeded, status: "unavailable", reason: "vm_discovery_timeout"},
		{name: "oversized", raw: strings.Repeat("x", libvirtMaxResult+1), status: "unavailable", reason: "vm_inventory_too_large"},
		{name: "invalid domains", raw: "not-a-uuid", status: "partial"},
		{name: "domain count limit", raw: strings.Repeat("invalid\n", libvirtMaxVMs+1), status: "partial", reason: "vm_inventory_too_large"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var called bool
			g, err := collectLibvirt(context.Background(), func(_ context.Context, args ...string) ([]byte, error) {
				called = true
				if !reflect.DeepEqual(args, []string{"list", "--all", "--uuid"}) {
					t.Fatalf("unexpected VM command: %v", args)
				}
				return []byte(test.raw), test.runErr
			}, test.disabled)
			if called == test.disabled {
				t.Errorf("discovery ran = %v with VM Manager disabled = %v", called, test.disabled)
			}
			if err != nil || len(g.Nodes) != 0 || len(g.Coverage) != 1 ||
				g.Coverage[0].Status != test.status || g.Coverage[0].Reason != test.reason {
				t.Errorf("unexpected VM inventory: %+v, %v", g, err)
			}
		})
	}
}

func TestVMRejectsMalformedXMLAndLimitsOutput(t *testing.T) {
	for _, raw := range []string{
		"<domain><name>incomplete</name>",
		"<domain></domain><domain></domain>",
		"<!DOCTYPE domain SYSTEM \"file:///etc/passwd\"><domain></domain>",
	} {
		if _, err := parseLibvirtXML([]byte(raw)); err == nil {
			t.Fatalf("invalid XML was accepted: %q", raw)
		}
	}
	r := strings.NewReader(strings.Repeat("x", libvirtMaxResult+1))
	var output boundedVMOutput
	if _, err := io.Copy(&output, struct{ io.Reader }{r}); !errors.Is(err, vmInventoryTooLarge) || !output.tooLarge ||
		output.Len() > libvirtMaxResult+1 {
		t.Fatal("VM command output was not bounded")
	}
}
