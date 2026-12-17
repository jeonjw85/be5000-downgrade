package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/netconfig"
)

type DoctorDeps struct {
	GOOS           string
	EUID           int
	Net            netconfig.Configurator
	EnsureFirmware func(ctx context.Context, role string) error
	CheckXmir      func(ctx context.Context, dir string) error
	CheckPorts     func() []string
	Out            io.Writer
	Lang           i18n.Lang
}

// Doctor checks the environment without changing the network or flashing.
// It returns true only when every required check passes.
func Doctor(ctx context.Context, cfg Config, deps DoctorDeps) bool {
	if deps.Out == nil {
		deps.Out = io.Discard
	}
	if deps.Lang == "" {
		deps.Lang = i18n.LangEn
	}
	allOK := true
	okLine := func(name string, detail string) {
		if detail != "" {
			fmt.Fprintf(deps.Out, "%s\n", deps.Lang.T("doctor.ok", name+": "+detail))
		} else {
			fmt.Fprintf(deps.Out, "%s\n", deps.Lang.T("doctor.ok", name))
		}
	}
	failLine := func(name string, detail string) {
		allOK = false
		if detail != "" {
			fmt.Fprintf(deps.Out, "%s\n", deps.Lang.T("doctor.fail", name+": "+detail))
		} else {
			fmt.Fprintf(deps.Out, "%s\n", deps.Lang.T("doctor.fail", name))
		}
	}
	warnLine := func(name string, detail string) {
		fmt.Fprintf(deps.Out, "%s\n", deps.Lang.T("doctor.warn", name+": "+detail))
	}

	if deps.GOOS != "darwin" {
		failLine(deps.Lang.T("doctor.darwin"), "GOOS="+deps.GOOS)
	} else {
		okLine(deps.Lang.T("doctor.darwin"), "")
	}
	if deps.EUID != 0 {
		failLine(deps.Lang.T("doctor.root"), deps.Lang.T("doctor.detailRunSudo"))
	} else {
		okLine(deps.Lang.T("doctor.root"), "")
	}

	iface, service := "", ""
	if deps.Net == nil {
		failLine(deps.Lang.T("doctor.network"), deps.Lang.T("doctor.detailNotConfigured"))
	} else {
		var err error
		iface, service, err = deps.Net.Detect(ctx, cfg.Iface, cfg.Service)
		if err != nil {
			failLine(deps.Lang.T("doctor.network"), err.Error())
		} else {
			okLine(deps.Lang.T("doctor.network"), iface+" / "+service)
			conflicts, cerr := deps.Net.Conflicts(ctx, iface)
			if cerr != nil {
				failLine(deps.Lang.T("doctor.conflict"), cerr.Error())
			} else if len(conflicts) > 0 {
				warnLine(deps.Lang.T("doctor.conflict"), strings.Join(conflicts, ", "))
			} else {
				okLine(deps.Lang.T("doctor.conflict"), "")
			}
		}
	}

	stages, _, err := Stages(cfg)
	if err != nil {
		failLine(deps.Lang.T("doctor.firmware"), err.Error())
	} else {
		roles := []string{}
		if needsBreak(stages) {
			roles = append(roles, "break")
		}
		if needsTarget(stages) {
			roles = append(roles, "target")
		}
		if len(roles) == 0 {
			okLine(deps.Lang.T("doctor.firmware"), deps.Lang.T("doctor.detailNotNeeded"))
		} else {
			for _, role := range roles {
				if deps.EnsureFirmware == nil {
					failLine(deps.Lang.T("doctor.firmware"), role+": "+deps.Lang.T("doctor.detailNotConfigured"))
					continue
				}
				if err := deps.EnsureFirmware(ctx, role); err != nil {
					failLine(deps.Lang.T("doctor.firmware"), role+": "+err.Error())
				} else {
					okLine(deps.Lang.T("doctor.firmware"), role)
				}
			}
		}
	}

	if cfg.Stage == "xmir" || cfg.WithXmir {
		if deps.CheckXmir == nil {
			failLine(deps.Lang.T("doctor.xmir"), deps.Lang.T("doctor.detailNotConfigured"))
		} else if err := deps.CheckXmir(ctx, cfg.XmirDir); err != nil {
			failLine(deps.Lang.T("doctor.xmir"), err.Error())
		} else {
			okLine(deps.Lang.T("doctor.xmir"), "")
		}
	}

	if cfg.Stage != "xmir" {
		if deps.CheckPorts == nil {
			okLine(deps.Lang.T("doctor.ports"), "")
		} else if busy := deps.CheckPorts(); len(busy) > 0 {
			failLine(deps.Lang.T("doctor.ports"), deps.Lang.T("doctor.portsBusy", strings.Join(busy, ", ")))
		} else {
			okLine(deps.Lang.T("doctor.ports"), "")
		}
	}

	_ = iface
	_ = service
	return allOK
}

// defaultCheckPorts tries binding the UDP ports the tool needs. Any port that
// cannot be bound is reported as busy/not permitted.
func defaultCheckPorts() []string {
	var busy []string
	for _, port := range []string{"67", "69"} {
		conn, err := net.ListenPacket("udp4", ":"+port)
		if err != nil {
			busy = append(busy, port)
			continue
		}
		_ = conn.Close()
	}
	return busy
}
