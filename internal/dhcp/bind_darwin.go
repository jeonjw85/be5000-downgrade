//go:build darwin

package dhcp

import (
	"net"
	"syscall"
)

// IP_BOUND_IF from <netinet/in.h> on Darwin. Binding the DHCP socket to the
// selected interface keeps broadcast replies off Wi-Fi and on the USB link.
const ipBoundIf = 0x19

func interfaceControl(iface string) func(network, address string, c syscall.RawConn) error {
	if iface == "" {
		return nil
	}
	return func(network, address string, c syscall.RawConn) error {
		ifi, err := net.InterfaceByName(iface)
		if err != nil {
			return err
		}
		var sockErr error
		if err := c.Control(func(fd uintptr) {
			sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipBoundIf, ifi.Index)
		}); err != nil {
			return err
		}
		return sockErr
	}
}
