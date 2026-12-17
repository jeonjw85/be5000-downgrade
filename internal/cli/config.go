package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/runner"
)

// Version is overridden at build time with -ldflags "-X ...cli.Version=<tag>".
var Version = "dev"

type Config struct {
	Help         bool
	Version      bool
	Doctor       bool
	Stage        string
	WithXmir     bool
	XmirDir      string
	BreakFW      string
	TargetFW     string
	Iface        string
	Service      string
	DHCP         string
	Lang         string
	Cut1         time.Duration
	Cut2         time.Duration
	ReadyTimeout time.Duration
}

func Parse(args []string) (Config, error) {
	cfg := Config{
		Stage:        "all",
		DHCP:         "builtin",
		Lang:         "auto",
		Cut1:         12 * time.Second,
		Cut2:         5 * time.Second,
		ReadyTimeout: 8 * time.Minute,
	}
	for _, a := range args {
		if a == "--help" || a == "-h" {
			cfg.Help = true
			return cfg, nil
		}
	}
	if len(args) > 0 && args[0] == "doctor" {
		cfg.Doctor = true
		args = args[1:]
	}
	fs := flag.NewFlagSet("be5000-downgrade", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.Stage, "stage", cfg.Stage, "stage")
	fs.BoolVar(&cfg.WithXmir, "with-xmir", false, "run xmir-patcher")
	fs.StringVar(&cfg.XmirDir, "xmir-dir", "", "xmir-patcher directory")
	fs.StringVar(&cfg.BreakFW, "break-fw", "", "1.0.91 firmware")
	fs.StringVar(&cfg.TargetFW, "target-fw", "", "1.0.53 firmware")
	fs.StringVar(&cfg.Iface, "iface", "", "network interface")
	fs.StringVar(&cfg.Service, "service", "", "macOS network service")
	fs.StringVar(&cfg.DHCP, "dhcp", cfg.DHCP, "DHCP backend")
	fs.StringVar(&cfg.Lang, "lang", cfg.Lang, "language")
	fs.DurationVar(&cfg.Cut1, "cut1", cfg.Cut1, "stage 1 cut time")
	fs.DurationVar(&cfg.Cut2, "cut2", cfg.Cut2, "stage 2 cut time")
	fs.DurationVar(&cfg.ReadyTimeout, "ready-timeout", cfg.ReadyTimeout, "stage 3 ready timeout")
	fs.BoolVar(&cfg.Version, "version", false, "version")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected argument: %s", fs.Arg(0))
	}
	if cfg.Version {
		return cfg, nil
	}
	switch cfg.Stage {
	case "all", "1", "2", "3", "xmir":
	default:
		return cfg, fmt.Errorf("invalid --stage %q (want all, 1, 2, 3, or xmir)", cfg.Stage)
	}
	switch cfg.DHCP {
	case "builtin", "dnsmasq":
	default:
		return cfg, fmt.Errorf("invalid --dhcp %q (want builtin or dnsmasq)", cfg.DHCP)
	}
	switch cfg.Lang {
	case "auto", "ko", "en":
	default:
		return cfg, fmt.Errorf("invalid --lang %q (want auto, ko, or en)", cfg.Lang)
	}
	if cfg.Cut1 <= 0 {
		return cfg, fmt.Errorf("--cut1 must be positive")
	}
	if cfg.Cut2 <= 0 {
		return cfg, fmt.Errorf("--cut2 must be positive")
	}
	if cfg.ReadyTimeout <= 0 {
		return cfg, fmt.Errorf("--ready-timeout must be positive")
	}
	return cfg, nil
}

func Stages(cfg Config) (stages []runner.Stage, single bool, err error) {
	switch cfg.Stage {
	case "all":
		stages = []runner.Stage{runner.Stage1, runner.Stage2, runner.Stage3}
		if cfg.WithXmir {
			stages = append(stages, runner.Stage4Xmir)
		}
		return stages, false, nil
	case "1":
		return []runner.Stage{runner.Stage1}, true, nil
	case "2":
		return []runner.Stage{runner.Stage2}, true, nil
	case "3":
		return []runner.Stage{runner.Stage3}, true, nil
	case "xmir":
		return []runner.Stage{runner.Stage4Xmir}, true, nil
	default:
		return nil, false, fmt.Errorf("unknown stage %q", cfg.Stage)
	}
}

func Usage(lang i18n.Lang) string {
	return lang.T("cli.usageHeader") + "\n\n" + lang.T("cli.helpFlags") + "\n"
}

func needsBreak(stages []runner.Stage) bool {
	for _, s := range stages {
		if s == runner.Stage1 || s == runner.Stage2 {
			return true
		}
	}
	return false
}

func needsTarget(stages []runner.Stage) bool {
	for _, s := range stages {
		if s == runner.Stage3 {
			return true
		}
	}
	return false
}

func joinedStages(stages []runner.Stage) string {
	parts := make([]string, len(stages))
	for i, s := range stages {
		parts[i] = fmt.Sprintf("%d", int(s))
	}
	return strings.Join(parts, ",")
}
