package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sinan/internal/plugin/icon"
	"sinan/internal/plugin/manifest"
)

func TestBundledPluginArtwork(t *testing.T) {
	for _, name := range []string{"system-settings", "system-plugin-manager", "system-app-search"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("../../plugins", name)
			mf, err := manifest.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if mf.Icon == "" || icon.Load(dir, mf.Icon) == "" {
				t.Fatal("bundled icon missing or rejected")
			}
			p := &plugin{manifest: mf, dir: dir}
			if !strings.HasPrefix(p.info().Icon, "data:image/svg+xml;base64,") {
				t.Fatal("plugin info lost artwork")
			}
		})
	}
}

func TestPluginInfoMissingIconFallback(t *testing.T) {
	dir := t.TempDir()
	p := &plugin{manifest: manifest.Manifest{Icon: "missing.svg"}, dir: dir}
	if p.info().Icon != "" {
		t.Fatal("missing icon should fall back")
	}
	if err := os.WriteFile(filepath.Join(dir, "missing.svg"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if p.info().Icon != "" {
		t.Fatal("malformed icon should fall back")
	}
}

func TestSearchSnapshotAndCachedIconAvoidDiskReload(t *testing.T) {
	root := t.TempDir()
	source := t.TempDir()
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" rx="9" fill="#e9efff"/></svg>`
	if err := os.WriteFile(filepath.Join(source, "icon.svg"), []byte(svg), 0600); err != nil {
		t.Fatal(err)
	}
	rawManifest := `{"id":"example.cached-icon","name":"Cached Icon","version":"0.1.0","apiVersion":"1","icon":"icon.svg","runtime":{"kind":"declarative"},"contributes":{"commands":[{"id":"hello","title":"Hello","message":"ok"}]},"permissions":[],"activationEvents":["onCommand:hello"]}`
	if err := os.WriteFile(filepath.Join(source, "manifest.json"), []byte(rawManifest), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	info, err := m.Install(source, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.Icon, "data:image/svg+xml;base64,") {
		t.Fatal("expected icon loaded on install")
	}
	// Removing the icon file on disk verifies Snapshot serves the cached artwork.
	if err := os.Remove(filepath.Join(root, "example.cached-icon", "icon.svg")); err != nil {
		t.Fatal(err)
	}
	if got := m.Snapshot().Plugins[0].Icon; got != info.Icon {
		t.Fatal("snapshot did not serve cached icon")
	}
	searchPlugins := m.SearchSnapshot()
	if len(searchPlugins) != 1 || searchPlugins[0].ID != "example.cached-icon" || searchPlugins[0].Icon != "" || searchPlugins[0].Disabled {
		t.Fatalf("unexpected search snapshot: %+v", searchPlugins)
	}
	if avail := m.AvailablePlugins(); !avail["example.cached-icon"] {
		t.Fatalf("expected plugin available: %+v", avail)
	}
	if _, err := m.SetPluginEnabled("example.cached-icon", false); err != nil {
		t.Fatal(err)
	}
	if avail := m.AvailablePlugins(); avail["example.cached-icon"] {
		t.Fatalf("expected disabled plugin unavailable: %+v", avail)
	}
	if searchPlugins = m.SearchSnapshot(); len(searchPlugins) != 1 || !searchPlugins[0].Disabled {
		t.Fatalf("expected disabled flag in search snapshot: %+v", searchPlugins)
	}
}
