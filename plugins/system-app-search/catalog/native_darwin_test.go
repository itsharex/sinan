//go:build darwin && cgo

package catalog

import (
	"context"
	"os"
	"path/filepath"
	protocol "sinan/packages/plugin-protocol"
	"testing"
)

func TestNativeBundleMetadataAndUserDirectoryWithoutEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example.app")
	os.MkdirAll(filepath.Join(path, "Contents"), 0700)
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleIdentifier</key><string>test.sinan.example</string><key>CFBundleDisplayName</key><string>测试应用</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(path, "Contents", "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	meta, err := readMetadata(path)
	if err != nil || meta.DisplayName != "测试应用" {
		t.Fatalf("native metadata: %v", err)
	}
	t.Setenv("HOME", "")
	roots := DefaultRoots()
	if len(roots) != 5 || roots[3] != "/System/Library/CoreServices/Finder.app" || !filepath.IsAbs(roots[4]) {
		t.Fatalf("sanitized environment lost expected macOS roots: %v", roots)
	}
}

func TestNativeFinderBundleDiscoveryAndSnapshot(t *testing.T) {
	root := t.TempDir()
	finder := filepath.Join(root, "Finder.app")
	resources := filepath.Join(finder, "Contents", "Resources")
	if err := os.MkdirAll(resources, 0700); err != nil {
		t.Fatal(err)
	}
	plist := `<plist version="1.0"><dict><key>CFBundlePackageType</key><string>FNDR</string><key>CFBundleIdentifier</key><string>com.apple.finder</string><key>CFBundleDisplayName</key><string>Finder</string><key>CFBundleName</key><string>Finder</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(finder, "Contents", "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	table := `<plist version="1.0"><dict><key>zh_CN</key><dict><key>CFBundleDisplayName</key><string>访达</string><key>CFBundleName</key><string>访达</string></dict><key>en</key><dict><key>CFBundleDisplayName</key><string>Finder</string><key>CFBundleName</key><string>Finder</string></dict></dict></plist>`
	if err := os.WriteFile(filepath.Join(resources, "InfoPlist.loctable"), []byte(table), 0600); err != nil {
		t.Fatal(err)
	}

	// Non-Finder bundles using FNDR must still be rejected.
	impostor := filepath.Join(root, "Impostor.app")
	if err := os.MkdirAll(filepath.Join(impostor, "Contents"), 0700); err != nil {
		t.Fatal(err)
	}
	impostorPlist := `<plist version="1.0"><dict><key>CFBundlePackageType</key><string>FNDR</string><key>CFBundleIdentifier</key><string>test.sinan.impostor</string><key>CFBundleDisplayName</key><string>Impostor</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(impostor, "Contents", "Info.plist"), []byte(impostorPlist), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readMetadata(impostor); err == nil {
		t.Fatal("accepted non-Finder FNDR bundle")
	}

	cacheDir := t.TempDir()
	c := NewWithCache([]string{finder}, cacheDir)
	result, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "finder", Limit: 20})
	if err != nil || len(result.Items) != 1 || result.Items[0].Subtitle != finder {
		t.Fatalf("finder discovery failed: err=%v result=%+v", err, result)
	}
	if result.Items[0].Title != "Finder" && result.Items[0].Title != "访达" {
		t.Fatalf("unexpected finder title: %q", result.Items[0].Title)
	}
	restored := NewWithCache([]string{finder}, cacheDir)
	if !restored.indexed || len(restored.apps) != 1 || restored.apps[0].Path != finder {
		t.Fatalf("finder snapshot not restored: indexed=%v apps=%+v", restored.indexed, restored.apps)
	}

	const systemFinder = "/System/Library/CoreServices/Finder.app"
	if _, err := os.Stat(systemFinder); err == nil {
		meta, err := readMetadata(systemFinder)
		if err != nil || meta.BundleID != "com.apple.finder" {
			t.Fatalf("system Finder metadata: meta=%+v err=%v", meta, err)
		}
		sys := New([]string{systemFinder})
		sysResult, err := sys.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "finder", Limit: 20})
		if err != nil || len(sysResult.Items) != 1 || sysResult.Items[0].Subtitle != systemFinder {
			t.Fatalf("system Finder search: err=%v result=%+v", err, sysResult)
		}
		if sysResult.Items[0].Title == "访达" {
			for _, q := range []string{"访达", "fangda", "fd"} {
				zhResult, err := sys.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: q, Limit: 20})
				if err != nil || len(zhResult.Items) != 1 {
					t.Fatalf("system Finder zh query %q: err=%v result=%+v", q, err, zhResult)
				}
			}
		}
	}
}

func TestNativeLocalizedLoctableAndSymlink(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Localized.app")
	resources := filepath.Join(path, "Contents", "Resources")
	os.MkdirAll(resources, 0700)
	plist := `<plist version="1.0"><dict><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleIdentifier</key><string>test.sinan.localized</string><key>CFBundleDisplayName</key><string>Example</string></dict></plist>`
	os.WriteFile(filepath.Join(path, "Contents", "Info.plist"), []byte(plist), 0600)
	table := `<plist version="1.0"><dict><key>zh_CN</key><dict><key>CFBundleDisplayName</key><string>本地化示例</string></dict><key>en</key><dict><key>CFBundleDisplayName</key><string>Example</string></dict></dict></plist>`
	os.WriteFile(filepath.Join(resources, "InfoPlist.loctable"), []byte(table), 0600)
	alias := filepath.Join(root, "Entry.app")
	os.Symlink(path, alias)
	meta, err := readMetadata(alias)
	if err != nil || meta.DisplayName == "" {
		t.Fatalf("symlink metadata: %v", err)
	}
	// The actual name follows the user's system language, never the RPC LANG variable.
	if meta.DisplayName != "Example" && meta.DisplayName != "本地化示例" {
		t.Fatal("unexpected localized title")
	}
}

func TestPinyinAndInitialsMatching(t *testing.T) {
	c, _ := fixture(t)
	for _, query := range []string{"jisuanqi", "JSQ", "jisuan", "ji suan qi"} {
		result, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: query, Limit: 20})
		if err != nil || len(result.Items) != 1 {
			t.Fatalf("pinyin %s: %v (%d results)", query, err, len(result.Items))
		}
	}
	for _, query := range []string{"weixin", "wx"} {
		matched := false
		for _, name := range searchNames("微信") {
			matched = matched || match(name, query) > 0
		}
		if !matched {
			t.Fatalf("pinyin alias %s missing", query)
		}
	}
}
