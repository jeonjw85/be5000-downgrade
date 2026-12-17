package xmir

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
)

const (
	DefaultSSHAddr = "192.168.31.1:22"
	DefaultAddr    = "192.168.31.1:80"
)

var requiredFiles = []string{"connect.py", "install_ssh.py", "requirements.txt"}

type Runner struct {
	Cmd             syscmd.Runner
	LookupPath      func(string) (string, error)
	FileExists      func(string) bool
	StdinIsTerminal func() bool
	Dial            func(network, address string, timeout time.Duration) (net.Conn, error)
	Lang            i18n.Lang
	Out             io.Writer
}

func (r *Runner) lang() i18n.Lang {
	if r != nil && r.Lang != "" {
		return r.Lang
	}
	return i18n.LangEn
}

func normLang(lang i18n.Lang) i18n.Lang {
	if lang == "" {
		return i18n.LangEn
	}
	return lang
}

func checkXmirDir(dir string, lang i18n.Lang) error {
	lang = normLang(lang)
	info, err := os.Stat(dir)
	if err != nil {
		return errors.New(lang.T("xmir.notFoundAt", dir))
	}
	if !info.IsDir() {
		return errors.New(lang.T("xmir.notDir", dir))
	}
	for _, f := range requiredFiles {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return errors.New(lang.T("xmir.missingFile", dir, f))
		}
	}
	return nil
}

// Locate finds xmir-patcher in explicit, ./xmir-patcher, or ../xmir-patcher.
// Errors are rendered in English; use LocateLang for localized errors.
func Locate(explicit, cwd string) (string, error) {
	return LocateLang(explicit, cwd, i18n.LangEn)
}

// LocateLang is Locate with localized error messages.
func LocateLang(explicit, cwd string, lang i18n.Lang) (string, error) {
	lang = normLang(lang)
	if explicit != "" {
		if err := checkXmirDir(explicit, lang); err != nil {
			return "", err
		}
		return explicit, nil
	}
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	seen := map[string]bool{}
	for _, cand := range []string{filepath.Join(cwd, "xmir-patcher"), filepath.Join(filepath.Dir(cwd), "xmir-patcher")} {
		if seen[cand] {
			continue
		}
		seen[cand] = true
		info, err := os.Stat(cand)
		if err != nil || !info.IsDir() {
			continue
		}
		if err := checkXmirDir(cand, lang); err != nil {
			return "", err
		}
		return cand, nil
	}
	return "", errors.New(lang.T("xmir.notFound"))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

var pyVersionRe = regexp.MustCompile(`Python\s+(\d+)\.(\d+)(?:\.(\d+))?`)

// FindPython3 locates python3 and checks that it is version 3.8 or newer.
// It returns the executable path.
func FindPython3(ctx context.Context, cmd syscmd.Runner, lookup func(string) (string, error), lang i18n.Lang) (string, error) {
	lang = normLang(lang)
	if cmd == nil {
		return "", errors.New(lang.T("xmir.nilCommandRunner"))
	}
	if lookup == nil {
		lookup = exec.LookPath
	}
	python3, err := lookup("python3")
	if err != nil || python3 == "" {
		return "", errors.New(lang.T("xmir.pythonMissing"))
	}
	out, stderr, err := cmd.Run(ctx, "", python3, "--version")
	if err != nil {
		return "", fmt.Errorf("%s: %w (%s)", lang.T("xmir.pythonMissing"), err, strings.TrimSpace(string(stderr)))
	}
	verText := strings.TrimSpace(string(out))
	if verText == "" {
		verText = strings.TrimSpace(string(stderr))
	}
	m := pyVersionRe.FindStringSubmatch(verText)
	if m == nil {
		return "", errors.New(lang.T("xmir.pythonParse", verText))
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 3 || (major == 3 && minor < 8) {
		return "", errors.New(lang.T("xmir.pythonOld", verText))
	}
	return python3, nil
}

func (r *Runner) EnsureVenv(ctx context.Context, dir string) error {
	exists := r.FileExists
	if exists == nil {
		exists = fileExists
	}
	venvPython := filepath.Join("venv", "bin", "python")
	if exists(filepath.Join(dir, venvPython)) {
		return nil
	}
	if r.Cmd == nil {
		return errors.New(r.lang().T("xmir.nilCommandRunner"))
	}
	lookup := r.LookupPath
	if lookup == nil {
		lookup = exec.LookPath
	}
	python3, err := FindPython3(ctx, r.Cmd, lookup, r.lang())
	if err != nil {
		return err
	}
	if r.Out != nil {
		fmt.Fprintln(r.Out, r.lang().T("xmir.venvPrepare"))
	}
	if err := r.Cmd.RunInteractive(ctx, dir, nil, python3, "-m", "venv", "venv"); err != nil {
		return errors.New(r.lang().T("xmir.venvCreate", err))
	}
	if err := r.Cmd.RunInteractive(ctx, dir, nil, venvPython, "-m", "pip", "install", "-r", "requirements.txt"); err != nil {
		return errors.New(r.lang().T("xmir.installReq", err))
	}
	return nil
}

func (r *Runner) Run(ctx context.Context, dir string) error {
	lang := r.lang()
	if r.StdinIsTerminal == nil || !r.StdinIsTerminal() {
		return errors.New(lang.T("xmir.notTTY"))
	}
	if r.Cmd == nil {
		return errors.New(lang.T("xmir.nilCommandRunner"))
	}
	if err := r.EnsureVenv(ctx, dir); err != nil {
		return err
	}
	venvPython := filepath.Join("venv", "bin", "python")
	if r.Out != nil {
		fmt.Fprintln(r.Out, lang.T("xmir.connect"))
	}
	if err := r.Cmd.RunInteractive(ctx, dir, nil, venvPython, "connect.py"); err != nil {
		return errors.New(lang.T("xmir.connectFailed", err))
	}
	if r.Out != nil {
		fmt.Fprintln(r.Out, lang.T("xmir.installSSH"))
	}
	if err := r.Cmd.RunInteractive(ctx, dir, nil, venvPython, "install_ssh.py"); err != nil {
		return errors.New(lang.T("xmir.installSSHFailed", err))
	}
	if err := r.VerifySSH(ctx, DefaultSSHAddr); err != nil {
		return errors.New(lang.T("xmir.sshCheckFailed", err))
	}
	if r.Out != nil {
		fmt.Fprintln(r.Out, lang.T("xmir.sshOK"))
	}
	return nil
}

func (r *Runner) VerifySSH(ctx context.Context, addr string) error {
	lang := r.lang()
	if r.Dial == nil {
		return errors.New(lang.T("xmir.nilDialer"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	timeout := 2 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem < timeout {
			timeout = rem
		}
	}
	if timeout <= 0 {
		return context.DeadlineExceeded
	}
	conn, err := r.Dial("tcp", addr, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetReadDeadline(deadline)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New(lang.T("xmir.readBannerFailed", err))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasPrefix(line, "SSH-") {
		return errors.New(lang.T("xmir.unexpectedBanner", strings.TrimSpace(line)))
	}
	return nil
}
