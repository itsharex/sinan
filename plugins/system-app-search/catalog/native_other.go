//go:build (!darwin && !windows && !linux) || (darwin && !cgo)

package catalog

import (
	"context"
	"errors"
	"runtime"
)

func platformDefaultRoots(getenv func(string) string, homeDir func() (string, error)) []string {
	return defaultRoots(runtime.GOOS, getenv, homeDir)
}

func platformShallowRoots(func(string) string) []string { return nil }

func inspectApplicationEntry(string) shortcutInfo { return shortcutInfo{} }

func discoverPlatformApplications(context.Context) []extraApplication { return nil }

func validatePlatformApplication(string) bool { return false }

func readMetadata(string) (metadata, error) {
	return metadata{}, errors.New("application search requires macOS with cgo")
}

func readIcon(string) string { return "" }

func launchApplication(context.Context, string) error {
	return errors.New("application launch is unavailable on this platform")
}
