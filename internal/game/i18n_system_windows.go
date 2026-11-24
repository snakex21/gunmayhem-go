//go:build windows

package game

import (
	"syscall"
	"unsafe"
)

var (
	i18nKernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procGetUserDefaultUILanguage = i18nKernel32.NewProc("GetUserDefaultUILanguage")
	procLCIDToLocaleName         = i18nKernel32.NewProc("LCIDToLocaleName")
	procGetUserDefaultLocaleName = i18nKernel32.NewProc("GetUserDefaultLocaleName")
)

// systemLocaleName returns the Windows user default UI language as a locale
// name ("pl-PL"), falling back to the user default locale.
func systemLocaleName() string {
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	if procGetUserDefaultUILanguage.Find() == nil && procLCIDToLocaleName.Find() == nil {
		langID, _, _ := procGetUserDefaultUILanguage.Call()
		if langID != 0 {
			n, _, _ := procLCIDToLocaleName.Call(langID, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
			if n > 1 {
				return syscall.UTF16ToString(buf[:n])
			}
		}
	}
	if procGetUserDefaultLocaleName.Find() == nil {
		n, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 1 {
			return syscall.UTF16ToString(buf[:n])
		}
	}
	return ""
}
