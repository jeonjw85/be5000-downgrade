//go:build !darwin

package dhcp

import "syscall"

func interfaceControl(iface string) func(network, address string, c syscall.RawConn) error {
	return nil
}
