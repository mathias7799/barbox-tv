package cli

import "syscall"

// Danish says whether Windows' own menus are in Danish.
func Danish() bool {
	language, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	return language&0x3ff == 0x06
}
