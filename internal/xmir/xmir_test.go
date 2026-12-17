package xmir

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
)

type icall struct {
	dir  string
	name string
	args []string
}

type fakeRunner struct {
	calls      []icall
	runCalls   []icall
	versionOut string
	interErr   map[string]error
}

func (f *fakeRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, []byte, error) {
	f.runCalls = append(f.runCalls, icall{dir, name, append([]string(nil), args...)})
	return []byte(f.versionOut), nil, nil
}
func (f *fakeRunner) RunInteractive(ctx context.Context, dir string, env []string, name string, args ...string) error {
	f.calls = append(f.calls, icall{dir, name, append([]string(nil), args...)})
	if f.interErr != nil {
		for _, a := range args {
			if err, ok := f.interErr[a]; ok {
				return err
			}
		}
	}
	return nil
}
func (f *fakeRunner) StartBackground(ctx context.Context, dir, name string, args ...string) (syscmd.Process, error) {
	return nil, nil
}

func makeXmirDir(t *testing.T, dir string, files ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocateOrderAndRequiredFiles(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "work", "proj")
	explicit := filepath.Join(root, "explicit")
	sibling := filepath.Join(root, "work", "xmir-patcher")
	local := filepath.Join(cwd, "xmir-patcher")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	req := []string{"connect.py", "install_ssh.py", "requirements.txt"}
	for _, d := range []string{explicit, sibling, local} {
		makeXmirDir(t, d, req...)
	}
	got, err := Locate("", cwd)
	if err != nil || got != local {
		t.Fatalf("local = %q %v", got, err)
	}
	if err := os.RemoveAll(local); err != nil {
		t.Fatal(err)
	}
	got, err = Locate("", cwd)
	if err != nil || got != sibling {
		t.Fatalf("sibling = %q %v", got, err)
	}
	got, err = Locate(explicit, cwd)
	if err != nil || got != explicit {
		t.Fatalf("explicit = %q %v", got, err)
	}
	broken := filepath.Join(root, "broken")
	makeXmirDir(t, broken, "connect.py")
	if _, err := Locate(broken, cwd); err == nil || !strings.Contains(err.Error(), "requirements.txt") && !strings.Contains(err.Error(), "install_ssh.py") {
		t.Fatalf("broken error = %v", err)
	}
	if _, err := Locate("", filepath.Join(root, "nowhere")); err == nil || !strings.Contains(err.Error(), "git clone https://github.com/openwrt-xiaomi/xmir-patcher") {
		t.Fatalf("missing error = %v", err)
	}
}

func TestEnsureVenvExistingSkipped(t *testing.T) {
	fr := &fakeRunner{}
	r := &Runner{Cmd: fr, FileExists: func(string) bool { return true }, StdinIsTerminal: func() bool { return true }}
	dir := t.TempDir()
	if err := r.EnsureVenv(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if len(fr.calls) != 0 || len(fr.runCalls) != 0 {
		t.Fatalf("commands ran for existing venv: %v %v", fr.calls, fr.runCalls)
	}
}

func TestEnsureVenvCreatesAndInstalls(t *testing.T) {
	fr := &fakeRunner{versionOut: "Python 3.11.4\n"}
	dir := "/x/xmir-patcher"
	r := &Runner{
		Cmd:             fr,
		LookupPath:      func(string) (string, error) { return "/usr/bin/python3", nil },
		FileExists:      func(string) bool { return false },
		StdinIsTerminal: func() bool { return true },
	}
	if err := r.EnsureVenv(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	want := []icall{
		{dir, "/usr/bin/python3", []string{"-m", "venv", "venv"}},
		{dir, "venv/bin/python", []string{"-m", "pip", "install", "-r", "requirements.txt"}},
	}
	if !reflect.DeepEqual(fr.calls, want) {
		t.Fatalf("calls = %v, want %v", fr.calls, want)
	}
	if len(fr.runCalls) != 1 || fr.runCalls[0].name != "/usr/bin/python3" || !reflect.DeepEqual(fr.runCalls[0].args, []string{"--version"}) {
		t.Fatalf("runCalls = %v", fr.runCalls)
	}

	old := &fakeRunner{versionOut: "Python 3.7.9\n"}
	r.Cmd = old
	if err := r.EnsureVenv(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "3.8") {
		t.Fatalf("old python error = %v", err)
	}

	missing := &Runner{Cmd: fr, LookupPath: func(string) (string, error) { return "", errors.New("not found") }, FileExists: func(string) bool { return false }}
	if err := missing.EnsureVenv(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "python3") {
		t.Fatalf("missing python error = %v", err)
	}
}

func TestRunRequiresTTY(t *testing.T) {
	fr := &fakeRunner{}
	r := &Runner{Cmd: fr, FileExists: func(string) bool { return true }, StdinIsTerminal: func() bool { return false }}
	if err := r.Run(context.Background(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "TTY") {
		t.Fatalf("err = %v", err)
	}
	if len(fr.calls) != 0 {
		t.Fatalf("commands ran without TTY: %v", fr.calls)
	}
}

func TestRunOrderAndInstallSkippedOnConnectFailure(t *testing.T) {
	dir := "/x/xmir-patcher"
	fr := &fakeRunner{}
	dialCalled := 0
	r := &Runner{
		Cmd:             fr,
		FileExists:      func(string) bool { return true },
		StdinIsTerminal: func() bool { return true },
		Dial: func(network, address string, timeout time.Duration) (net.Conn, error) {
			dialCalled++
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				_, _ = server.Write([]byte("SSH-2.0-test\r\n"))
			}()
			return client, nil
		},
	}
	if err := r.Run(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if len(fr.calls) != 2 || !reflect.DeepEqual(fr.calls[0].args, []string{"connect.py"}) || !reflect.DeepEqual(fr.calls[1].args, []string{"install_ssh.py"}) || fr.calls[0].dir != dir {
		t.Fatalf("calls = %v", fr.calls)
	}
	if dialCalled != 1 {
		t.Fatalf("dialCalled = %d", dialCalled)
	}

	failFr := &fakeRunner{interErr: map[string]error{"connect.py": errors.New("exploit failed")}}
	dialCalled = 0
	r.Cmd = failFr
	if err := r.Run(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "exploit failed") {
		t.Fatalf("err = %v", err)
	}
	if len(failFr.calls) != 1 || !reflect.DeepEqual(failFr.calls[0].args, []string{"connect.py"}) {
		t.Fatalf("calls after connect failure = %v", failFr.calls)
	}
	if dialCalled != 0 {
		t.Fatalf("dial called after connect failure")
	}
}

func TestVerifySSHBanner(t *testing.T) {
	r := &Runner{Dial: func(network, address string, timeout time.Duration) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			_, _ = server.Write([]byte("SSH-2.0-OpenSSH\r\n"))
		}()
		return client, nil
	}}
	if err := r.VerifySSH(context.Background(), DefaultSSHAddr); err != nil {
		t.Fatal(err)
	}
	bad := &Runner{Dial: func(network, address string, timeout time.Duration) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			_, _ = server.Write([]byte("HTTP/1.1 200 OK\n"))
		}()
		return client, nil
	}}
	if err := bad.VerifySSH(context.Background(), DefaultSSHAddr); err == nil {
		t.Fatal("expected error for non-SSH banner")
	}
}

func TestLocateLangKorean(t *testing.T) {
	_, err := LocateLang("", t.TempDir(), i18n.LangKo)
	if err == nil || !strings.Contains(err.Error(), "찾지 못했습니다") || !strings.Contains(err.Error(), "git clone https://github.com/openwrt-xiaomi/xmir-patcher") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunMessagesLocalized(t *testing.T) {
	dir := "/x/xmir-patcher"
	fr := &fakeRunner{}
	var out bytes.Buffer
	r := &Runner{
		Cmd:             fr,
		Lang:            i18n.LangKo,
		Out:             &out,
		FileExists:      func(string) bool { return true },
		StdinIsTerminal: func() bool { return true },
		Dial: func(network, address string, timeout time.Duration) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				_, _ = server.Write([]byte("SSH-2.0-test\r\n"))
			}()
			return client, nil
		},
	}
	if err := r.Run(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"connect.py 실행 중", "install_ssh.py 실행 중", "SSH 접속 확인 완료"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in output:\n%s", want, got)
		}
	}
	noTTY := &Runner{StdinIsTerminal: func() bool { return false }, Lang: i18n.LangKo}
	if err := noTTY.Run(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "TTY") {
		t.Fatalf("notTTY error = %v", err)
	}
}

func TestVerifySSHRespectsContextDeadline(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { server.Close() })
	r := &Runner{Dial: func(network, address string, timeout time.Duration) (net.Conn, error) { return client, nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := r.VerifySSH(ctx, DefaultSSHAddr)
	if err == nil {
		t.Fatal("expected error")
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("VerifySSH ignored context deadline: took %v", time.Since(start))
	}
}
