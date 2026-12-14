//go:build windows

package hostupdate

import (
	"golang.org/x/sys/windows/registry"
	"sinan/internal/buildinfo"
)

// SyncInstalledVersion refreshes the Windows HKCU uninstall DisplayVersion
// when an in-app auto-update replaces the "app" directory inside a per-user
// installation. Failures and portable installs are ignored (best-effort).
func SyncInstalledVersion(appTarget, version string) {
	if !buildinfo.ValidVersion(version) {
		return
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, windowsInstallerUninstallSubkey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	location, _, err := key.GetStringValue("InstallLocation")
	if err != nil || !matchingInstallRoot(appTarget, location) {
		return
	}
	_ = key.SetStringValue("DisplayVersion", version)
}
