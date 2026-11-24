//go:build !windows

package game

// systemDNSServers is only implemented on Windows (diagnostics only).
func systemDNSServers() []string { return nil }

func systemProxySetting() string { return "n/a" }
