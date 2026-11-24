//go:build !windows

package game

import (
	"os"
	"strings"
)

// systemLocaleName reads the POSIX locale variables ("pl_PL.UTF-8").
func systemLocaleName() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "POSIX" {
			if i := strings.IndexAny(v, ".@"); i > 0 {
				v = v[:i]
			}
			return v
		}
	}
	return ""
}
