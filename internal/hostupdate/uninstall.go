package hostupdate

import "strings"

// windowsInstallerUninstallSubkey matches the fixed AppId in build/windows/installer.iss.
const windowsInstallerUninstallSubkey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{9A6F8C4E-5B21-4E9D-8D47-3E2A1F6C9B04}_is1`

// matchingInstallRoot reports whether appTarget is the "app" subdirectory of
// the Windows per-user installer root recorded in InstallLocation.
func matchingInstallRoot(appTarget, installLocation string) bool {
	target := cleanWindowsPath(strings.TrimSpace(appTarget))
	location := cleanWindowsPath(strings.TrimSpace(installLocation))
	if target == "" || location == "" {
		return false
	}
	if !strings.EqualFold(baseWindowsPath(target), "app") {
		return false
	}
	parent := parentWindowsPath(target)
	return parent != "" && strings.EqualFold(parent, location)
}

func cleanWindowsPath(value string) string {
	normalized := strings.ReplaceAll(value, "/", `\`)
	for len(normalized) > 3 && strings.HasSuffix(normalized, `\`) {
		normalized = strings.TrimSuffix(normalized, `\`)
	}
	return normalized
}

func baseWindowsPath(cleaned string) string {
	idx := strings.LastIndex(cleaned, `\`)
	if idx < 0 {
		return cleaned
	}
	return cleaned[idx+1:]
}

func parentWindowsPath(cleaned string) string {
	idx := strings.LastIndex(cleaned, `\`)
	if idx <= 0 {
		return ""
	}
	if idx == 2 && len(cleaned) >= 3 && cleaned[1] == ':' {
		return cleaned[:3]
	}
	return cleaned[:idx]
}
