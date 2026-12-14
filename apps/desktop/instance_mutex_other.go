//go:build !windows

package main

func acquireInstallerMutex() func() {
	return func() {}
}
