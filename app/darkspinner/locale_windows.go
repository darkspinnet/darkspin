//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	localeSystemDefault = 0x0800
	localeName          = 0x005a
)

var localeInfoProcedure = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLocaleInfoW")

func installedClientLocaleName() string {
	// The build-103 executable reads the 32-bit registry view.
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Electronic Arts\Darkspore`, registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return ""
	}
	locale, kind, err := key.GetStringValue("Locale")
	closeErr := key.Close()
	if err != nil || closeErr != nil || kind != registry.SZ {
		return ""
	}
	return locale
}

func systemLocaleName() string {
	buffer := make([]uint16, 85)
	length, _, callErr := localeInfoProcedure.Call(
		localeSystemDefault, localeName,
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)),
	)
	if length == 0 || callErr != windows.ERROR_SUCCESS {
		return ""
	}
	return windows.UTF16ToString(buffer)
}
