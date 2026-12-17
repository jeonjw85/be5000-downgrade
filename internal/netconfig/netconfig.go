package netconfig

import (
	"context"
	"strings"
)

const (
	ServerIP = "192.168.31.100"
	Mask     = "255.255.255.0"
	RouterIP = "192.168.31.1"
)

type Snapshot struct {
	Service string
	Mode    string // "dhcp" or "manual"
	IP      string
	Mask    string
	Router  string
}

type Configurator interface {
	Detect(ctx context.Context, iface, service string) (ifaceName, serviceName string, err error)
	Snapshot(ctx context.Context, service string) (Snapshot, error)
	Apply(ctx context.Context, iface, service, ip, mask, router string) error
	Restore(ctx context.Context, iface string, snap Snapshot) error
	Conflicts(ctx context.Context, iface string) ([]string, error)
}

// ShellQuote quotes a single shell argument using POSIX single quotes when
// needed, so printed recovery commands can be pasted into a terminal.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("_./:@%+=,-", r):
		default:
			safe = false
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ManualCommands returns the shell commands a user can run to restore the
// original network configuration when automatic Restore fails.
func ManualCommands(snap Snapshot) []string {
	if snap.Mode == "manual" {
		return []string{
			"networksetup -setmanual " + ShellQuote(snap.Service) + " " +
				ShellQuote(snap.IP) + " " + ShellQuote(snap.Mask) + " " + ShellQuote(snap.Router),
		}
	}
	return []string{"networksetup -setdhcp " + ShellQuote(snap.Service)}
}
