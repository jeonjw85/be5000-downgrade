package dhcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
)

func DNSMasqArgs(cfg Config) []string {
	return []string{
		"-d",
		"--user=root",
		"--group=wheel",
		"-i", cfg.Iface,
		"--bind-interfaces",
		"-p", "0",
		"--no-ping",
		"--dhcp-broadcast",
		"--dhcp-authoritative",
		fmt.Sprintf("--dhcp-range=%s,%s,%s,12h", cfg.ClientIP.String(), cfg.ClientIP.String(), "255.255.255.0"),
		fmt.Sprintf("--dhcp-boot=%s,,%s", cfg.Bootfile, cfg.ServerIP.String()),
		"--leasefile-ro",
		"--log-dhcp",
	}
}

func FindDNSMasq(lookup func(string) (string, error), stat func(string) (os.FileInfo, error)) (string, error) {
	for _, p := range []string{"/opt/homebrew/sbin/dnsmasq", "/usr/local/sbin/dnsmasq"} {
		if stat != nil {
			if _, err := stat(p); err == nil {
				return p, nil
			}
		}
	}
	if lookup != nil {
		if p, err := lookup("dnsmasq"); err == nil && p != "" {
			return p, nil
		}
	}
	return "", errors.New("dnsmasq not found; install it with: brew install dnsmasq")
}

// dnsmasqStartupGrace is how long Start waits to catch a dnsmasq that exits
// immediately (for example a bad interface or permission error).
var dnsmasqStartupGrace = 250 * time.Millisecond

type DNSMasq struct {
	cfg  Config
	cmd  syscmd.Runner
	path string

	mu   sync.Mutex
	proc syscmd.Process
}

func NewDNSMasq(cfg Config, cmd syscmd.Runner) *DNSMasq {
	return &DNSMasq{cfg: cfg, cmd: cmd}
}

func (d *DNSMasq) Start(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.proc != nil {
		return errors.New("dhcp: dnsmasq already started")
	}
	if d.cmd == nil {
		return errors.New("dhcp: nil command runner")
	}
	path := d.path
	if path == "" {
		var err error
		path, err = FindDNSMasq(exec.LookPath, os.Stat)
		if err != nil {
			return err
		}
	}
	proc, err := d.cmd.StartBackground(ctx, "", path, DNSMasqArgs(d.cfg)...)
	if err != nil {
		return err
	}
	select {
	case err := <-proc.Done():
		if err != nil {
			return fmt.Errorf("dnsmasq exited immediately: %w", err)
		}
		return errors.New("dnsmasq exited immediately")
	case <-time.After(dnsmasqStartupGrace):
	case <-ctx.Done():
		_ = proc.Stop()
		return ctx.Err()
	}
	d.proc = proc
	return nil
}

func (d *DNSMasq) Stop() error {
	d.mu.Lock()
	proc := d.proc
	d.proc = nil
	d.mu.Unlock()
	if proc == nil {
		return nil
	}
	return proc.Stop()
}
