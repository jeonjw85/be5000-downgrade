package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/dhcp"
	"github.com/jeonjw85/be5000-downgrade/internal/firmware"
	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
	"github.com/jeonjw85/be5000-downgrade/internal/tftp"
)

type fakeDHCPServer struct {
	started int
	stopped int
}

func (f *fakeDHCPServer) Start(ctx context.Context) error {
	f.started++
	return nil
}
func (f *fakeDHCPServer) Stop() error {
	f.stopped++
	return nil
}

func baseRuntime(out, errOut *bytes.Buffer) (Runtime, *fakeNet, *fakeDHCPServer) {
	fn := &fakeNet{iface: "en5", service: "USB LAN"}
	ds := &fakeDHCPServer{}
	rt := Runtime{
		GOOS:            "darwin",
		EUID:            0,
		Net:             fn,
		Cmd:             syscmd.Exec{},
		Getenv:          func(string) string { return "" },
		Out:             out,
		ErrOut:          errOut,
		StdinIsTerminal: func() bool { return true },
		EnsureFirmware: func(ctx context.Context, b firmware.Build, localPath string) (string, error) {
			return "/fw/" + b.Role, nil
		},
		NewDHCP: func(ctx context.Context, mode string, cfg dhcp.Config, cmd syscmd.Runner) (dhcp.Server, error) {
			return ds, nil
		},
		WaitEnter:  func(ctx context.Context) error { return nil },
		XmirLocate: func(explicit, cwd string) (string, error) { return "/x/xmir-patcher", nil },
		XmirRun:    func(ctx context.Context, dir string) error { return nil },
		Cwd:        func() (string, error) { return "/work", nil },
		Wait:       func(ctx context.Context, d time.Duration) error { return nil },
	}
	return rt, fn, ds
}

func TestRunHelpAndVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, _ := baseRuntime(&out, &errOut)
	if code := Run(context.Background(), []string{"--help"}, rt); code != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("help code=%d out=%q", code, out.String())
	}
	out.Reset()
	if code := Run(context.Background(), []string{"--version"}, rt); code != 0 || !strings.Contains(out.String(), "be5000-downgrade dev") {
		t.Fatalf("version code=%d out=%q", code, out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := Run(context.Background(), []string{"--bogus"}, rt); code != 2 || !strings.Contains(errOut.String(), "Invalid argument") {
		t.Fatalf("bad flag code=%d err=%q", code, errOut.String())
	}
	if fn.detectCalls != 0 || fn.applyCalls != 0 {
		t.Fatalf("network touched by help/version/bad flag: %+v", fn)
	}
}

func TestRunRejectsNonDarwinAndNonRoot(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, _ := baseRuntime(&out, &errOut)
	rt.GOOS = "linux"
	if code := Run(context.Background(), []string{"--lang", "en"}, rt); code != 1 || !strings.Contains(errOut.String(), "macOS") {
		t.Fatalf("linux code=%d err=%q", code, errOut.String())
	}
	if fn.detectCalls != 0 || fn.applyCalls != 0 {
		t.Fatalf("network touched on non-darwin: %+v", fn)
	}
	out.Reset()
	errOut.Reset()
	rt, fn, _ = baseRuntime(&out, &errOut)
	rt.EUID = 1000
	if code := Run(context.Background(), []string{"--lang", "en"}, rt); code != 1 || !strings.Contains(errOut.String(), "root") {
		t.Fatalf("non-root code=%d err=%q", code, errOut.String())
	}
	if fn.detectCalls != 0 || fn.applyCalls != 0 {
		t.Fatalf("network touched on non-root: %+v", fn)
	}
}

func TestRunFirmwareFailureSkipsNetwork(t *testing.T) {
	cases := []struct {
		name string
		args []string
		fail string
	}{
		{"all break fail", []string{"--lang", "en"}, "break"},
		{"all target fail", []string{"--lang", "en"}, "target"},
		{"stage3 target fail", []string{"--lang", "en", "--stage", "3"}, "target"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			rt, fn, _ := baseRuntime(&out, &errOut)
			rt.EnsureFirmware = func(ctx context.Context, b firmware.Build, localPath string) (string, error) {
				if b.Role == tc.fail {
					return "", errors.New("hash mismatch")
				}
				return "/fw/" + b.Role, nil
			}
			if code := Run(context.Background(), tc.args, rt); code != 1 {
				t.Fatalf("code = %d, out=%q err=%q", code, out.String(), errOut.String())
			}
			if !strings.Contains(errOut.String(), "hash mismatch") {
				t.Fatalf("missing firmware error: %q", errOut.String())
			}
			if fn.detectCalls != 0 || fn.snapshotCalls != 0 || fn.applyCalls != 0 || fn.restoreCalls != 0 {
				t.Fatalf("network touched after firmware failure: %+v", fn)
			}
		})
	}
}

func TestRunRestoresNetworkOnError(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, ds := baseRuntime(&out, &errOut)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt.NewTFTP = func(cfg tftp.Config) (*tftp.Server, error) {
		cfg.Events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
		cfg.Addr = "127.0.0.1:0"
		return tftp.New(cfg), nil
	}
	rt.CheckReady = func(ctx context.Context) bool { return false }
	rt.Wait = func(ctx context.Context, d time.Duration) error {
		cancel()
		return context.Canceled
	}
	code := Run(ctx, []string{"--lang", "en", "--stage", "3"}, rt)
	if code != 1 {
		t.Fatalf("code = %d out=%q err=%q", code, out.String(), errOut.String())
	}
	if fn.applyCalls != 1 || fn.restoreCalls != 1 {
		t.Fatalf("apply=%d restore=%d", fn.applyCalls, fn.restoreCalls)
	}
	if ds.started != 1 || ds.stopped != 1 {
		t.Fatalf("dhcp started=%d stopped=%d", ds.started, ds.stopped)
	}
}

func TestRunXmirFailureRestoresNetwork(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, _ := baseRuntime(&out, &errOut)
	rt.CheckReady = func(ctx context.Context) bool { return true }
	rt.EnsureFirmware = func(ctx context.Context, b firmware.Build, localPath string) (string, error) {
		t.Fatal("firmware should not be resolved for --stage xmir")
		return "", nil
	}
	rt.XmirRun = func(ctx context.Context, dir string) error { return errors.New("xmir exploded") }
	code := Run(context.Background(), []string{"--lang", "en", "--stage", "xmir"}, rt)
	if code != 1 {
		t.Fatalf("code = %d out=%q err=%q", code, out.String(), errOut.String())
	}
	combined := out.String() + errOut.String()
	if !strings.Contains(combined, "xmir exploded") {
		t.Fatalf("missing xmir error: %q", combined)
	}
	if !strings.Contains(combined, "xmir-patcher step failed") || strings.Contains(combined, "already succeeded") {
		t.Fatalf("bad standalone xmir failure message: %q", combined)
	}
	if fn.applyCalls != 1 || fn.restoreCalls != 1 {
		t.Fatalf("apply=%d restore=%d", fn.applyCalls, fn.restoreCalls)
	}

	var out2, errOut2 bytes.Buffer
	rt2, fn2, _ := baseRuntime(&out2, &errOut2)
	rt2.CheckReady = func(ctx context.Context) bool { return true }
	rt2.XmirLocate = func(explicit, cwd string) (string, error) { return "", errors.New("not found git clone") }
	xmirRuns := 0
	rt2.XmirRun = func(ctx context.Context, dir string) error { xmirRuns++; return nil }
	if code := Run(context.Background(), []string{"--lang", "en", "--stage", "xmir"}, rt2); code != 1 {
		t.Fatalf("locate-fail code = %d", code)
	}
	if xmirRuns != 0 {
		t.Fatalf("XmirRun called after locate failure")
	}
	if fn2.applyCalls != 1 || fn2.restoreCalls != 1 {
		t.Fatalf("locate-fail apply=%d restore=%d", fn2.applyCalls, fn2.restoreCalls)
	}
}

func TestRunXmirSuccess(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, _ := baseRuntime(&out, &errOut)
	rt.CheckReady = func(ctx context.Context) bool { return true }
	dirs := []string{}
	rt.XmirRun = func(ctx context.Context, dir string) error { dirs = append(dirs, dir); return nil }
	code := Run(context.Background(), []string{"--lang", "en", "--stage", "xmir"}, rt)
	if code != 0 {
		t.Fatalf("code = %d out=%q err=%q", code, out.String(), errOut.String())
	}
	if len(dirs) != 1 || dirs[0] != "/x/xmir-patcher" {
		t.Fatalf("xmir dirs = %v", dirs)
	}
	if fn.applyCalls != 1 || fn.restoreCalls != 1 {
		t.Fatalf("apply=%d restore=%d", fn.applyCalls, fn.restoreCalls)
	}
}

func TestRunDoctor(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, _ := baseRuntime(&out, &errOut)
	rt.CheckPorts = func() []string { return nil }
	code := Run(context.Background(), []string{"doctor", "--lang", "en"}, rt)
	if code != 0 {
		t.Fatalf("doctor code = %d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "[OK]") || fn.applyCalls != 0 || fn.detectCalls != 1 {
		t.Fatalf("doctor out=%q fn=%+v", out.String(), fn)
	}
	out.Reset()
	rt.CheckPorts = func() []string { return []string{"69"} }
	code = Run(context.Background(), []string{"doctor", "--lang", "en"}, rt)
	if code != 1 || fn.applyCalls != 0 {
		t.Fatalf("doctor busy code=%d apply=%d out=%q", code, fn.applyCalls, out.String())
	}
}

type fakeCmd struct {
	versionOut string
}

func (f *fakeCmd) Run(ctx context.Context, dir, name string, args ...string) ([]byte, []byte, error) {
	return []byte(f.versionOut), nil, nil
}
func (f *fakeCmd) RunInteractive(ctx context.Context, dir string, env []string, name string, args ...string) error {
	return nil
}
func (f *fakeCmd) StartBackground(ctx context.Context, dir, name string, args ...string) (syscmd.Process, error) {
	return nil, nil
}

func TestRunDoctorXmirChecksPython(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    int
	}{
		{"Python 3.11.4\n", 0},
		{"Python 3.7.9\n", 1},
	} {
		var out, errOut bytes.Buffer
		rt, _, _ := baseRuntime(&out, &errOut)
		rt.Cmd = &fakeCmd{versionOut: tc.version}
		rt.CheckPorts = func() []string { return nil }
		code := Run(context.Background(), []string{"doctor", "--lang", "en", "--stage", "xmir", "--xmir-dir", "/x/xmir"}, rt)
		if code != tc.want {
			t.Fatalf("python %q: code=%d want=%d out=%q err=%q", tc.version, code, tc.want, out.String(), errOut.String())
		}
	}
}

func TestRunXmirFailurePrintsHintAndManualCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, _, _ := baseRuntime(&out, &errOut)
	rt.CheckReady = func(ctx context.Context) bool { return true }
	rt.XmirRun = func(ctx context.Context, dir string) error { return errors.New("connect failed") }
	code := Run(context.Background(), []string{"--lang", "en", "--stage", "xmir", "--xmir-dir", "/x/xmir-patcher"}, rt)
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	combined := out.String() + errOut.String()
	for _, want := range []string{"http://192.168.31.1", "cd /x/xmir-patcher && venv/bin/python connect.py", "cd /x/xmir-patcher && venv/bin/python install_ssh.py", "connect failed", "xmir-patcher step failed"} {
		if !strings.Contains(combined, want) {
			t.Fatalf("missing %q in output:\n%s", want, combined)
		}
	}
	if strings.Contains(combined, "already succeeded") {
		t.Fatalf("standalone xmir failure should not claim stages 1-3 succeeded:\n%s", combined)
	}
}

func TestRunAllWithXmirStage1FailureDoesNotClaimDowngradeDone(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, _, _ := baseRuntime(&out, &errOut)
	rt.NewTFTP = func(cfg tftp.Config) (*tftp.Server, error) {
		cfg.Events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
		cfg.Addr = "127.0.0.1:0"
		return tftp.New(cfg), nil
	}
	rt.Wait = func(ctx context.Context, d time.Duration) error { return errors.New("countdown failed") }
	code := Run(context.Background(), []string{"--lang", "en", "--with-xmir"}, rt)
	if code != 1 {
		t.Fatalf("code = %d out=%q err=%q", code, out.String(), errOut.String())
	}
	combined := out.String() + errOut.String()
	if strings.Contains(combined, "already succeeded") {
		t.Fatalf("stage1 failure claimed downgrade succeeded:\n%s", combined)
	}
}

func TestRunAllWithXmirFailureShowsDowngradeDoneAndManual(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, _, _ := baseRuntime(&out, &errOut)
	events := []tftp.Event{
		{Kind: tftp.EventDone, Stage: 1},
		{Kind: tftp.EventDone, Stage: 2},
		{Kind: tftp.EventDone, Stage: 3},
	}
	rt.NewTFTP = func(cfg tftp.Config) (*tftp.Server, error) {
		for _, ev := range events {
			cfg.Events <- ev
		}
		cfg.Addr = "127.0.0.1:0"
		return tftp.New(cfg), nil
	}
	rt.CheckReady = func(ctx context.Context) bool { return true }
	rt.XmirRun = func(ctx context.Context, dir string) error { return errors.New("ssh install failed") }
	code := Run(context.Background(), []string{"--lang", "en", "--with-xmir"}, rt)
	if code != 1 {
		t.Fatalf("code = %d out=%q err=%q", code, out.String(), errOut.String())
	}
	combined := out.String() + errOut.String()
	for _, want := range []string{"already succeeded", "ssh install failed", "venv/bin/python connect.py"} {
		if !strings.Contains(combined, want) {
			t.Fatalf("missing %q:\n%s", want, combined)
		}
	}
}

func TestRunRestoreFailurePrintsQuotedManualCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, fn, _ := baseRuntime(&out, &errOut)
	rt.CheckReady = func(ctx context.Context) bool { return true }
	rt.XmirRun = func(ctx context.Context, dir string) error { return errors.New("xmir failed") }
	fn.restoreErr = errors.New("restore failed")
	if code := Run(context.Background(), []string{"--lang", "en", "--stage", "xmir"}, rt); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errOut.String(), "networksetup -setdhcp 'USB LAN'") {
		t.Fatalf("manual restore command not quoted:\n%s", errOut.String())
	}
}

func TestRunProviderInitializedBeforeServe(t *testing.T) {
	var out, errOut bytes.Buffer
	rt, _, _ := baseRuntime(&out, &errOut)
	var got tftp.Source
	rt.NewTFTP = func(cfg tftp.Config) (*tftp.Server, error) {
		got = cfg.Provider()
		cfg.Events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
		cfg.Addr = "127.0.0.1:0"
		return tftp.New(cfg), nil
	}
	rt.Wait = func(ctx context.Context, d time.Duration) error { return errors.New("stop after check") }
	code := Run(context.Background(), []string{"--lang", "en", "--stage", "1"}, rt)
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	if got.Stage != 1 || got.Path != "/fw/break" {
		t.Fatalf("initial provider source = %+v, want stage 1 /fw/break", got)
	}
}
