package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	protocol "sinan/packages/plugin-protocol"
)

func fixture(t *testing.T) (*Catalog, string) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"Visual Studio Code.app", "工具/计算器.app", ".Hidden.app", "Broken.app", "Visual Studio Code.app/Contents/Helper.app"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "Visual Studio Code.app"), filepath.Join(root, "ZAlias.app")); err != nil {
		t.Fatal(err)
	}
	c := New([]string{root, root, filepath.Join(root, "absent")})
	c.platform = "darwin"
	c.read = func(path string) (metadata, error) {
		if filepath.Base(path) == "Broken.app" {
			return metadata{}, errors.New("broken")
		}
		return metadata{Name: filepath.Base(path)}, nil
	}
	return c, root
}

func waitForRefresh(t *testing.T, c *Catalog) {
	t.Helper()
	c.mu.Lock()
	done := c.refreshing
	c.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("background refresh did not finish")
		}
	}
}
func expiredSearch(t *testing.T, c *Catalog, p protocol.SearchParams) (protocol.SearchResult, error) {
	t.Helper()
	c.mu.Lock()
	c.refreshed, c.checked = time.Time{}, time.Time{}
	c.mu.Unlock()
	if _, err := c.Search(context.Background(), p); err != nil {
		return protocol.SearchResult{}, err
	}
	waitForRefresh(t, c)
	return c.Search(context.Background(), p)
}

func TestDiscoveryMatchingAndStableIdentity(t *testing.T) {
	c, root := fixture(t)
	result, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "vsc", Limit: 20})
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("matching: %v %d", err, len(result.Items))
	}
	id := result.Items[0].ID
	if len(c.apps) != 2 {
		t.Fatalf("indexed nested, hidden, duplicate or broken bundle: %d", len(c.apps))
	}
	for _, query := range []string{"VISUAL", "studio code", "计算"} {
		result, err = c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: query, Limit: 1})
		if err != nil || len(result.Items) != 1 {
			t.Fatalf("query %s: %v", query, err)
		}
	}
	if _, err = c.Execute(context.Background(), protocol.CommandParams{CommandID: "refresh"}); err != nil {
		t.Fatal(err)
	}
	result, _ = c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "vsc", Limit: 20})
	if result.Items[0].ID != id || result.Items[0].Subtitle != filepath.Join(root, "Visual Studio Code.app") {
		t.Fatal("unstable identity")
	}
}

func TestLaunchOnlyIndexedExistingApplication(t *testing.T) {
	c, root := fixture(t)
	launched := ""
	c.launch = func(_ context.Context, path string) error { launched = path; return nil }
	result, _ := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "vsc", Limit: 20})
	for _, input := range []string{"/Applications/Other.app", "$(touch /tmp/sinan-should-not-exist)", "../escape"} {
		if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: input}); err == nil {
			t.Fatal("accepted arbitrary launch input")
		}
	}
	res, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: result.Items[0].ID})
	if err != nil || !res.Dismiss || launched != filepath.Join(root, "Visual Studio Code.app") {
		t.Fatal("indexed launch failed")
	}
	launched = ""
	os.RemoveAll(filepath.Join(root, "Visual Studio Code.app"))
	if _, err = c.Execute(context.Background(), protocol.CommandParams{CommandID: "launch", Input: result.Items[0].ID}); err == nil || launched != "" {
		t.Fatal("launched removed application")
	}
}

func TestCancellationPreservesSnapshotAndRefresh(t *testing.T) {
	c, root := fixture(t)
	c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "vsc", Limit: 20})
	before := len(c.apps)
	ctx, cancel := context.WithCancel(context.Background())
	c.read = func(string) (metadata, error) { cancel(); return metadata{}, nil }
	if _, err := c.Execute(ctx, protocol.CommandParams{CommandID: "refresh"}); err == nil || len(c.apps) != before {
		t.Fatal("cancelled refresh replaced snapshot")
	}
	c.read = func(path string) (metadata, error) { return metadata{Name: filepath.Base(path)}, nil }
	os.MkdirAll(filepath.Join(root, "New.app"), 0700)
	result, err := expiredSearch(t, c, protocol.SearchParams{ProviderID: "applications", Query: "New", Limit: 20})
	if err != nil || len(result.Items) != 1 {
		t.Fatal("expired index not refreshed")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "new", Limit: 20})
		})
	}
	wg.Wait()
}

func TestIncrementalRefreshReusesMetadataAndInvalidatesChangedBundles(t *testing.T) {
	c, root := fixture(t)
	reads := 0
	original := c.read
	c.read = func(path string) (metadata, error) { reads++; return original(path) }
	p := protocol.SearchParams{ProviderID: "applications", Query: "vsc", Limit: 20}
	c.Search(context.Background(), p)
	baseline := reads
	path := filepath.Join(root, "Visual Studio Code.app")
	c.icons[path] = "cached-icon"
	expiredSearch(t, c, p)
	// Broken bundles are retried, while the two valid applications reuse metadata.
	if reads != baseline+1 || c.icons[path] != "cached-icon" {
		t.Fatal("unchanged metadata or icon not reused")
	}
	os.Chtimes(path, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	expiredSearch(t, c, p)
	if reads != baseline+3 || c.icons[path] == "cached-icon" {
		t.Fatal("changed application not invalidated")
	}
	reads = 0
	if _, err := c.Execute(context.Background(), protocol.CommandParams{CommandID: "refresh"}); err != nil || reads != 3 {
		t.Fatal("manual refresh did not bypass cache")
	}
	os.RemoveAll(path)
	result, err := expiredSearch(t, c, p)
	if err != nil || len(result.Items) != 0 {
		t.Fatal("removed application remained indexed")
	}
}

func TestConfiguredDirectorySymlinkIsTraversed(t *testing.T) {
	c, root := fixture(t)
	alias := filepath.Join(t.TempDir(), "Applications")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	c.roots = []string{alias}
	result, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "vsc", Limit: 20})
	if err != nil || len(result.Items) != 1 {
		t.Fatal("configured directory link was not scanned", err)
	}
}

func TestConcurrentColdIconLoadingAndCancellation(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Alpha Tool.app", "Beta Tool.app", "Gamma Tool.app"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	c := New([]string{root})
	c.platform = "darwin"
	c.read = func(path string) (metadata, error) {
		return metadata{Name: filepath.Base(path)}, nil
	}
	var mu sync.Mutex
	calls := map[string]int{}
	c.icon = func(path string) string {
		mu.Lock()
		calls[path]++
		mu.Unlock()
		return "icon:" + filepath.Base(path)
	}
	result, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "tool", Limit: 20})
	if err != nil || len(result.Items) != 3 {
		t.Fatalf("expected 3 apps, got err=%v len=%d", err, len(result.Items))
	}
	for _, item := range result.Items {
		if item.Icon != "icon:"+filepath.Base(item.Subtitle) {
			t.Fatalf("unexpected icon for %s: %q", item.Title, item.Icon)
		}
	}
	// Second search should serve all icons from memory cache.
	if _, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "tool", Limit: 20}); err != nil {
		t.Fatal(err)
	}
	for path, count := range calls {
		if count != 1 {
			t.Fatalf("expected 1 icon load for %s, got %d", path, count)
		}
	}
	// Verify initials match works with precomputed indexed names.
	initialsResult, err := c.Search(context.Background(), protocol.SearchParams{ProviderID: "applications", Query: "at", Limit: 20})
	if err != nil || len(initialsResult.Items) != 1 || initialsResult.Items[0].Title != "Alpha Tool.app" {
		t.Fatalf("unexpected initials match: err=%v items=%+v", err, initialsResult.Items)
	}
}
