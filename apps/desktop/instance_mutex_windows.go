//go:build windows

package main

import "golang.org/x/sys/windows"

const installerAppMutexName = `Local\SinanDesktopInstance`

// acquireInstallerMutex marks a running default-instance host so the Windows
// per-user installer can detect a tray-only instance before replacing files.
func acquireInstallerMutex() func() {
	name, err := windows.UTF16PtrFromString(installerAppMutexName)
	if err != nil {
		return func() {}
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if handle == 0 {
		return func() {}
	}
	// ERROR_ALREADY_EXISTS still yields a valid handle owned until CloseHandle.
	_ = err
	return func() {
		_ = windows.CloseHandle(handle)
	}
}
