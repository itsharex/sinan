package main

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"sinan/internal/buildinfo"
	"sinan/internal/kernel"
)

// Shipped plugin bytes are part of the host executable, not discovered from a
// writable directory next to it. Plugin business remains in the plugin layer.
//
//go:embed all:bundled
var bundledPlugins embed.FS

var bundledPluginIDs = []string{"system.app-search", "system.settings", "system.plugin-manager"}

func syncBundledPlugins(manager *kernel.Manager) error {
	return syncPlugins(manager, bundledPlugins)
}

func syncPlugins(manager *kernel.Manager, bundle fs.FS) error {
	var failures []error
	installed := map[string]kernel.PluginInfo{}
	for _, plugin := range manager.Snapshot().Plugins {
		installed[plugin.ID] = plugin
	}
	for _, id := range bundledPluginIDs {
		source, err := fs.Sub(bundle, "bundled/"+id)
		if err != nil {
			failures = append(failures, errors.New("无法读取内置插件："+id))
			continue
		}
		if _, err = fs.Stat(source, "manifest.json"); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			failures = append(failures, errors.New("无法读取内置插件清单："+id))
			continue
		}
		bundledVersion, err := bundledManifestVersion(source, id)
		if err != nil {
			failures = append(failures, errors.New("内置插件清单无效："+id))
			continue
		}
		current, exists := installed[id]
		if !exists {
			if err := installBundledFromSource(manager, source, id); err != nil {
				failures = append(failures, err)
			}
			continue
		}
		if !buildinfo.ValidVersion(current.Version) || buildinfo.Compare(bundledVersion, current.Version) <= 0 {
			continue
		}
		if err := upgradeBundledFromSource(manager, source, id, current); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func bundledManifestVersion(source fs.FS, expectedID string) (string, error) {
	data, err := fs.ReadFile(source, "manifest.json")
	if err != nil || len(data) > 65536 {
		return "", errors.New("invalid manifest")
	}
	var mf struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &mf) != nil || mf.ID != expectedID || !buildinfo.ValidVersion(mf.Version) {
		return "", errors.New("invalid manifest")
	}
	return mf.Version, nil
}

func installBundledFromSource(manager *kernel.Manager, source fs.FS, id string) error {
	work, err := bundledWorkDir(manager)
	if err != nil {
		return errors.New("无法准备内置插件：" + id)
	}
	defer os.RemoveAll(work)
	if err = writeBundledSnapshot(source, work); err != nil {
		return errors.New("内置插件初始化未完成，请通过恢复入口检查：" + id)
	}
	if _, err = manager.Install(work, id == "system.app-search"); err != nil {
		return errors.New("内置插件初始化未完成，请通过恢复入口检查：" + id)
	}
	if contents, err := manager.PackageContents(id); err == nil && isHexFingerprint(contents.Fingerprint) {
		_ = writeBundledBaseline(manager.Root(), id, contents.Fingerprint)
	}
	return nil
}

func upgradeBundledFromSource(manager *kernel.Manager, source fs.FS, id string, current kernel.PluginInfo) error {
	if current.Development || current.Changed {
		return errors.New("内置插件存在本地修改或开发链接，已保留原文件：" + id)
	}
	contents, err := manager.PackageContents(id)
	if err != nil || !isHexFingerprint(contents.Fingerprint) {
		return errors.New("无法检查已安装的内置插件，已保留原文件：" + id)
	}
	baseline := readBundledBaseline(manager.Root(), id)
	var managed bool
	if baseline != "" {
		// Once a host baseline exists, any byte change is treated as a local
		// modification and is never overwritten automatically.
		managed = baseline == contents.Fingerprint
	} else {
		managed = knownShippedBundledSnapshot(id, current, contents)
	}
	if !managed {
		// Leave legacy non-flat plugin-manager layouts (e.g. 0.6.0 source-tree
		// installs) without a baseline to pluginmanager.Migrate, which owns
		// their fingerprint list and fallback diagnostics.
		if id == "system.plugin-manager" && baseline == "" {
			return nil
		}
		return errors.New("内置插件不是已知发行版本，已保留原文件，请通过恢复入口处理或删除该插件目录后重启：" + id)
	}
	work, err := bundledWorkDir(manager)
	if err != nil {
		return errors.New("无法准备内置插件升级：" + id)
	}
	defer os.RemoveAll(work)
	if err = writeBundledSnapshot(source, work); err != nil {
		return errors.New("内置插件升级未完成，已保留原版本：" + id)
	}
	preview, err := manager.PreviewPackage(work)
	if err != nil || preview.ID != id || preview.InstalledFingerprint != contents.Fingerprint {
		return errors.New("内置插件升级校验失败，已保留原版本：" + id)
	}
	if !preview.Changed {
		_ = writeBundledBaseline(manager.Root(), id, contents.Fingerprint)
		return nil
	}
	if _, err = manager.ApplyPackage(work, id == "system.app-search", preview.Fingerprint, preview.InstalledFingerprint); err != nil {
		return errors.New("内置插件升级未完成，已保留原版本：" + id)
	}
	_ = writeBundledBaseline(manager.Root(), id, preview.Fingerprint)
	return nil
}

func bundledWorkDir(manager *kernel.Manager) (string, error) {
	if work, err := os.MkdirTemp("", "sinan-bundled-"); err == nil {
		return work, nil
	}
	base := filepath.Join(manager.Root(), ".sinan-state", "tmp")
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, "sinan-bundled-")
}

func writeBundledSnapshot(source fs.FS, work string) error {
	return fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		target := filepath.Join(work, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0600)
		if strings.HasPrefix(path, "backend/") {
			mode = 0700
		}
		return os.WriteFile(target, data, mode)
	})
}

// knownShippedBundledSnapshot recognises unmodified release layouts predating
// host-recorded bundled baselines without executing any plugin code.
func knownShippedBundledSnapshot(id string, plugin kernel.PluginInfo, contents kernel.PackageContents) bool {
	if plugin.Development || plugin.Changed || !isHexFingerprint(contents.Fingerprint) {
		return false
	}
	switch id {
	case "system.settings":
		return flatTrustedViewSnapshot(plugin, contents, "settings")
	case "system.plugin-manager":
		return flatTrustedViewSnapshot(plugin, contents, "manager")
	case "system.app-search":
		return shippedAppSearchSnapshot(plugin, contents)
	default:
		return false
	}
}

func flatTrustedViewSnapshot(plugin kernel.PluginInfo, contents kernel.PackageContents, view string) bool {
	if !contents.Flat || len(contents.Dirs) != 0 || plugin.Kind != "declarative" ||
		len(plugin.UIViews) != 0 || len(plugin.SearchProviders) != 0 || len(plugin.Commands) != 1 {
		return false
	}
	command := plugin.Commands[0]
	if command.ID != "open" || command.View != view || command.UIView != "" || command.SearchOnly {
		return false
	}
	hasManifest := false
	for _, file := range contents.Files {
		switch file {
		case "manifest.json":
			hasManifest = true
		case "icon.svg":
		default:
			return false
		}
	}
	return hasManifest
}

func shippedAppSearchSnapshot(plugin kernel.PluginInfo, contents kernel.PackageContents) bool {
	if plugin.Kind != "process" || len(plugin.UIViews) != 0 ||
		len(plugin.SearchProviders) != 1 || plugin.SearchProviders[0].ID != "applications" ||
		len(plugin.Commands) != 2 || len(contents.Dirs) != 1 || contents.Dirs[0] != "backend" {
		return false
	}
	hasLaunch, hasRefresh := false, false
	for _, command := range plugin.Commands {
		if command.View != "" || command.UIView != "" || command.Execution != "direct" {
			return false
		}
		switch command.ID {
		case "launch":
			if !command.SearchOnly || hasLaunch {
				return false
			}
			hasLaunch = true
		case "refresh":
			if command.SearchOnly || hasRefresh {
				return false
			}
			hasRefresh = true
		default:
			return false
		}
	}
	if !hasLaunch || !hasRefresh {
		return false
	}
	hasManifest := false
	backendCount := 0
	for _, file := range contents.Files {
		switch file {
		case "manifest.json":
			hasManifest = true
		case "icon.svg":
		case "backend/plugin", "backend/plugin.exe":
			backendCount++
		default:
			return false
		}
	}
	return hasManifest && backendCount == 1
}

func bundledBaselinePath(root, id string) string {
	return filepath.Join(root, ".sinan-state", "bundled-plugins", id)
}

func readBundledBaseline(root, id string) string {
	data, err := os.ReadFile(bundledBaselinePath(root, id))
	if err != nil {
		return ""
	}
	value := strings.TrimSpace(string(data))
	if !isHexFingerprint(value) {
		return ""
	}
	return value
}

func writeBundledBaseline(root, id, fingerprint string) error {
	if !isHexFingerprint(fingerprint) {
		return errors.New("invalid fingerprint")
	}
	path := bundledBaselinePath(root, id)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".baseline-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err = temp.WriteString(fingerprint + "\n"); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

func isHexFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
