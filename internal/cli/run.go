package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/dhcp"
	"github.com/jeonjw85/be5000-downgrade/internal/firmware"
	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/netconfig"
	"github.com/jeonjw85/be5000-downgrade/internal/runner"
	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
	"github.com/jeonjw85/be5000-downgrade/internal/tftp"
	"github.com/jeonjw85/be5000-downgrade/internal/ui"
	"github.com/jeonjw85/be5000-downgrade/internal/xmir"
)

type Runtime struct {
	GOOS            string
	EUID            int
	Net             netconfig.Configurator
	Cmd             syscmd.Runner
	Getenv          func(string) string
	HTTPClient      *http.Client
	StdinIsTerminal func() bool
	EnsureFirmware  func(ctx context.Context, b firmware.Build, localPath string) (string, error)
	NewDHCP         func(ctx context.Context, mode string, cfg dhcp.Config, cmd syscmd.Runner) (dhcp.Server, error)
	NewTFTP         func(cfg tftp.Config) (*tftp.Server, error)
	CheckReady      func(ctx context.Context) bool
	Wait            func(ctx context.Context, d time.Duration) error
	WaitEnter       func(ctx context.Context) error
	XmirLocate      func(explicit, cwd string) (string, error)
	XmirRun         func(ctx context.Context, dir string) error
	Cwd             func() (string, error)
	CheckPorts      func() []string
	Out             io.Writer
	ErrOut          io.Writer
}

func Run(ctx context.Context, args []string, rt Runtime) int {
	out := rt.Out
	if out == nil {
		out = os.Stdout
	}
	errOut := rt.ErrOut
	if errOut == nil {
		errOut = os.Stderr
	}
	getenv := rt.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg, err := Parse(args)
	lang := i18n.ResolveLang(cfg.Lang, getenv)
	if err != nil {
		fmt.Fprintf(errOut, "%s\n\n%s", lang.T("cli.badArgs", err.Error()), Usage(lang))
		return 2
	}
	if cfg.Help {
		fmt.Fprint(out, Usage(lang))
		return 0
	}
	if cfg.Version {
		fmt.Fprintf(out, "%s\n", lang.T("common.buildVersion", Version))
		return 0
	}
	stages, single, err := Stages(cfg)
	if err != nil {
		fmt.Fprintf(errOut, "%s\n", lang.T("cli.badArgs", err.Error()))
		return 2
	}
	goos := rt.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	ensureFW := func(ctx context.Context, b firmware.Build, localPath string) (string, error) {
		if rt.EnsureFirmware == nil {
			return "", errors.New(lang.T("common.firmwareResolverMissing"))
		}
		return rt.EnsureFirmware(ctx, b, localPath)
	}
	locate := rt.XmirLocate
	if locate == nil {
		locate = func(explicit, cwd string) (string, error) {
			return xmir.LocateLang(explicit, cwd, lang)
		}
	}
	cwd := func() string {
		if rt.Cwd != nil {
			if c, err := rt.Cwd(); err == nil {
				return c
			}
		}
		c, _ := os.Getwd()
		return c
	}

	if cfg.Doctor {
		deps := DoctorDeps{
			GOOS: goos,
			EUID: rt.EUID,
			Net:  rt.Net,
			EnsureFirmware: func(ctx context.Context, role string) error {
				b, ok := firmware.Builds[role]
				if !ok {
					return errors.New(lang.T("common.unknownRole", role))
				}
				local := cfg.BreakFW
				if role == "target" {
					local = cfg.TargetFW
				}
				_, err := ensureFW(ctx, b, local)
				return err
			},
			CheckXmir: func(ctx context.Context, dir string) error {
				if _, err := locate(dir, cwd()); err != nil {
					return err
				}
				cmdr := rt.Cmd
				if cmdr == nil {
					cmdr = syscmd.Exec{}
				}
				_, err := xmir.FindPython3(ctx, cmdr, exec.LookPath, lang)
				return err
			},
			CheckPorts: rt.CheckPorts,
			Out:        out,
			Lang:       lang,
		}
		if Doctor(ctx, cfg, deps) {
			return 0
		}
		return 1
	}
	if goos != "darwin" {
		fmt.Fprintln(errOut, lang.T("common.notDarwin"))
		return 1
	}
	if rt.EUID != 0 {
		fmt.Fprintf(errOut, "%s\n", lang.T("common.needRoot", "be5000-downgrade"))
		return 1
	}

	breakPath, targetPath := "", ""
	if needsBreak(stages) {
		p, err := ensureFW(ctx, firmware.Builds["break"], cfg.BreakFW)
		if err != nil {
			fmt.Fprintf(errOut, "%s\n", lang.T("firmware.verifyFail", "1.0.91", err))
			return 1
		}
		breakPath = p
	}
	if needsTarget(stages) {
		p, err := ensureFW(ctx, firmware.Builds["target"], cfg.TargetFW)
		if err != nil {
			fmt.Fprintf(errOut, "%s\n", lang.T("firmware.verifyFail", "1.0.53", err))
			return 1
		}
		targetPath = p
	}

	netc := rt.Net
	if d, ok := netc.(*netconfig.Darwin); ok && d.Lang == "" {
		cp := *d
		cp.Lang = lang
		netc = &cp
	}
	if netc == nil {
		fmt.Fprintln(errOut, lang.T("net.detectFailed"))
		return 1
	}
	iface, service, err := netc.Detect(ctx, cfg.Iface, cfg.Service)
	if err != nil {
		fmt.Fprintf(errOut, "%s\n%s\n", lang.T("net.detectFailed"), err.Error())
		return 1
	}
	if conflicts, cerr := netc.Conflicts(ctx, iface); cerr == nil {
		for _, c := range conflicts {
			fmt.Fprintf(errOut, "%s\n", lang.T("net.wifiConflict", c))
		}
	}
	snap, err := netc.Snapshot(ctx, service)
	if err != nil {
		fmt.Fprintf(errOut, "%v\n", err)
		return 1
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if err := netc.Restore(context.Background(), iface, snap); err != nil {
			fmt.Fprintf(errOut, "%s\n%v\n", lang.T("common.manualRestore"), err)
			for _, c := range netconfig.ManualCommands(snap) {
				fmt.Fprintf(errOut, "  %s\n", c)
			}
		}
	}

	if err := netc.Apply(ctx, iface, service, netconfig.ServerIP, netconfig.Mask, netconfig.RouterIP); err != nil {
		fmt.Fprintf(errOut, "%v\n", err)
		restore()
		return 1
	}

	events := make(chan tftp.Event, 64)
	var current atomic.Pointer[tftp.Source]
	setTarget := func(stage int, path string) {
		current.Store(&tftp.Source{Stage: stage, Path: path})
	}
	var dhcpSrv dhcp.Server
	var tftpSrv *tftp.Server
	var stopOnce sync.Once
	stopServers := func() error {
		var firstErr error
		stopOnce.Do(func() {
			if tftpSrv != nil {
				if err := tftpSrv.Close(); err != nil {
					firstErr = err
				}
			}
			if dhcpSrv != nil {
				if err := dhcpSrv.Stop(); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		})
		return firstErr
	}
	defer func() {
		_ = stopServers()
		restore()
	}()

	checkReady := rt.CheckReady
	if checkReady == nil {
		client := rt.HTTPClient
		if client == nil {
			client = &http.Client{Timeout: 2 * time.Second}
		}
		checkReady = func(ctx context.Context) bool {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://192.168.31.1/", nil)
			if err != nil {
				return false
			}
			resp, err := client.Do(req)
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return true
		}
	}

	if len(stages) > 0 {
		switch stages[0] {
		case runner.Stage1, runner.Stage2:
			current.Store(&tftp.Source{Stage: int(stages[0]), Path: breakPath})
		case runner.Stage3:
			current.Store(&tftp.Source{Stage: 3, Path: targetPath})
		}
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	serveErrCh := make(chan error, 1)

	standaloneXmir := len(stages) == 1 && stages[0] == runner.Stage4Xmir
	if standaloneXmir {
		if err := waitReadyForXmir(runCtx, rt, out, lang, checkReady, cfg.ReadyTimeout); err != nil {
			fmt.Fprintf(errOut, "%v\n", err)
			return 1
		}
	} else {
		if rt.NewDHCP == nil {
			fmt.Fprintln(errOut, lang.T("common.dhcpNotConfigured"))
			return 1
		}
		srv, err := rt.NewDHCP(runCtx, cfg.DHCP, dhcp.DefaultConfig(iface), rt.Cmd)
		if err != nil {
			fmt.Fprintf(errOut, "%v\n", err)
			return 1
		}
		if err := srv.Start(runCtx); err != nil {
			fmt.Fprintf(errOut, "%v\n", err)
			return 1
		}
		dhcpSrv = srv
		newTFTP := rt.NewTFTP
		if newTFTP == nil {
			newTFTP = func(cfg tftp.Config) (*tftp.Server, error) { return tftp.New(cfg), nil }
		}
		ts, err := newTFTP(tftp.Config{
			Addr:     "0.0.0.0:69",
			ServerIP: netconfig.ServerIP,
			Provider: func() tftp.Source {
				if p := current.Load(); p != nil {
					return *p
				}
				return tftp.Source{}
			},
			Events: events,
		})
		if err != nil {
			fmt.Fprintf(errOut, "%v\n", err)
			return 1
		}
		if err := ts.Listen(); err != nil {
			fmt.Fprintf(errOut, "%v\n", err)
			return 1
		}
		tftpSrv = ts
		go func() {
			if err := ts.Serve(runCtx); err != nil {
				select {
				case serveErrCh <- err:
				default:
				}
				cancelRun()
			}
		}()
	}

	runXmir := rt.XmirRun
	if runXmir == nil {
		xr := &xmir.Runner{
			Cmd:             rt.Cmd,
			LookupPath:      exec.LookPath,
			StdinIsTerminal: rt.StdinIsTerminal,
			Dial: func(network, address string, timeout time.Duration) (net.Conn, error) {
				return net.DialTimeout(network, address, timeout)
			},
			Lang: lang,
			Out:  out,
		}
		runXmir = xr.Run
	}
	deps := runner.Deps{
		Events:      events,
		SetTarget:   setTarget,
		BreakFW:     breakPath,
		TargetFW:    targetPath,
		CheckReady:  checkReady,
		StopServers: stopServers,
		RunXmir: func(ctx context.Context) error {
			dir, err := locate(cfg.XmirDir, cwd())
			if err != nil {
				return &xmirStepError{err: err}
			}
			if err := runXmir(ctx, dir); err != nil {
				return &xmirStepError{err: err, dir: dir}
			}
			return nil
		},
		Out:          out,
		ErrOut:       errOut,
		Lang:         lang,
		Cut1:         cfg.Cut1,
		Cut2:         cfg.Cut2,
		ReadyTimeout: cfg.ReadyTimeout,
		Wait:         rt.Wait,
		WaitEnter:    rt.WaitEnter,
	}
	if err := runner.Run(runCtx, stages, single, deps); err != nil {
		select {
		case se := <-serveErrCh:
			err = se
		default:
		}
		var xe *xmirStepError
		if errors.As(err, &xe) {
			hasDowngrade := containsStage(stages, runner.Stage1) || containsStage(stages, runner.Stage2) || containsStage(stages, runner.Stage3)
			if hasDowngrade {
				fmt.Fprintln(errOut, lang.T("xmir.downgradeDone"))
			} else {
				fmt.Fprintln(errOut, lang.T("xmir.stageFailed"))
			}
			if xe.dir != "" {
				q := netconfig.ShellQuote(xe.dir)
				fmt.Fprintf(errOut, "%s\n", lang.T("xmir.manualCommands", q, q))
			}
		}
		fmt.Fprintf(errOut, "%v\n", err)
		return 1
	}
	ui.Fprintln(out, ui.StyleGreen, lang.T("common.success"))
	return 0
}

type xmirStepError struct {
	err error
	dir string
}

func (e *xmirStepError) Error() string { return e.err.Error() }
func (e *xmirStepError) Unwrap() error { return e.err }

func containsStage(stages []runner.Stage, want runner.Stage) bool {
	for _, s := range stages {
		if s == want {
			return true
		}
	}
	return false
}

func waitReadyForXmir(ctx context.Context, rt Runtime, out io.Writer, lang i18n.Lang, check func(context.Context) bool, readyTimeout time.Duration) error {
	if readyTimeout <= 0 {
		readyTimeout = 8 * time.Minute
	}
	poll := 2 * time.Second
	wait := rt.Wait
	if wait == nil {
		wait = func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}
	attempts := 0
	warned := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if check(ctx) {
			fmt.Fprintf(out, "%s\n", lang.T("stage.readyOK"))
			return nil
		}
		if err := wait(ctx, poll); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		attempts++
		elapsed := time.Duration(attempts) * poll
		fmt.Fprintf(out, "%s\n", lang.T("stage.waitingReady", elapsed.Round(time.Second).String()))
		if !warned && elapsed >= readyTimeout {
			fmt.Fprintf(out, "%s\n", lang.T("stage.readyTimeout"))
			warned = true
		}
	}
}

func DefaultRuntime() Runtime {
	cmd := syscmd.Exec{}
	getenv := os.Getenv
	isTTY := func() bool {
		fi, err := os.Stdin.Stat()
		return err == nil && fi.Mode()&os.ModeCharDevice != 0
	}
	return Runtime{
		GOOS:            runtime.GOOS,
		EUID:            os.Geteuid(),
		Net:             &netconfig.Darwin{Cmd: cmd},
		Cmd:             cmd,
		Getenv:          getenv,
		HTTPClient:      &http.Client{Timeout: 2 * time.Second},
		StdinIsTerminal: isTTY,
		CheckPorts:      defaultCheckPorts,
		Cwd:             os.Getwd,
		Out:             os.Stdout,
		ErrOut:          os.Stderr,
		EnsureFirmware: func(ctx context.Context, b firmware.Build, localPath string) (string, error) {
			cacheDir, err := firmware.CacheDir(runtime.GOOS, os.Geteuid(), getenv("SUDO_USER"), user.Lookup, os.UserCacheDir)
			if err != nil {
				return "", err
			}
			return firmware.Ensure(ctx, b, localPath, cacheDir, &http.Client{Timeout: 10 * time.Minute})
		},
		NewDHCP: func(ctx context.Context, mode string, cfg dhcp.Config, cmdr syscmd.Runner) (dhcp.Server, error) {
			switch mode {
			case "builtin":
				return dhcp.NewBuiltin(cfg), nil
			case "dnsmasq":
				return dhcp.NewDNSMasq(cfg, cmdr), nil
			default:
				return nil, errors.New(i18n.LangEn.T("common.unknownDHCPMode", mode))
			}
		},
		NewTFTP: func(cfg tftp.Config) (*tftp.Server, error) {
			return tftp.New(cfg), nil
		},
		CheckReady: func(ctx context.Context) bool {
			client := &http.Client{Timeout: 2 * time.Second}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://192.168.31.1/", nil)
			if err != nil {
				return false
			}
			resp, err := client.Do(req)
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return true
		},
	}
}
