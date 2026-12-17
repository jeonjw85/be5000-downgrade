package netconfig

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/syscmd"
)

type Darwin struct {
	Cmd  syscmd.Runner
	Lang i18n.Lang
}

func (d *Darwin) t(key string, args ...any) string {
	lang := d.Lang
	if lang == "" {
		lang = i18n.LangEn
	}
	return lang.T(key, args...)
}

type hwPort struct {
	name   string
	device string
}

func (d *Darwin) run(ctx context.Context, name string, args ...string) (string, error) {
	if d.Cmd == nil {
		return "", errors.New("netconfig: nil command runner")
	}
	out, stderr, err := d.Cmd.Run(ctx, "", name, args...)
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg != "" {
			return "", fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return string(out), nil
}

func parseHardwarePorts(out string) []hwPort {
	var ports []hwPort
	var cur hwPort
	flush := func() {
		if cur.name != "" && cur.device != "" {
			ports = append(ports, cur)
		}
		cur = hwPort{}
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Hardware Port:"):
			flush()
			cur.name = strings.TrimSpace(strings.TrimPrefix(line, "Hardware Port:"))
		case strings.HasPrefix(line, "Device:"):
			cur.device = strings.TrimSpace(strings.TrimPrefix(line, "Device:"))
		}
	}
	flush()
	return ports
}

func excludedPortName(name string) bool {
	lower := strings.ToLower(name)
	return strings.Contains(lower, "wi-fi") || strings.Contains(lower, "airport") || strings.Contains(lower, "bluetooth")
}

func (d *Darwin) listPorts(ctx context.Context) ([]hwPort, error) {
	out, err := d.run(ctx, "networksetup", "-listallhardwareports")
	if err != nil {
		return nil, err
	}
	return parseHardwarePorts(out), nil
}

func (d *Darwin) Detect(ctx context.Context, iface, service string) (string, string, error) {
	if iface != "" && service != "" {
		return iface, service, nil
	}
	ports, err := d.listPorts(ctx)
	if err != nil {
		return "", "", err
	}
	if iface != "" {
		for _, p := range ports {
			if p.device == iface {
				if service == "" {
					return iface, p.name, nil
				}
			}
		}
		return "", "", errors.New(d.t("net.noServiceForIface", iface))
	}
	if service != "" {
		for _, p := range ports {
			if p.name == service {
				return p.device, service, nil
			}
		}
		return "", "", errors.New(d.t("net.noIfaceForService", service))
	}
	var candidates []hwPort
	var names []string
	for _, p := range ports {
		if excludedPortName(p.name) {
			continue
		}
		candidates = append(candidates, p)
		names = append(names, p.name+" ("+p.device+")")
	}
	var active []hwPort
	for _, p := range candidates {
		out, err := d.run(ctx, "ifconfig", p.device)
		if err != nil {
			continue
		}
		if strings.Contains(out, "status: active") || strings.Contains(out, "inet ") {
			active = append(active, p)
		}
	}
	if len(active) == 1 {
		return active[0].device, active[0].name, nil
	}
	if len(active) > 1 {
		var actNames []string
		for _, p := range active {
			actNames = append(actNames, p.name+" ("+p.device+")")
		}
		return "", "", errors.New(d.t("net.multipleActive", strings.Join(actNames, ", ")))
	}
	if len(candidates) == 0 {
		return "", "", errors.New(d.t("net.noEthernet"))
	}
	return "", "", errors.New(d.t("net.noActiveCandidates", strings.Join(names, ", ")))
}

func (d *Darwin) Snapshot(ctx context.Context, service string) (Snapshot, error) {
	out, err := d.run(ctx, "networksetup", "-getinfo", service)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Service: service}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.Contains(line, "Manual Configuration") {
			snap.Mode = "manual"
			continue
		}
		if strings.Contains(line, "DHCP Configuration") {
			snap.Mode = "dhcp"
			continue
		}
		parseField := func(prefix string) (string, bool) {
			if strings.HasPrefix(line, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(line, prefix)), true
			}
			return "", false
		}
		if v, ok := parseField("IP address:"); ok {
			snap.IP = v
		} else if v, ok := parseField("Subnet mask:"); ok {
			snap.Mask = v
		} else if v, ok := parseField("Router:"); ok {
			snap.Router = v
		}
	}
	if snap.Mode == "" {
		return Snapshot{}, errors.New(d.t("net.unknownSnapshotMode"))
	}
	return snap, nil
}

func (d *Darwin) Apply(ctx context.Context, iface, service, ip, mask, router string) error {
	if _, err := d.run(ctx, "networksetup", "-setmanual", service, ip, mask, router); err != nil {
		return err
	}
	if _, err := d.run(ctx, "ifconfig", iface, "inet", ip, "netmask", mask, "up"); err != nil {
		return err
	}
	return nil
}

func (d *Darwin) Restore(ctx context.Context, iface string, snap Snapshot) error {
	if snap.Service == "" {
		return errors.New(d.t("net.snapshotNoService"))
	}
	if snap.Mode == "manual" {
		_, err := d.run(ctx, "networksetup", "-setmanual", snap.Service, snap.IP, snap.Mask, snap.Router)
		return err
	}
	_, err := d.run(ctx, "networksetup", "-setdhcp", snap.Service)
	return err
}

func (d *Darwin) Conflicts(ctx context.Context, iface string) ([]string, error) {
	out, err := d.run(ctx, "ifconfig", "-a")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var found []string
	current := ""
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			if i := strings.Index(line, ":"); i > 0 {
				current = strings.TrimSpace(line[:i])
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "inet" && strings.HasPrefix(fields[1], "192.168.31.") {
			if current != "" && current != iface && !seen[current] {
				seen[current] = true
				found = append(found, current)
			}
		}
	}
	return found, nil
}
