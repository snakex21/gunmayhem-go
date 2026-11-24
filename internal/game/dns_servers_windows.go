//go:build windows

package game

import (
	"fmt"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// systemProxySetting describes the WinINET (Internet Options) proxy, which a
// VPN may leave behind. Go's HTTP stack does not use it; diagnostics only.
func systemProxySetting() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return "unknown"
	}
	defer k.Close()
	enabled, _, _ := k.GetIntegerValue("ProxyEnable")
	server, _, _ := k.GetStringValue("ProxyServer")
	pac, _, _ := k.GetStringValue("AutoConfigURL")
	if enabled == 0 && pac == "" {
		return "none"
	}
	return fmt.Sprintf("enabled=%d server=%q pac=%q", enabled, server, pac)
}

// systemDNSServers lists the DNS servers of the network adapters that are up.
// It is used only for diagnostics (network.log and join error hints).
func systemDNSServers() []string {
	size := uint32(16 * 1024)
	var buf []byte
	for i := 0; i < 3; i++ {
		buf = make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		seen := map[string]bool{}
		var out []string
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp || a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
				continue
			}
			for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
				ip := d.Address.IP()
				if ip == nil {
					continue
				}
				s := ip.String()
				// fec0:0:0:ffff::1-3 are Windows' unconfigured site-local
				// placeholders on adapters without DNS (VirtualBox etc.).
				if seen[s] || ip.Equal(net.ParseIP("fec0:0:0:ffff::1")) || ip.Equal(net.ParseIP("fec0:0:0:ffff::2")) || ip.Equal(net.ParseIP("fec0:0:0:ffff::3")) {
					continue
				}
				seen[s] = true
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
