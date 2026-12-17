package netconfig

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
)

type call struct {
	name string
	args []string
}

type fakeRunner struct {
	calls   []call
	outputs map[string]string
	errs    map[string]error
}

func key(name string, args ...string) string { return name + " " + strings.Join(args, " ") }

func (f *fakeRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, []byte, error) {
	f.calls = append(f.calls, call{name, append([]string(nil), args...)})
	k := key(name, args...)
	if err, ok := f.errs[k]; ok {
		return nil, []byte("boom"), err
	}
	return []byte(f.outputs[k]), nil, nil
}
func (f *fakeRunner) RunInteractive(ctx context.Context, dir string, env []string, name string, args ...string) error {
	return nil
}
func (f *fakeRunner) StartBackground(ctx context.Context, dir, name string, args ...string) (syscmd.Process, error) {
	return nil, nil
}

const portsOutput = `Hardware Port: Wi-Fi
Device: en0
Ethernet Address: 00:11:22:33:44:55

Hardware Port: USB 10/100/1000 LAN
Device: en5
Ethernet Address: aa:bb:cc:dd:ee:ff

Hardware Port: Thunderbolt Ethernet
Device: en7
Ethernet Address: 11:22:33:44:55:66
`

func newDarwin(outputs map[string]string, errs map[string]error) (*Darwin, *fakeRunner) {
	fr := &fakeRunner{outputs: outputs, errs: errs}
	return &Darwin{Cmd: fr}, fr
}

func TestDetectPrefersActiveUSB(t *testing.T) {
	d, _ := newDarwin(map[string]string{
		key("networksetup", "-listallhardwareports"): portsOutput,
		key("ifconfig", "en0"):                       "status: active\ninet 10.0.0.2 netmask 0xffffff00",
		key("ifconfig", "en5"):                       "status: active\ninet 192.168.31.100 netmask 0xffffff00",
		key("ifconfig", "en7"):                       "status: inactive",
	}, nil)
	iface, svc, err := d.Detect(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if iface != "en5" || svc != "USB 10/100/1000 LAN" {
		t.Fatalf("got %q %q", iface, svc)
	}
}

func TestDetectAmbiguousAndNone(t *testing.T) {
	dual := strings.Replace(portsOutput, "Hardware Port: Wi-Fi\nDevice: en0\nEthernet Address: 00:11:22:33:44:55\n\n", "", 1)
	d, _ := newDarwin(map[string]string{
		key("networksetup", "-listallhardwareports"): dual,
		key("ifconfig", "en5"):                       "status: active",
		key("ifconfig", "en7"):                       "status: active",
	}, nil)
	_, _, err := d.Detect(context.Background(), "", "")
	if err == nil || !strings.Contains(err.Error(), "USB 10/100/1000 LAN") || !strings.Contains(err.Error(), "Thunderbolt Ethernet") {
		t.Fatalf("ambiguous err = %v", err)
	}
	wifiOnly := `Hardware Port: Wi-Fi
Device: en0
Ethernet Address: 00:11:22:33:44:55
`
	d2, _ := newDarwin(map[string]string{
		key("networksetup", "-listallhardwareports"): wifiOnly,
		key("ifconfig", "en0"):                       "status: active",
	}, nil)
	if _, _, err := d2.Detect(context.Background(), "", ""); err == nil {
		t.Fatal("expected error when only Wi-Fi exists")
	}
}

func TestDetectHonorsOverrides(t *testing.T) {
	d, fr := newDarwin(map[string]string{
		key("networksetup", "-listallhardwareports"): portsOutput,
		key("ifconfig", "en5"):                       "status: active",
	}, map[string]error{
		key("ifconfig", "en0"): errors.New("no en0"),
	})
	iface, svc, err := d.Detect(context.Background(), "en5", "AX88179B")
	if err != nil || iface != "en5" || svc != "AX88179B" {
		t.Fatalf("both overrides = %q %q %v", iface, svc, err)
	}
	if len(fr.calls) != 0 {
		t.Fatalf("both overrides should not run commands: %v", fr.calls)
	}
	iface, svc, err = d.Detect(context.Background(), "en5", "")
	if err != nil || iface != "en5" || svc != "USB 10/100/1000 LAN" {
		t.Fatalf("iface override = %q %q %v", iface, svc, err)
	}
	iface, svc, err = d.Detect(context.Background(), "", "Thunderbolt Ethernet")
	if err != nil || iface != "en7" || svc != "Thunderbolt Ethernet" {
		t.Fatalf("service override = %q %q %v", iface, svc, err)
	}
}

func TestSnapshotDHCPAndManual(t *testing.T) {
	d, _ := newDarwin(map[string]string{
		key("networksetup", "-getinfo", "USB LAN"): `DHCP Configuration
IP address: 192.168.31.100
Subnet mask: 255.255.255.0
Router: 192.168.31.1
`,
		key("networksetup", "-getinfo", "Manual LAN"): `Manual Configuration
IP address: 10.0.0.5
Subnet mask: 255.255.0.0
Router: 10.0.0.1
`,
	}, nil)
	snap, err := d.Snapshot(context.Background(), "USB LAN")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Mode != "dhcp" || snap.Service != "USB LAN" {
		t.Fatalf("dhcp snap = %+v", snap)
	}
	snap2, err := d.Snapshot(context.Background(), "Manual LAN")
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Mode != "manual" || snap2.IP != "10.0.0.5" || snap2.Mask != "255.255.0.0" || snap2.Router != "10.0.0.1" {
		t.Fatalf("manual snap = %+v", snap2)
	}
}

func TestApplyCommands(t *testing.T) {
	d, fr := newDarwin(map[string]string{}, nil)
	err := d.Apply(context.Background(), "en5", "USB LAN", ServerIP, Mask, RouterIP)
	if err != nil {
		t.Fatal(err)
	}
	want := []call{
		{"networksetup", []string{"-setmanual", "USB LAN", "192.168.31.100", "255.255.255.0", "192.168.31.1"}},
		{"ifconfig", []string{"en5", "inet", "192.168.31.100", "netmask", "255.255.255.0", "up"}},
	}
	if !reflect.DeepEqual(fr.calls, want) {
		t.Fatalf("calls = %v, want %v", fr.calls, want)
	}
}

func TestRestoreDHCPAndManual(t *testing.T) {
	d, fr := newDarwin(map[string]string{}, nil)
	if err := d.Restore(context.Background(), "en5", Snapshot{Service: "USB LAN", Mode: "dhcp"}); err != nil {
		t.Fatal(err)
	}
	if len(fr.calls) != 1 || fr.calls[0].name != "networksetup" || strings.Join(fr.calls[0].args, " ") != "-setdhcp USB LAN" {
		t.Fatalf("dhcp restore calls = %v", fr.calls)
	}
	d2, fr2 := newDarwin(map[string]string{}, nil)
	snap := Snapshot{Service: "USB LAN", Mode: "manual", IP: "10.0.0.5", Mask: "255.255.0.0", Router: "10.0.0.1"}
	if err := d2.Restore(context.Background(), "en5", snap); err != nil {
		t.Fatal(err)
	}
	if len(fr2.calls) != 1 || strings.Join(fr2.calls[0].args, " ") != "-setmanual USB LAN 10.0.0.5 255.255.0.0 10.0.0.1" {
		t.Fatalf("manual restore calls = %v", fr2.calls)
	}
}

func TestRestoreFailureSurfacesError(t *testing.T) {
	d, _ := newDarwin(map[string]string{}, map[string]error{
		key("networksetup", "-setdhcp", "USB LAN"): errors.New("networksetup failed"),
	})
	err := d.Restore(context.Background(), "en5", Snapshot{Service: "USB LAN", Mode: "dhcp"})
	if err == nil || !strings.Contains(err.Error(), "networksetup failed") {
		t.Fatalf("err = %v", err)
	}
	cmds := ManualCommands(Snapshot{Service: "USB 10/100/1000 LAN", Mode: "dhcp"})
	if len(cmds) != 1 || cmds[0] != "networksetup -setdhcp 'USB 10/100/1000 LAN'" {
		t.Fatalf("manual commands = %v", cmds)
	}
	cmds = ManualCommands(Snapshot{Service: "USB LAN's #1", Mode: "manual", IP: "10.0.0.5", Mask: "255.255.0.0", Router: "10.0.0.1"})
	if len(cmds) != 1 || cmds[0] != "networksetup -setmanual 'USB LAN'\\''s #1' 10.0.0.5 255.255.0.0 10.0.0.1" {
		t.Fatalf("manual commands = %v", cmds)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"":                    "''",
		"en5":                 "en5",
		"USB 10/100/1000 LAN": "'USB 10/100/1000 LAN'",
		"a'b":                 "'a'\\''b'",
		"/Users/x/y":          "/Users/x/y",
	}
	for in, want := range cases {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConflicts(t *testing.T) {
	ifconfigOutput := `lo0: flags=8049
	inet 127.0.0.1 netmask 0xff000000
en0: flags=8863
	inet 192.168.31.50 netmask 0xffffff00
en5: flags=8863
	inet 192.168.31.100 netmask 0xffffff00
`
	d, _ := newDarwin(map[string]string{
		key("ifconfig", "-a"): ifconfigOutput,
	}, nil)
	got, err := d.Conflicts(context.Background(), "en5")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"en0"}) {
		t.Fatalf("conflicts = %v", got)
	}
}

func TestSnapshotRejectsUnknownMode(t *testing.T) {
	d, _ := newDarwin(map[string]string{
		key("networksetup", "-getinfo", "USB LAN"): "IP address: 10.0.0.2\nSubnet mask: 255.255.255.0\n",
	}, nil)
	if _, err := d.Snapshot(context.Background(), "USB LAN"); err == nil {
		t.Fatal("snapshot without a DHCP/Manual header was accepted")
	}
}
