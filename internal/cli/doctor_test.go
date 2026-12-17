package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/netconfig"
)

type fakeNet struct {
	iface, service string
	detectErr      error
	conflicts      []string
	conflictErr    error
	detectCalls    int
	snapshotCalls  int
	applyCalls     int
	restoreCalls   int
	applyErr       error
	restoreErr     error
	lastSnap       netconfig.Snapshot
}

func (f *fakeNet) Detect(ctx context.Context, iface, service string) (string, string, error) {
	f.detectCalls++
	return f.iface, f.service, f.detectErr
}
func (f *fakeNet) Snapshot(ctx context.Context, service string) (netconfig.Snapshot, error) {
	f.snapshotCalls++
	return netconfig.Snapshot{Service: service, Mode: "dhcp"}, nil
}
func (f *fakeNet) Apply(ctx context.Context, iface, service, ip, mask, router string) error {
	f.applyCalls++
	return f.applyErr
}
func (f *fakeNet) Restore(ctx context.Context, iface string, snap netconfig.Snapshot) error {
	f.restoreCalls++
	f.lastSnap = snap
	return f.restoreErr
}
func (f *fakeNet) Conflicts(ctx context.Context, iface string) ([]string, error) {
	return f.conflicts, f.conflictErr
}

func doctorDeps(out *bytes.Buffer) (DoctorDeps, *fakeNet, *[]string) {
	fn := &fakeNet{iface: "en5", service: "USB LAN"}
	roles := &[]string{}
	return DoctorDeps{
		GOOS: "darwin",
		EUID: 0,
		Net:  fn,
		EnsureFirmware: func(ctx context.Context, role string) error {
			*roles = append(*roles, role)
			return nil
		},
		CheckXmir:  func(ctx context.Context, dir string) error { return nil },
		CheckPorts: func() []string { return nil },
		Out:        out,
		Lang:       i18n.LangEn,
	}, fn, roles
}

func TestDoctorAllOK(t *testing.T) {
	var out bytes.Buffer
	deps, fn, roles := doctorDeps(&out)
	xmirChecked := 0
	deps.CheckXmir = func(ctx context.Context, dir string) error { xmirChecked++; return nil }
	cfg := Config{Stage: "all", WithXmir: true}
	if !Doctor(context.Background(), cfg, deps) {
		t.Fatalf("Doctor = false:\n%s", out.String())
	}
	if fn.detectCalls != 1 {
		t.Fatalf("detectCalls = %d", fn.detectCalls)
	}
	if len(*roles) != 2 || (*roles)[0] != "break" || (*roles)[1] != "target" {
		t.Fatalf("roles = %v", *roles)
	}
	if xmirChecked != 1 {
		t.Fatalf("xmirChecked = %d", xmirChecked)
	}
	if !strings.Contains(out.String(), "[OK]") {
		t.Fatalf("missing OK output:\n%s", out.String())
	}
}

func TestDoctorFailures(t *testing.T) {
	base := func() (DoctorDeps, *bytes.Buffer, *fakeNet) {
		var out bytes.Buffer
		deps, fn, _ := doctorDeps(&out)
		return deps, &out, fn
	}
	// non-darwin
	d, _, _ := base()
	d.GOOS = "linux"
	if Doctor(context.Background(), Config{Stage: "all"}, d) {
		t.Fatal("linux passed")
	}
	// non-root
	d, _, _ = base()
	d.EUID = 1000
	if Doctor(context.Background(), Config{Stage: "all"}, d) {
		t.Fatal("non-root passed")
	}
	// detect error
	d, _, fn := base()
	fn.detectErr = errors.New("no iface")
	if Doctor(context.Background(), Config{Stage: "all"}, d) {
		t.Fatal("detect error passed")
	}
	// conflicts are warnings only
	d, out, fn := base()
	fn.conflicts = []string{"en0"}
	if !Doctor(context.Background(), Config{Stage: "1"}, d) {
		t.Fatalf("conflict should warn only:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "[WARN]") {
		t.Fatalf("missing WARN:\n%s", out.String())
	}
	// firmware error
	d, _, _ = base()
	d.EnsureFirmware = func(ctx context.Context, role string) error { return errors.New("hash mismatch") }
	if Doctor(context.Background(), Config{Stage: "all"}, d) {
		t.Fatal("firmware error passed")
	}
	// xmir error
	d, _, _ = base()
	d.CheckXmir = func(ctx context.Context, dir string) error { return errors.New("missing xmir") }
	if Doctor(context.Background(), Config{Stage: "xmir"}, d) {
		t.Fatal("xmir error passed")
	}
	// busy ports
	d, _, _ = base()
	d.CheckPorts = func() []string { return []string{"69"} }
	if Doctor(context.Background(), Config{Stage: "all"}, d) {
		t.Fatal("busy port passed")
	}
}

func TestDoctorXmirOnlyChecksXmir(t *testing.T) {
	var out bytes.Buffer
	deps, _, roles := doctorDeps(&out)
	xmirChecked := 0
	deps.CheckXmir = func(ctx context.Context, dir string) error { xmirChecked++; return nil }
	portsChecked := 0
	deps.CheckPorts = func() []string { portsChecked++; return []string{"69"} }
	if !Doctor(context.Background(), Config{Stage: "xmir"}, deps) {
		t.Fatalf("Doctor = false:\n%s", out.String())
	}
	if portsChecked != 0 {
		t.Fatalf("ports checked for xmir-only mode")
	}
	if len(*roles) != 0 {
		t.Fatalf("firmware checked for xmir stage: %v", *roles)
	}
	if xmirChecked != 1 {
		t.Fatalf("xmirChecked = %d", xmirChecked)
	}

	// --with-xmir adds xmir check to the all-stage checks.
	var out2 bytes.Buffer
	deps2, _, _ := doctorDeps(&out2)
	called := 0
	deps2.CheckXmir = func(ctx context.Context, dir string) error { called++; return nil }
	if !Doctor(context.Background(), Config{Stage: "all", WithXmir: true}, deps2) || called != 1 {
		t.Fatalf("with-xmir doctor called=%d\n%s", called, out2.String())
	}
}
