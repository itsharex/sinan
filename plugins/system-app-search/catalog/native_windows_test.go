package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPlatformWindowsMetadataAndCancelledLaunch(t *testing.T) {
	meta, err := readMetadata(filepath.Join(t.TempDir(), "Text Editor.lnk"))
	if err != nil || meta.Name != "Text Editor" {
		t.Fatal(meta, err)
	}
	if _, err := readMetadata(filepath.Join(t.TempDir(), "Portal.appref-ms")); err != nil {
		t.Fatalf("appref-ms rejected: %v", err)
	}
	if _, err := readMetadata("command.cmd"); err == nil {
		t.Fatal("accepted non-application entry")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := launchApplication(ctx, "never-launched.exe"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPlatformWindowsShortcutInspectionAndAppsFolder(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	iconPath := filepath.Join(dir, "tool.ico")
	writePlatformIcon(t, iconPath)

	validLink := filepath.Join(dir, "ValidTool.lnk")
	writePlatformShortcut(t, validLink, executable, iconPath)
	info := inspectApplicationEntry(validLink)
	gotStat, gotErr := os.Stat(info.TargetPath)
	wantStat, wantErr := os.Stat(executable)
	sameTarget := info.TargetPath != "" && gotErr == nil && wantErr == nil && os.SameFile(gotStat, wantStat)
	if !info.Exists || info.IsDir || !sameTarget {
		t.Fatalf("valid shortcut inspection failed: %+v (want %s)", info, executable)
	}

	dirLink := filepath.Join(dir, "FolderShortcut.lnk")
	writePlatformShortcut(t, dirLink, dir, iconPath)
	dirInfo := inspectApplicationEntry(dirLink)
	if !dirInfo.Exists || !dirInfo.IsDir {
		t.Fatalf("directory shortcut inspection failed: %+v", dirInfo)
	}

	meta, err := readMetadata(validLink)
	if err != nil || meta.DisplayName == "" || meta.Name != "ValidTool" {
		t.Fatalf("shortcut metadata failed: meta=%+v err=%v", meta, err)
	}

	if validatePlatformApplication(windowsAppsFolderPrefix + "Sinan.NonExistent.App_0000000000000!App") {
		t.Fatal("non-existent AppsFolder entry validated")
	}
	if validatePlatformApplication(windowsAppsFolderPrefix + `..\escape`) {
		t.Fatal("invalid AppsFolder path validated")
	}

	// Read-only Shell enumeration of FOLDERID_AppsFolder; never launches any app.
	items := discoverPlatformApplications(context.Background())
	for _, item := range items {
		if !validWindowsAppsFolderPath(item.Path) || item.Title == "" {
			t.Fatalf("invalid AppsFolder item returned: %+v", item)
		}
	}
	if len(items) > 0 {
		if !validatePlatformApplication(items[0].Path) {
			t.Fatalf("discovered AppsFolder item failed validation: %+v", items[0])
		}
		if icon := readIcon(items[0].Path); icon != "" {
			decodePlatformIcon(t, icon)
		}
	}
}
