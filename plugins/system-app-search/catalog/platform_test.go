package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	protocol "sinan/packages/plugin-protocol"
)

func TestPlatformRoots(t *testing.T) {
	home := t.TempDir()
	data := filepath.Join(home, "data")
	common := filepath.Join(home, "common")
	userProfile := filepath.Join(home, "user")
	publicProfile := filepath.Join(home, "public")
	getenv := func(key string) string {
		return map[string]string{
			"APPDATA":       data,
			"PROGRAMDATA":   common,
			"USERPROFILE":   userProfile,
			"PUBLIC":        publicProfile,
			"XDG_DATA_HOME": data,
			"XDG_DATA_DIRS": common + ":relative:" + data,
		}[key]
	}
	homeDir := func() (string, error) { return home, nil }
	windows := defaultRoots("windows", getenv, homeDir)
	wantWindows := []string{
		filepath.Join(data, "Microsoft", "Windows", "Start Menu"),
		filepath.Join(common, "Microsoft", "Windows", "Start Menu"),
		filepath.Join(userProfile, "Desktop"),
		filepath.Join(publicProfile, "Desktop"),
		windowsAppsFolderRoot,
	}
	if !reflect.DeepEqual(windows, wantWindows) {
		t.Fatalf("windows roots = %v, want %v", windows, wantWindows)
	}
	// Redundant subdirectories are omitted while independent redirected folders stay.
	merged := mergeWindowsRoots([]string{
		filepath.Join(data, "Microsoft", "Windows", "Start Menu"),
		filepath.Join(data, "Microsoft", "Windows", "Start Menu", "Programs"),
		filepath.Join(home, "RedirectedPrograms"),
	})
	if len(merged) != 2 || merged[1] != filepath.Join(home, "RedirectedPrograms") {
		t.Fatalf("mergeWindowsRoots = %v", merged)
	}
	// XDG and macOS default roots use POSIX absolute paths.
	if runtime.GOOS == "windows" {
		return
	}
	darwin := defaultRoots("darwin", getenv, homeDir)
	wantDarwin := []string{
		"/Applications",
		"/System/Applications",
		"/System/Library/CoreServices/Applications",
		"/System/Library/CoreServices/Finder.app",
		filepath.Join(home, "Applications"),
	}
	if !reflect.DeepEqual(darwin, wantDarwin) {
		t.Fatal(darwin)
	}
	linux := defaultRoots("linux", getenv, homeDir)
	if !reflect.DeepEqual(linux, []string{filepath.Join(data, "applications"), filepath.Join(common, "applications"), filepath.Join(data, "applications")}) {
		t.Fatal(linux)
	}
	linux = defaultRoots("linux", func(string) string { return "" }, homeDir)
	if len(linux) != 3 || linux[0] != filepath.Join(home, ".local", "share", "applications") {
		t.Fatal(linux)
	}
}

func TestDesktopMetadata(t *testing.T) {
	base := "[Desktop Entry]\nType=Application\nName=Editor\nName[zh_CN]=编辑器\nExec=editor %F\n"
	lookup := func(string) (string, error) { return "", errors.New("missing") }
	for _, tc := range []struct {
		name, content string
		valid         bool
	}{
		{"localized", base, true},
		{"hidden", base + "Hidden=true\n", false},
		{"no-display", base + "NoDisplay=true\n", false},
		{"missing-executable", base + "TryExec=missing\n", false},
		{"other-desktop", base + "OnlyShowIn=KDE;\n", false},
		{"current-desktop", base + "OnlyShowIn=GNOME;\n", true},
		{"excluded-desktop", base + "NotShowIn=GNOME;\n", false},
		{"wrong-type", strings.Replace(base, "Type=Application", "Type=Link", 1), false},
		{"duplicate", base + "Name=Duplicate\n", false},
		{"missing-exec", strings.Replace(base, "Exec=editor %F", "", 1), false},
		{"dbus", strings.Replace(base, "Exec=editor %F", "DBusActivatable=true", 1), true},
		{"oversized", base + strings.Repeat("x", maxDesktopEntryBytes), false},
		{"actions-ignored", base + "[Desktop Action Hidden]\nName=Other\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta, err := desktopMetadata(strings.NewReader(tc.content), "zh_CN.UTF-8", "ubuntu:GNOME", lookup)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
			if tc.valid && meta.DisplayName != "编辑器" {
				t.Fatal(meta)
			}
		})
	}
	if got := desktopLocales("sr_RS.UTF-8@latin"); !reflect.DeepEqual(got, []string{"sr_RS@latin", "sr_RS", "sr@latin", "sr"}) {
		t.Fatal(got)
	}
}

func TestPlatformFileDiscoveryCacheAndLaunch(t *testing.T) {
	for _, target := range []struct{ platform, extension string }{{"windows", ".lnk"}, {"windows", ".exe"}, {"windows", ".appref-ms"}, {"linux", ".desktop"}} {
		t.Run(target.platform+target.extension, func(t *testing.T) {
			root, cache := t.TempDir(), t.TempDir()
			path := filepath.Join(root, "Editor"+target.extension)
			if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			// A directory with an application-file suffix must never become launchable.
			if err := os.Mkdir(filepath.Join(root, "Wrong"+target.extension), 0700); err != nil {
				t.Fatal(err)
			}
			c := NewWithCache([]string{root}, cache)
			c.platform = target.platform
			c.read = func(string) (metadata, error) { return metadata{Name: "Editor"}, nil }
			p := protocol.SearchParams{ProviderID: "applications", Query: "editor", Limit: 20}
			result, err := c.Search(context.Background(), p)
			if err != nil || len(result.Items) != 1 {
				t.Fatalf("discovery: %v %+v", err, result)
			}
			launched := ""
			c.launch = func(_ context.Context, path string) error { launched = path; return nil }
			if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: path}); err == nil {
				t.Fatal("accepted raw path")
			}
			if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: result.Items[0].ID}); err != nil || launched != path {
				t.Fatal("indexed file launch failed", err)
			}
			restored := NewWithCache([]string{root}, cache)
			if !restored.indexed || len(restored.apps) != 1 || restored.apps[0].ID != result.Items[0].ID {
				t.Fatal("file snapshot not restored")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			launched = ""
			if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: result.Items[0].ID}); err == nil || launched != "" {
				t.Fatal("removed file launched")
			}
		})
	}
}

func TestDesktopUserEntryMasksSystemEntry(t *testing.T) {
	userRoot, systemRoot := t.TempDir(), t.TempDir()
	for _, root := range []string{userRoot, systemRoot} {
		if err := os.WriteFile(filepath.Join(root, "editor.desktop"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := New([]string{userRoot, systemRoot})
	c.platform = "linux"
	c.read = func(path string) (metadata, error) {
		if filepath.Dir(path) == userRoot {
			return metadata{}, errors.New("hidden user entry")
		}
		return metadata{Name: "Editor"}, nil
	}
	result, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "editor", Limit: 20})
	if err != nil || len(result.Items) != 0 {
		t.Fatalf("hidden entry did not mask system app: %v", err)
	}
}

func TestPlatformWindowsDiscoveryFilteringAndAppsFolder(t *testing.T) {
	base := t.TempDir()
	startMenu := filepath.Join(base, "Start Menu")
	programs := filepath.Join(startMenu, "Programs")
	startup := filepath.Join(programs, "Startup")
	desktop := filepath.Join(base, "Desktop")
	desktopSub := filepath.Join(desktop, "Subfolder")
	targets := filepath.Join(base, "Targets")
	for _, dir := range []string{startup, desktopSub, targets} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Target binaries and non-executable files referenced by simulated .lnk entries.
	editorExe := filepath.Join(targets, "editor.exe")
	desktopExe := filepath.Join(targets, "desktop-tool.exe")
	uninstallExe := filepath.Join(targets, "unins000.exe")
	readmePDF := filepath.Join(targets, "readme.pdf")
	notesTxt := filepath.Join(targets, "notes.txt")
	for _, path := range []string{editorExe, desktopExe, uninstallExe, readmePDF, notesTxt} {
		writeFixture(path)
	}

	// Start menu entries.
	startEditor := filepath.Join(programs, "Editor.lnk")
	startStartup := filepath.Join(startup, "AutoStart.lnk")
	startUninstall := filepath.Join(programs, "Uninstall Editor.lnk")
	startUninsTarget := filepath.Join(programs, "Remove Tool.lnk")
	startReadme := filepath.Join(programs, "Editor Manual.lnk")
	startExplorer := filepath.Join(programs, "File Explorer.lnk")
	startClickOnce := filepath.Join(programs, "CompanyPortal.appref-ms")
	startDead := filepath.Join(programs, "BrokenLink.lnk")

	// Desktop entries (shallow root).
	deskDupEditor := filepath.Join(desktop, "Editor.lnk")
	deskProfileEditor := filepath.Join(desktop, "Editor Work.lnk")
	deskOnly := filepath.Join(desktop, "Desktop Tool.lnk")
	deskNotes := filepath.Join(desktop, "Notes.lnk")
	deskFolder := filepath.Join(desktop, "Targets Folder.lnk")
	deskNested := filepath.Join(desktopSub, "NestedTool.lnk")

	for _, path := range []string{
		startEditor, startStartup, startUninstall, startUninsTarget, startReadme, startExplorer, startClickOnce, startDead,
		deskDupEditor, deskProfileEditor, deskOnly, deskNotes, deskFolder, deskNested,
	} {
		writeFixture(path)
	}

	cacheDir := t.TempDir()
	roots := []string{startMenu, desktop, windowsAppsFolderRoot}
	c := NewWithCache(roots, cacheDir)
	c.platform = "windows"
	c.shallowRoots = map[string]bool{normalizeWindowsPath(desktop): true}
	c.read = func(path string) (metadata, error) {
		if path == startExplorer {
			return metadata{DisplayName: "文件资源管理器", Name: "File Explorer"}, nil
		}
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		return metadata{DisplayName: name, Name: name}, nil
	}
	c.inspect = func(path string) shortcutInfo {
		switch path {
		case startEditor, deskDupEditor:
			return shortcutInfo{TargetPath: editorExe, Exists: true}
		case deskProfileEditor:
			return shortcutInfo{TargetPath: editorExe, Arguments: "--profile work", Exists: true}
		case startStartup, deskNested, deskOnly:
			return shortcutInfo{TargetPath: desktopExe, Exists: true}
		case startUninsTarget:
			return shortcutInfo{TargetPath: uninstallExe, Exists: true}
		case startReadme:
			return shortcutInfo{TargetPath: readmePDF, Exists: true}
		case deskNotes:
			return shortcutInfo{TargetPath: notesTxt, Exists: true}
		case deskFolder:
			return shortcutInfo{TargetPath: targets, Exists: true, IsDir: true}
		case startDead:
			return shortcutInfo{TargetPath: filepath.Join(targets, "missing.exe"), Exists: false}
		case startExplorer:
			// Shell PIDL shortcut exposes no filesystem target path.
			return shortcutInfo{}
		default:
			return shortcutInfo{}
		}
	}
	settingsPath := windowsAppsFolderPrefix + "windows.immersivecontrolpanel_cw5n1h2txyewy!microsoft.windows.immersivecontrolpanel"
	c.extra = func(context.Context) []extraApplication {
		return []extraApplication{
			{Path: settingsPath, Title: "设置", Subtitle: windowsAppsFolderSubtitle, Names: []string{"Settings"}, Packaged: true},
			{Path: windowsAppsFolderPrefix + "Dup.Editor_1234!App", Title: "Editor", TargetPath: editorExe, Packaged: false},
			{Path: windowsAppsFolderPrefix + "Dup.Explorer", Title: "文件资源管理器", Packaged: false},
			{Path: windowsAppsFolderPrefix + `..\escape`, Title: "BadApp", Packaged: true},
		}
	}

	if err := c.refresh(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	indexedPaths := map[string]Application{}
	for _, app := range c.apps {
		indexedPaths[app.Path] = app
	}
	for _, want := range []string{startEditor, deskProfileEditor, deskOnly, startExplorer, startClickOnce, settingsPath} {
		if _, ok := indexedPaths[want]; !ok {
			t.Fatalf("missing expected Windows app %q; indexed=%v", want, c.apps)
		}
	}
	for _, unwanted := range []string{
		startStartup, startUninstall, startUninsTarget, startReadme, startDead,
		deskDupEditor, deskNotes, deskFolder, deskNested,
		windowsAppsFolderPrefix + "Dup.Editor_1234!App",
		windowsAppsFolderPrefix + "Dup.Explorer",
		windowsAppsFolderPrefix + `..\escape`,
	} {
		if _, ok := indexedPaths[unwanted]; ok {
			t.Fatalf("unexpected Windows app indexed: %q", unwanted)
		}
	}

	// Localized Chinese display name and original English filename both match.
	for _, q := range []string{"文件资源管理器", "wjzyglq", "file explorer"} {
		res, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: q, Limit: 20})
		if err != nil || len(res.Items) != 1 || res.Items[0].Title != "文件资源管理器" {
			t.Fatalf("localized Windows search %q failed: err=%v res=%+v", q, err, res)
		}
	}

	// UWP / AppsFolder entry matches, displays clean subtitle, validates before launch, and persists in snapshot.
	res, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "设置", Limit: 20})
	if err != nil || len(res.Items) != 1 || res.Items[0].Subtitle != windowsAppsFolderSubtitle {
		t.Fatalf("AppsFolder search failed: err=%v res=%+v", err, res)
	}
	launched := ""
	c.launch = func(_ context.Context, path string) error { launched = path; return nil }
	c.validateExtra = func(path string) bool { return path == settingsPath }
	if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: res.Items[0].ID}); err != nil || launched != settingsPath {
		t.Fatalf("AppsFolder launch failed: err=%v launched=%q", err, launched)
	}
	launched = ""
	c.validateExtra = func(string) bool { return false }
	if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: res.Items[0].ID}); err == nil || launched != "" {
		t.Fatalf("removed AppsFolder app launched: err=%v launched=%q", err, launched)
	}

	// Snapshot restores both file entries and shell:AppsFolder entries.
	restored := NewWithCache(roots, cacheDir)
	if !restored.indexed || len(restored.apps) != len(c.apps) {
		t.Fatalf("Windows snapshot not restored: indexed=%v got=%d want=%d", restored.indexed, len(restored.apps), len(c.apps))
	}
	// Without windowsAppsFolderRoot in roots, a cache containing shell:AppsFolder entries is rejected.
	if validDiskApplication(diskApplication{
		ID:    indexedPaths[settingsPath].ID,
		Path:  settingsPath,
		Title: "设置",
		Names: []string{"设置"},
		Stamp: "appsfolder:设置:" + settingsPath,
		At:    c.cache[settingsPath].at,
	}, []string{startMenu}) {
		t.Fatal("accepted shell:AppsFolder cache entry without AppsFolder root")
	}
}
