package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	windowsAppsFolderRoot     = "shell:AppsFolder"
	windowsAppsFolderPrefix   = "shell:AppsFolder\\"
	windowsAppsFolderSubtitle = "Windows 应用"
)

func defaultRoots(platform string, getenv func(string) string, homeDir func() (string, error)) []string {
	home, _ := homeDir()
	var roots []string
	switch platform {
	case "darwin":
		roots = []string{
			"/Applications",
			"/System/Applications",
			"/System/Library/CoreServices/Applications",
			"/System/Library/CoreServices/Finder.app",
		}
		if home != "" {
			roots = append(roots, filepath.Join(home, "Applications"))
		}
	case "windows":
		var candidates []string
		for _, key := range []string{"APPDATA", "PROGRAMDATA"} {
			if base := getenv(key); filepath.IsAbs(base) {
				candidates = append(candidates, filepath.Join(base, "Microsoft", "Windows", "Start Menu"))
			}
		}
		candidates = append(candidates, defaultWindowsDesktopRoots(getenv)...)
		roots = append(mergeWindowsRoots(candidates), windowsAppsFolderRoot)
	case "linux":
		base := getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(base) && home != "" {
			base = filepath.Join(home, ".local", "share")
		}
		if filepath.IsAbs(base) {
			roots = append(roots, filepath.Join(base, "applications"))
		}
		dirs := getenv("XDG_DATA_DIRS")
		if dirs == "" {
			dirs = "/usr/local/share:/usr/share"
		}
		for _, dir := range strings.Split(dirs, ":") {
			if filepath.IsAbs(dir) {
				roots = append(roots, filepath.Join(dir, "applications"))
			}
		}
	}
	return roots
}

func defaultWindowsDesktopRoots(getenv func(string) string) []string {
	var desktops []string
	for _, key := range []string{"USERPROFILE", "PUBLIC"} {
		if base := getenv(key); filepath.IsAbs(base) {
			desktops = append(desktops, filepath.Join(base, "Desktop"))
		}
	}
	return desktops
}

func normalizeWindowsPath(path string) string {
	cleaned := filepath.Clean(path)
	cleaned = strings.ReplaceAll(cleaned, "/", `\`)
	return strings.ToLower(cleaned)
}

func isWithinWindowsDir(parent, child string) bool {
	p := strings.TrimRight(normalizeWindowsPath(parent), `\`)
	c := strings.TrimRight(normalizeWindowsPath(child), `\`)
	if p == "" || c == "" {
		return false
	}
	return c == p || strings.HasPrefix(c, p+`\`)
}

// mergeWindowsRoots deduplicates roots case-insensitively and omits redundant
// subdirectories already covered by an earlier root (e.g. Start Menu\Programs
// when Start Menu is already present).
func mergeWindowsRoots(candidates []string) []string {
	roots := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		if raw == "" || !filepath.IsAbs(raw) {
			continue
		}
		cleaned := filepath.Clean(raw)
		covered := false
		for _, existing := range roots {
			if isWithinWindowsDir(existing, cleaned) {
				covered = true
				break
			}
		}
		if !covered {
			roots = append(roots, cleaned)
		}
	}
	return roots
}

func applicationEntry(platform, path string, directory bool) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch platform {
	case "darwin":
		return ext == ".app" // Includes bundle symlinks, validated after resolution.
	case "windows":
		return !directory && (ext == ".lnk" || ext == ".exe" || ext == ".appref-ms")
	case "linux":
		return !directory && ext == ".desktop"
	}
	return false
}

func validApplicationType(platform, path string, info os.FileInfo) bool {
	if platform == "darwin" {
		return info.IsDir() && applicationEntry(platform, path, true)
	}
	return info.Mode().IsRegular() && applicationEntry(platform, path, false)
}

func supportedApplicationPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".app", ".lnk", ".exe", ".appref-ms", ".desktop":
		return true
	}
	return false
}

func isWindowsAppsFolderPath(path string) bool {
	return strings.HasPrefix(path, windowsAppsFolderPrefix)
}

func validWindowsAppsFolderPath(path string) bool {
	if !isWindowsAppsFolderPath(path) || len(path) > 512 || !utf8.ValidString(path) {
		return false
	}
	aumid := strings.TrimPrefix(path, windowsAppsFolderPrefix)
	if len(aumid) == 0 || len(aumid) > 256 || strings.TrimSpace(aumid) != aumid {
		return false
	}
	if strings.HasPrefix(aumid, `\`) || strings.HasSuffix(aumid, `\`) || strings.Contains(aumid, `\\`) || strings.Contains(aumid, "..") {
		return false
	}
	for _, r := range aumid {
		if r < 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case '/', '"', '\'', '&', '|', ';', '<', '>', '%', '$', '`':
			return false
		}
	}
	return true
}

func trimWindowsDisplayNameExt(displayName, path string) string {
	name := strings.TrimSpace(displayName)
	ext := filepath.Ext(path)
	if ext != "" && len(name) > len(ext) && strings.EqualFold(name[len(name)-len(ext):], ext) {
		name = strings.TrimSpace(name[:len(name)-len(ext)])
	}
	return name
}

func windowsSkipDirectory(root, path, name string, shallow bool) bool {
	if path == root {
		return false
	}
	if shallow {
		return true
	}
	return strings.EqualFold(name, "Startup") && strings.EqualFold(filepath.Base(filepath.Dir(path)), "Programs")
}

func windowsUninstallEntry(name, targetPath string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "uninstall" || strings.HasPrefix(lower, "uninstall ") || strings.HasPrefix(lower, "卸载") || strings.HasPrefix(lower, "反安装") {
		return true
	}
	if targetPath != "" {
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(targetPath, `\`, "/")))
		if base == "uninstall.exe" || base == "uninst.exe" || (strings.HasPrefix(base, "unins") && strings.HasSuffix(base, ".exe")) {
			return true
		}
	}
	return false
}

func windowsShortcutAllowed(targetPath string, targetExists, targetIsDir, desktopOnly bool) bool {
	if targetPath == "" {
		// Shell PIDL shortcuts (e.g. File Explorer, Control Panel) and MSI
		// advertised shortcuts do not expose a filesystem target via GetPath.
		return true
	}
	if !targetExists || targetIsDir {
		return false
	}
	ext := strings.ToLower(filepath.Ext(strings.ReplaceAll(targetPath, `\`, "/")))
	if desktopOnly {
		switch ext {
		case ".exe", ".com", ".msc", ".bat", ".cmd", ".appref-ms":
			return true
		}
		return false
	}
	switch ext {
	case ".chm", ".hlp", ".htm", ".html", ".url", ".pdf", ".txt", ".md", ".rtf",
		".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
		".png", ".jpg", ".jpeg", ".gif", ".bmp",
		".zip", ".rar", ".7z", ".ini", ".log":
		return false
	}
	return true
}

func windowsDedupeKey(path, targetPath, args string) string {
	if targetPath != "" {
		return "target:" + normalizeWindowsPath(targetPath) + "\x00" + strings.ToLower(strings.TrimSpace(args))
	}
	if strings.EqualFold(filepath.Ext(path), ".exe") {
		return "target:" + normalizeWindowsPath(path) + "\x00"
	}
	return ""
}
