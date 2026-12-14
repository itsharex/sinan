package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"sinan/internal/kernel"
)

const testBundledIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" rx="9" fill="#e9efff"/></svg>`

var (
	builtAppSearchOnce  sync.Once
	builtAppSearchBytes []byte
	builtAppSearchErr   error
)

func testAppSearchBinary(t *testing.T) (string, []byte) {
	t.Helper()
	entry := "backend/plugin"
	if runtime.GOOS == "windows" {
		entry += ".exe"
	}
	builtAppSearchOnce.Do(func() {
		dir, err := os.MkdirTemp("", "sinan-app-search-test-bin-")
		if err != nil {
			builtAppSearchErr = err
			return
		}
		defer os.RemoveAll(dir)
		out := filepath.Join(dir, filepath.Base(entry))
		cmd := exec.Command("go", "build", "-o", out, "../../plugins/system-app-search/cmd")
		if output, err := cmd.CombinedOutput(); err != nil {
			builtAppSearchErr = fmt.Errorf("build app-search fixture: %w: %s", err, output)
			return
		}
		builtAppSearchBytes, builtAppSearchErr = os.ReadFile(out)
	})
	if builtAppSearchErr != nil {
		t.Fatal(builtAppSearchErr)
	}
	return entry, builtAppSearchBytes
}

func settingsManifest(version, title string) []byte {
	return []byte(fmt.Sprintf(`{"id":"system.settings","name":%q,"version":%q,"apiVersion":"1","icon":"icon.svg","runtime":{"kind":"declarative"},"contributes":{"commands":[{"id":"open","title":%q,"view":"settings"}]},"permissions":[],"activationEvents":["onCommand:open"]}`, title, version, title))
}

func managerManifest(version, title string) []byte {
	return []byte(fmt.Sprintf(`{"id":"system.plugin-manager","name":%q,"version":%q,"apiVersion":"1","icon":"icon.svg","runtime":{"kind":"declarative"},"contributes":{"commands":[{"id":"open","title":%q,"view":"manager"}]},"permissions":[],"activationEvents":["onCommand:open"]}`, title, version, title))
}

func appSearchManifest(version, entry string) []byte {
	return []byte(fmt.Sprintf(`{"id":"system.app-search","name":"应用检索","version":%q,"apiVersion":"1","icon":"icon.svg","runtime":{"kind":"process","entry":%q},"contributes":{"commands":[{"id":"launch","title":"打开应用","execution":"direct","searchOnly":true},{"id":"refresh","title":"刷新应用索引","execution":"direct"}],"searchProviders":[{"id":"applications","minLength":1}],"settings":[{"id":"directories","title":"额外应用目录","type":"directory-list"}]},"permissions":["applications.read","applications.launch"],"activationEvents":["onSearch","onCommand:launch","onCommand:refresh"]}`, version, entry))
}

func pluginByID(t *testing.T, manager *kernel.Manager, id string) kernel.PluginInfo {
	t.Helper()
	for _, plugin := range manager.Snapshot().Plugins {
		if plugin.ID == id {
			return plugin
		}
	}
	t.Fatalf("plugin %s not installed", id)
	return kernel.PluginInfo{}
}

func TestBundledFirstRunInstallsAndSkipsSameOrOlderVersion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	bundle := fstest.MapFS{
		"bundled/system.settings/manifest.json":       {Data: settingsManifest("0.5.0", "设置")},
		"bundled/system.settings/icon.svg":            {Data: []byte(testBundledIcon)},
		"bundled/system.plugin-manager/manifest.json": {Data: managerManifest("0.9.2", "插件中心")},
		"bundled/system.plugin-manager/icon.svg":      {Data: []byte(testBundledIcon)},
	}
	if err := syncPlugins(manager, bundle); err != nil {
		t.Fatal(err)
	}
	if got := len(manager.Snapshot().Plugins); got != 2 {
		t.Fatalf("installed %d plugins", got)
	}
	for _, id := range []string{"system.settings", "system.plugin-manager"} {
		if readBundledBaseline(root, id) == "" {
			t.Fatalf("missing baseline for %s", id)
		}
	}
	// Same version or downgrade must not overwrite an existing installation.
	bundle["bundled/system.settings/manifest.json"].Data = settingsManifest("0.5.0", "同版本改名")
	bundle["bundled/system.plugin-manager/manifest.json"].Data = managerManifest("0.9.1", "降级版本")
	if err := syncPlugins(manager, bundle); err != nil {
		t.Fatal(err)
	}
	if got := pluginByID(t, manager, "system.settings"); got.Name != "设置" || got.Version != "0.5.0" {
		t.Fatalf("same version overwrote settings: %+v", got)
	}
	if got := pluginByID(t, manager, "system.plugin-manager"); got.Name != "插件中心" || got.Version != "0.9.2" {
		t.Fatalf("older version downgraded manager: %+v", got)
	}
}

func TestBundledUpgradesManagedPluginsAndPreservesSettings(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	entry, bin := testAppSearchBinary(t)
	bundle := fstest.MapFS{
		"bundled/system.app-search/manifest.json":     {Data: appSearchManifest("0.5.0", entry)},
		"bundled/system.app-search/icon.svg":          {Data: []byte(testBundledIcon)},
		"bundled/system.app-search/" + entry:          {Data: bin},
		"bundled/system.settings/manifest.json":       {Data: settingsManifest("0.5.0", "设置")},
		"bundled/system.settings/icon.svg":            {Data: []byte(testBundledIcon)},
		"bundled/system.plugin-manager/manifest.json": {Data: managerManifest("0.9.2", "插件中心")},
		"bundled/system.plugin-manager/icon.svg":      {Data: []byte(testBundledIcon)},
	}
	if err := syncPlugins(manager, bundle); err != nil {
		t.Fatal(err)
	}
	extraDir := t.TempDir()
	snapshot, err := manager.PluginSettings("system.app-search")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SavePluginSettings("system.app-search", snapshot.Revision, map[string][]string{"directories": {extraDir}}); err != nil {
		t.Fatal(err)
	}
	oldBaseline := readBundledBaseline(root, "system.app-search")
	// Upgrade all three bundled plugins, including a new release file to
	// confirm baseline matching does not depend on a frozen file list.
	bundle["bundled/system.app-search/manifest.json"].Data = appSearchManifest("0.5.1", entry)
	bundle["bundled/system.settings/manifest.json"].Data = settingsManifest("0.6.0", "设置")
	bundle["bundled/system.settings/NOTICE.txt"] = &fstest.MapFile{Data: []byte("release-metadata")}
	bundle["bundled/system.plugin-manager/manifest.json"].Data = managerManifest("0.9.3", "插件中心")
	if err := syncPlugins(manager, bundle); err != nil {
		t.Fatal(err)
	}
	// A subsequent upgrade of the non-flat settings package must succeed via
	// the recorded baseline even though it now carries NOTICE.txt.
	bundle["bundled/system.settings/manifest.json"].Data = settingsManifest("0.6.1", "设置")
	if err := syncPlugins(manager, bundle); err != nil {
		t.Fatalf("second baseline-tracked upgrade failed: %v", err)
	}
	if got := pluginByID(t, manager, "system.app-search"); got.Version != "0.5.1" {
		t.Fatalf("app-search version = %s, want 0.5.1", got.Version)
	}
	if got := pluginByID(t, manager, "system.settings"); got.Version != "0.6.1" {
		t.Fatalf("settings version = %s, want 0.6.1", got.Version)
	}
	if got := pluginByID(t, manager, "system.plugin-manager"); got.Version != "0.9.3" {
		t.Fatalf("plugin-manager version = %s, want 0.9.3", got.Version)
	}
	newBaseline := readBundledBaseline(root, "system.app-search")
	if newBaseline == "" || newBaseline == oldBaseline {
		t.Fatalf("app-search baseline was not updated: old=%q new=%q", oldBaseline, newBaseline)
	}
	saved, err := manager.PluginSettings("system.app-search")
	if err != nil || len(saved.Values["directories"]) != 1 || saved.Values["directories"][0] != extraDir {
		t.Fatalf("user settings lost after bundled upgrade: %+v %v", saved, err)
	}
}

func TestBundledUpgradesLegacyPreBaselineSnapshots(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	entry, bin := testAppSearchBinary(t)

	// Simulate legacy installations created before host baselines existed.
	installLegacy := func(id string, files map[string][]byte, native bool) {
		t.Helper()
		src := filepath.Join(t.TempDir(), id)
		for rel, data := range files {
			target := filepath.Join(src, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				t.Fatal(err)
			}
			mode := os.FileMode(0600)
			if strings.HasPrefix(rel, "backend/") {
				mode = 0700
			}
			if err := os.WriteFile(target, data, mode); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := manager.Install(src, native); err != nil {
			t.Fatal(err)
		}
	}
	installLegacy("system.app-search", map[string][]byte{
		"manifest.json": appSearchManifest("0.5.0", entry),
		"icon.svg":      []byte(testBundledIcon),
		entry:           bin,
	}, true)
	installLegacy("system.settings", map[string][]byte{
		"manifest.json": settingsManifest("0.5.0", "设置"),
		"icon.svg":      []byte(testBundledIcon),
	}, false)
	installLegacy("system.plugin-manager", map[string][]byte{
		"manifest.json": managerManifest("0.9.2", "插件中心"),
		"icon.svg":      []byte(testBundledIcon),
	}, false)
	if readBundledBaseline(root, "system.app-search") != "" {
		t.Fatal("legacy install unexpectedly had a baseline")
	}

	bundle := fstest.MapFS{
		"bundled/system.app-search/manifest.json":     {Data: appSearchManifest("0.5.1", entry)},
		"bundled/system.app-search/icon.svg":          {Data: []byte(testBundledIcon)},
		"bundled/system.app-search/" + entry:          {Data: bin},
		"bundled/system.settings/manifest.json":       {Data: settingsManifest("0.6.0", "设置")},
		"bundled/system.settings/icon.svg":            {Data: []byte(testBundledIcon)},
		"bundled/system.plugin-manager/manifest.json": {Data: managerManifest("0.9.3", "插件中心")},
		"bundled/system.plugin-manager/icon.svg":      {Data: []byte(testBundledIcon)},
	}
	if err := syncPlugins(manager, bundle); err != nil {
		t.Fatal(err)
	}
	if got := pluginByID(t, manager, "system.app-search").Version; got != "0.5.1" {
		t.Fatalf("legacy app-search version = %s, want 0.5.1", got)
	}
	if got := pluginByID(t, manager, "system.settings").Version; got != "0.6.0" {
		t.Fatalf("legacy settings version = %s, want 0.6.0", got)
	}
	if got := pluginByID(t, manager, "system.plugin-manager").Version; got != "0.9.3" {
		t.Fatalf("legacy plugin-manager version = %s, want 0.9.3", got)
	}
	for _, id := range bundledPluginIDs {
		if readBundledBaseline(root, id) == "" {
			t.Fatalf("baseline not recorded after legacy upgrade for %s", id)
		}
	}
}

func TestBundledPreservesLocalModificationsAndExtraEntries(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	entry, bin := testAppSearchBinary(t)

	// 1. Managed plugin modified on disk after baseline recording.
	initial := fstest.MapFS{
		"bundled/system.settings/manifest.json": {Data: settingsManifest("0.5.0", "设置")},
		"bundled/system.settings/icon.svg":      {Data: []byte(testBundledIcon)},
	}
	if err := syncPlugins(manager, initial); err != nil {
		t.Fatal(err)
	}
	customIcon := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" rx="9" fill="#ffffff"/></svg>`
	if err := os.WriteFile(filepath.Join(root, "system.settings", "icon.svg"), []byte(customIcon), 0600); err != nil {
		t.Fatal(err)
	}
	// Reload in a fresh manager so current.Changed is false while baseline mismatches.
	manager.Close()
	manager, err = kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	// 2. Pre-baseline app-search with an extra empty directory must not be overwritten.
	appSrc := filepath.Join(t.TempDir(), "app-search-custom")
	if err := os.MkdirAll(filepath.Join(appSrc, "backend"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(appSrc, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appSrc, "manifest.json"), appSearchManifest("0.5.0", entry), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appSrc, "icon.svg"), []byte(testBundledIcon), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appSrc, filepath.FromSlash(entry)), bin, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Install(appSrc, true); err != nil {
		t.Fatal(err)
	}

	// 3. Pre-baseline non-flat plugin-manager is left untouched for pluginmanager.Migrate.
	mgrSrc := filepath.Join(t.TempDir(), "legacy-manager")
	if err := os.MkdirAll(filepath.Join(mgrSrc, "frontend"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mgrSrc, "manifest.json"), managerManifest("0.6.0", "插件管理"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mgrSrc, "icon.svg"), []byte(testBundledIcon), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mgrSrc, "frontend", "index.tsx"), []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Install(mgrSrc, false); err != nil {
		t.Fatal(err)
	}

	upgrade := fstest.MapFS{
		"bundled/system.app-search/manifest.json":     {Data: appSearchManifest("0.5.1", entry)},
		"bundled/system.app-search/icon.svg":          {Data: []byte(testBundledIcon)},
		"bundled/system.app-search/" + entry:          {Data: bin},
		"bundled/system.settings/manifest.json":       {Data: settingsManifest("0.6.0", "设置")},
		"bundled/system.settings/icon.svg":            {Data: []byte(testBundledIcon)},
		"bundled/system.plugin-manager/manifest.json": {Data: managerManifest("0.9.3", "插件中心")},
		"bundled/system.plugin-manager/icon.svg":      {Data: []byte(testBundledIcon)},
	}
	err = syncPlugins(manager, upgrade)
	if err == nil {
		t.Fatal("modified bundled plugins were overwritten")
	}
	if !strings.Contains(err.Error(), "system.settings") || !strings.Contains(err.Error(), "system.app-search") {
		t.Fatalf("missing expected diagnostics: %v", err)
	}
	if strings.Contains(err.Error(), "system.plugin-manager") {
		t.Fatalf("legacy non-flat plugin-manager should defer to pluginmanager.Migrate: %v", err)
	}
	if got := pluginByID(t, manager, "system.settings").Version; got != "0.5.0" {
		t.Fatalf("modified settings upgraded to %s", got)
	}
	if data, readErr := os.ReadFile(filepath.Join(root, "system.settings", "icon.svg")); readErr != nil || string(data) != customIcon {
		t.Fatal("modified settings icon was not preserved")
	}
	if got := pluginByID(t, manager, "system.app-search").Version; got != "0.5.0" {
		t.Fatalf("custom app-search upgraded to %s", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "system.app-search", "notes")); statErr != nil {
		t.Fatal("extra local directory in app-search was removed")
	}
	if got := pluginByID(t, manager, "system.plugin-manager").Version; got != "0.6.0" {
		t.Fatalf("legacy non-flat plugin-manager unexpectedly changed to %s", got)
	}
}

func TestBundledUpgradeRollbackPreservesPreviousNativePlugin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	entry, bin := testAppSearchBinary(t)
	initial := fstest.MapFS{
		"bundled/system.app-search/manifest.json": {Data: appSearchManifest("0.5.0", entry)},
		"bundled/system.app-search/icon.svg":      {Data: []byte(testBundledIcon)},
		"bundled/system.app-search/" + entry:      {Data: bin},
	}
	if err := syncPlugins(manager, initial); err != nil {
		t.Fatal(err)
	}
	baselineBefore := readBundledBaseline(root, "system.app-search")
	broken := fstest.MapFS{
		"bundled/system.app-search/manifest.json": {Data: appSearchManifest("0.5.1", entry)},
		"bundled/system.app-search/icon.svg":      {Data: []byte(testBundledIcon)},
		"bundled/system.app-search/" + entry:      {Data: []byte("not-a-valid-binary")},
	}
	if err := syncPlugins(manager, broken); err == nil {
		t.Fatal("broken native bundled upgrade succeeded")
	}
	if got := pluginByID(t, manager, "system.app-search").Version; got != "0.5.0" {
		t.Fatalf("failed upgrade did not roll back to 0.5.0: %s", got)
	}
	if got := readBundledBaseline(root, "system.app-search"); got != baselineBefore {
		t.Fatalf("baseline changed after failed upgrade: got=%q want=%q", got, baselineBefore)
	}
}

func TestBundledEmptySourceAndCorruptDestination(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := syncPlugins(manager, fstest.MapFS{}); err != nil {
		t.Fatal(err)
	}
	// A corrupt destination must not be silently replaced by a first-run install.
	target := filepath.Join(root, "system.settings")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte("preserve corrupt local bytes")
	if err := os.WriteFile(filepath.Join(target, "manifest.json"), original, 0600); err != nil {
		t.Fatal(err)
	}
	bundle := fstest.MapFS{
		"bundled/system.settings/manifest.json":       {Data: settingsManifest("0.1.0", "Settings")},
		"bundled/system.settings/icon.svg":            {Data: []byte(testBundledIcon)},
		"bundled/system.plugin-manager/manifest.json": {Data: managerManifest("0.1.0", "Manager")},
		"bundled/system.plugin-manager/icon.svg":      {Data: []byte(testBundledIcon)},
	}
	if err := syncPlugins(manager, bundle); err == nil {
		t.Fatal("corrupt destination was accepted")
	}
	data, err := os.ReadFile(filepath.Join(target, "manifest.json"))
	if err != nil || string(data) != string(original) {
		t.Fatal("existing bytes changed")
	}
	if plugins := manager.Snapshot().Plugins; len(plugins) != 1 || plugins[0].ID != "system.plugin-manager" {
		t.Fatal("one broken plugin blocked an unrelated bundled plugin")
	}
}

func TestBundledShippedSnapshot(t *testing.T) {
	if _, err := bundledPlugins.ReadFile("bundled/system.app-search/manifest.json"); err != nil {
		t.Skip("裸 Go 测试没有生成发行快照；统一构建入口会生成并验证")
	}
	root := filepath.Join(t.TempDir(), "plugins")
	manager, err := kernel.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := syncBundledPlugins(manager); err != nil {
		t.Fatal(err)
	}
	if len(manager.Snapshot().Plugins) != 3 {
		t.Fatal("发行快照未包含三个可安装的内置插件")
	}
	for _, id := range bundledPluginIDs {
		if readBundledBaseline(root, id) == "" {
			t.Fatalf("missing baseline for shipped plugin %s", id)
		}
	}
	if err := syncBundledPlugins(manager); err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
}
