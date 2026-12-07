package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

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
			return []byte("State: running\nAutostart: enable\nOther: private-state"), nil
		case reflect.DeepEqual(args, []string{"dominfo", testVM2}):
			return []byte("State: shut off\nAutostart: disable"), nil
		default:
			t.Fatalf("unexpected VM command: %v", args)
			return nil, errors.New("unreachable")
		}
	}
	g, err := collectLibvirt(context.Background(), run)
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

func TestCollectLibvirtUnavailableAndPartial(t *testing.T) {
	g, err := collectLibvirt(context.Background(), func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("sensitive libvirt error")
	})
	if err != nil || len(g.Nodes) != 0 || g.Coverage[0].Status != "unavailable" || strings.Contains(g.Coverage[0].Detail, "sensitive") {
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
			return nil, errors.New("disappeared")
		default:
			t.Fatalf("unexpected command: %v", args)
			return nil, errors.New("unreachable")
		}
	})
	if err != nil || len(g.Nodes) != 1 || g.Nodes[0].Name != "kept" || g.Coverage[0].Status != "partial" {
		t.Fatalf("unexpected partial result: %+v, %v", g, err)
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
	if _, err := io.Copy(&output, struct{ io.Reader }{r}); err == nil || output.Len() > libvirtMaxResult+1 {
		t.Fatal("VM command output was not bounded")
	}
}
