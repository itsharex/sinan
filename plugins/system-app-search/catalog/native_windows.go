package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

var (
	winShell32                   = windows.NewLazySystemDLL("shell32.dll")
	winKernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	winSHGetKnownFolderItem      = winShell32.NewProc("SHGetKnownFolderItem")
	winSHCreateItemFromParsing   = winShell32.NewProc("SHCreateItemFromParsingName")
	winExpandEnvironmentStringsW = winKernel32.NewProc("ExpandEnvironmentStringsW")

	iidIShellItem             = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	iidIShellItem2            = windows.GUID{Data1: 0x7e9fb0d3, Data2: 0x919f, Data3: 0x4307, Data4: [8]byte{0xab, 0x2e, 0x9b, 0x18, 0x60, 0x31, 0x0c, 0x93}}
	iidIEnumShellItems        = windows.GUID{Data1: 0x70629033, Data2: 0xe363, Data3: 0x4a28, Data4: [8]byte{0xa5, 0x67, 0x0d, 0xb7, 0x80, 0x06, 0xe6, 0xd7}}
	iidIShellItemImageFactory = windows.GUID{Data1: 0xbcc18b79, Data2: 0xba16, Data3: 0x442f, Data4: [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b}}
	bhidEnumItems             = windows.GUID{Data1: 0x94f60519, Data2: 0x2850, Data3: 0x4924, Data4: [8]byte{0xaa, 0x5a, 0xd1, 0x5e, 0x84, 0x86, 0x80, 0x39}}

	pkeyAppUserModelID = windowsPropertyKey{
		fmtid: windows.GUID{Data1: 0x9f4c2855, Data2: 0x9f79, Data3: 0x4b39, Data4: [8]byte{0xa8, 0xd0, 0xe1, 0xd4, 0x2d, 0xe1, 0xd5, 0xf3}},
		pid:   5,
	}
	pkeyAppUserModelPackageFamilyName = windowsPropertyKey{
		fmtid: windows.GUID{Data1: 0x9f4c2855, Data2: 0x9f79, Data3: 0x4b39, Data4: [8]byte{0xa8, 0xd0, 0xe1, 0xd4, 0x2d, 0xe1, 0xd5, 0xf3}},
		pid:   17,
	}
	pkeyLinkTargetParsingPath = windowsPropertyKey{
		fmtid: windows.GUID{Data1: 0xb9b4b3fc, Data2: 0x2b51, Data3: 0x4a42, Data4: [8]byte{0xb5, 0xd8, 0x32, 0x41, 0x46, 0xaf, 0xcf, 0x25}},
		pid:   2,
	}
)

const (
	sigdnNormalDisplay         = 0x00000000
	sigdnParentRelativeParsing = 0x80018001
	shgfiDisplayName           = 0x00000200
	slgpRawPath                = 0x00000004
)

type windowsPropertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// COM interface vtables in Windows SDK declaration order.
type winShellLinkVtbl struct {
	ole.IUnknownVtbl
	GetPath, GetIDList, SetIDList            uintptr
	GetDescription, SetDescription           uintptr
	GetWorkingDirectory, SetWorkingDirectory uintptr
	GetArguments, SetArguments               uintptr
	GetHotkey, SetHotkey                     uintptr
	GetShowCmd, SetShowCmd                   uintptr
	GetIconLocation, SetIconLocation         uintptr
	SetRelativePath, Resolve, SetPath        uintptr
}

type winPersistFileVtbl struct {
	ole.IUnknownVtbl
	GetClassID, IsDirty, Load, Save, SaveCompleted, GetCurFile uintptr
}

type winShellItemVtbl struct {
	ole.IUnknownVtbl
	BindToHandler, GetParent, GetDisplayName, GetAttributes, Compare uintptr
}

type winShellItem2Vtbl struct {
	winShellItemVtbl
	GetPropertyStore, GetPropertyStoreWithCreateObject, GetPropertyStoreForKeys, GetPropertyDescriptionList uintptr
	Update, GetProperty, GetCLSID, GetFileTime, GetInt32, GetString, GetUInt32, GetUInt64, GetBool          uintptr
}

type winEnumShellItemsVtbl struct {
	ole.IUnknownVtbl
	Next, Skip, Reset, Clone uintptr
}

type winShellItemImageFactoryVtbl struct {
	ole.IUnknownVtbl
	GetImage uintptr
}

func withWindowsSTA(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED)
	if err == nil {
		defer ole.CoUninitialize()
	} else if e, ok := err.(*ole.OleError); ok && e.Code() == 1 {
		defer ole.CoUninitialize()
	} else {
		return
	}
	fn()
}

func platformDefaultRoots(getenv func(string) string, homeDir func() (string, error)) []string {
	var candidates []string
	// Known Folders honor domain folder redirection and OneDrive desktop moves.
	for _, folderID := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_StartMenu,
		windows.FOLDERID_CommonStartMenu,
		windows.FOLDERID_Programs,
		windows.FOLDERID_CommonPrograms,
		windows.FOLDERID_Desktop,
		windows.FOLDERID_PublicDesktop,
	} {
		if path, err := windows.KnownFolderPath(folderID, 0); err == nil && filepath.IsAbs(path) {
			candidates = append(candidates, path)
		}
	}
	for _, fallback := range defaultRoots("windows", getenv, homeDir) {
		if fallback != windowsAppsFolderRoot {
			candidates = append(candidates, fallback)
		}
	}
	return append(mergeWindowsRoots(candidates), windowsAppsFolderRoot)
}

func platformShallowRoots(getenv func(string) string) []string {
	var desktops []string
	for _, folderID := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Desktop,
		windows.FOLDERID_PublicDesktop,
	} {
		if path, err := windows.KnownFolderPath(folderID, 0); err == nil && filepath.IsAbs(path) {
			desktops = append(desktops, path)
		}
	}
	desktops = append(desktops, defaultWindowsDesktopRoots(getenv)...)
	return mergeWindowsRoots(desktops)
}

func readMetadata(path string) (metadata, error) {
	if !applicationEntry("windows", path, false) {
		return metadata{}, errors.New("unsupported application entry")
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	displayName := readWindowsDisplayName(path)
	if displayName == "" {
		displayName = name
	}
	return metadata{DisplayName: displayName, Name: name}, nil
}

func readWindowsDisplayName(path string) string {
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var displayName string
	withWindowsSTA(func() {
		var info shellIconInfo
		ok, _, _ := getFileIcon.Call(uintptr(unsafe.Pointer(file)), 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), shgfiDisplayName)
		runtime.KeepAlive(file)
		if ok != 0 {
			displayName = trimWindowsDisplayNameExt(windows.UTF16ToString(info.DisplayName[:]), path)
		}
	})
	return displayName
}

func inspectApplicationEntry(path string) shortcutInfo {
	if !strings.EqualFold(filepath.Ext(path), ".lnk") {
		return shortcutInfo{}
	}
	shortcutPath, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return shortcutInfo{}
	}
	var result shortcutInfo
	withWindowsSTA(func() {
		link, err := ole.CreateInstance(
			ole.NewGUID("{00021401-0000-0000-C000-000000000046}"), // CLSID_ShellLink
			ole.NewGUID("{000214F9-0000-0000-C000-000000000046}"), // IID_IShellLinkW
		)
		if err != nil || link == nil {
			return
		}
		defer link.Release()

		var persist *ole.IUnknown
		if err := link.PutQueryInterface(ole.NewGUID("{0000010B-0000-0000-C000-000000000046}"), &persist); err != nil || persist == nil {
			return
		}
		defer persist.Release()

		persistVtbl := (*winPersistFileVtbl)(unsafe.Pointer(persist.RawVTable))
		hr, _, _ := syscall.SyscallN(persistVtbl.Load, uintptr(unsafe.Pointer(persist)), uintptr(unsafe.Pointer(shortcutPath)), 0)
		runtime.KeepAlive(shortcutPath)
		if hr != 0 {
			return
		}

		linkVtbl := (*winShellLinkVtbl)(unsafe.Pointer(link.RawVTable))
		var targetBuf [1024]uint16
		hr, _, _ = syscall.SyscallN(linkVtbl.GetPath, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&targetBuf[0])), uintptr(len(targetBuf)), 0, 0)
		target := ""
		if hr == 0 {
			target = strings.TrimSpace(windows.UTF16ToString(targetBuf[:]))
		}
		if target == "" {
			var rawBuf [1024]uint16
			hr, _, _ = syscall.SyscallN(linkVtbl.GetPath, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&rawBuf[0])), uintptr(len(rawBuf)), 0, slgpRawPath)
			if hr == 0 {
				target = strings.TrimSpace(expandWindowsEnv(windows.UTF16ToString(rawBuf[:])))
			}
		}

		var argsBuf [1024]uint16
		hr, _, _ = syscall.SyscallN(linkVtbl.GetArguments, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&argsBuf[0])), uintptr(len(argsBuf)))
		args := ""
		if hr == 0 {
			args = strings.TrimSpace(windows.UTF16ToString(argsBuf[:]))
		}

		result.TargetPath = target
		result.Arguments = args
		if target != "" {
			if info, statErr := os.Stat(target); statErr == nil {
				result.Exists = true
				result.IsDir = info.IsDir()
			}
		}
	})
	return result
}

func expandWindowsEnv(value string) string {
	if !strings.Contains(value, "%") {
		return value
	}
	src, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return value
	}
	var buf [1024]uint16
	n, _, _ := winExpandEnvironmentStringsW.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	runtime.KeepAlive(src)
	if n == 0 || int(n) > len(buf) {
		return value
	}
	return windows.UTF16ToString(buf[:n])
}

func discoverPlatformApplications(ctx context.Context) []extraApplication {
	if ctx.Err() != nil {
		return nil
	}
	var items []extraApplication
	withWindowsSTA(func() {
		var folder *ole.IUnknown
		hr, _, _ := winSHGetKnownFolderItem.Call(
			uintptr(unsafe.Pointer(windows.FOLDERID_AppsFolder)),
			0,
			0,
			uintptr(unsafe.Pointer(&iidIShellItem)),
			uintptr(unsafe.Pointer(&folder)),
		)
		if hr != 0 || folder == nil {
			return
		}
		defer folder.Release()

		folderVtbl := (*winShellItemVtbl)(unsafe.Pointer(folder.RawVTable))
		var enum *ole.IUnknown
		hr, _, _ = syscall.SyscallN(
			folderVtbl.BindToHandler,
			uintptr(unsafe.Pointer(folder)),
			0,
			uintptr(unsafe.Pointer(&bhidEnumItems)),
			uintptr(unsafe.Pointer(&iidIEnumShellItems)),
			uintptr(unsafe.Pointer(&enum)),
		)
		if hr != 0 || enum == nil {
			return
		}
		defer enum.Release()

		enumVtbl := (*winEnumShellItemsVtbl)(unsafe.Pointer(enum.RawVTable))
		for len(items) < 4096 {
			if ctx.Err() != nil {
				return
			}
			var child *ole.IUnknown
			var fetched uint32
			hr, _, _ := syscall.SyscallN(
				enumVtbl.Next,
				uintptr(unsafe.Pointer(enum)),
				1,
				uintptr(unsafe.Pointer(&child)),
				uintptr(unsafe.Pointer(&fetched)),
			)
			if hr != 0 || fetched == 0 || child == nil {
				break
			}
			entry, ok := readWindowsAppsFolderItem(child)
			child.Release()
			if ok {
				items = append(items, entry)
			}
		}
	})
	return items
}

func readWindowsAppsFolderItem(item *ole.IUnknown) (extraApplication, bool) {
	itemVtbl := (*winShellItemVtbl)(unsafe.Pointer(item.RawVTable))
	title := readShellItemDisplayName(item, itemVtbl, sigdnNormalDisplay)
	if title == "" {
		return extraApplication{}, false
	}
	var aumid, pkgFamily, targetPath string
	var item2 *ole.IUnknown
	hr, _, _ := syscall.SyscallN(
		itemVtbl.QueryInterface,
		uintptr(unsafe.Pointer(item)),
		uintptr(unsafe.Pointer(&iidIShellItem2)),
		uintptr(unsafe.Pointer(&item2)),
	)
	if hr == 0 && item2 != nil {
		item2Vtbl := (*winShellItem2Vtbl)(unsafe.Pointer(item2.RawVTable))
		aumid = readShellItem2String(item2, item2Vtbl, &pkeyAppUserModelID)
		pkgFamily = readShellItem2String(item2, item2Vtbl, &pkeyAppUserModelPackageFamilyName)
		targetPath = readShellItem2String(item2, item2Vtbl, &pkeyLinkTargetParsingPath)
		item2.Release()
	}
	if aumid == "" {
		aumid = readShellItemDisplayName(item, itemVtbl, sigdnParentRelativeParsing)
	}
	fullPath := windowsAppsFolderPrefix + aumid
	if !validWindowsAppsFolderPath(fullPath) {
		return extraApplication{}, false
	}
	var extraNames []string
	if targetPath != "" {
		if base := strings.TrimSuffix(filepath.Base(targetPath), filepath.Ext(targetPath)); base != "" {
			extraNames = append(extraNames, base)
		}
	}
	return extraApplication{
		Path:       fullPath,
		Title:      title,
		Subtitle:   windowsAppsFolderSubtitle,
		Names:      extraNames,
		TargetPath: targetPath,
		Packaged:   pkgFamily != "",
	}, true
}

func readShellItemDisplayName(item *ole.IUnknown, vtbl *winShellItemVtbl, sigdn uint32) string {
	var ptr *uint16
	hr, _, _ := syscall.SyscallN(vtbl.GetDisplayName, uintptr(unsafe.Pointer(item)), uintptr(sigdn), uintptr(unsafe.Pointer(&ptr)))
	if hr != 0 || ptr == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(ptr))
	return strings.TrimSpace(windows.UTF16PtrToString(ptr))
}

func readShellItem2String(item2 *ole.IUnknown, vtbl *winShellItem2Vtbl, key *windowsPropertyKey) string {
	var ptr *uint16
	hr, _, _ := syscall.SyscallN(vtbl.GetString, uintptr(unsafe.Pointer(item2)), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&ptr)))
	if hr != 0 || ptr == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(ptr))
	return strings.TrimSpace(windows.UTF16PtrToString(ptr))
}

func validatePlatformApplication(path string) bool {
	if !validWindowsAppsFolderPath(path) {
		return false
	}
	parsing, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	valid := false
	withWindowsSTA(func() {
		var item *ole.IUnknown
		hr, _, _ := winSHCreateItemFromParsing.Call(
			uintptr(unsafe.Pointer(parsing)),
			0,
			uintptr(unsafe.Pointer(&iidIShellItem)),
			uintptr(unsafe.Pointer(&item)),
		)
		runtime.KeepAlive(parsing)
		if hr == 0 && item != nil {
			item.Release()
			valid = true
		}
	})
	return valid
}

func launchApplication(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var verb *uint16
	if isWindowsAppsFolderPath(path) {
		verb, err = windows.UTF16PtrFromString("open")
		if err != nil {
			return err
		}
	}
	// ShellExecute opens indexed shortcuts, executables, and shell:AppsFolder
	// entries directly without cmd.exe parsing.
	var execErr error
	ran := false
	withWindowsSTA(func() {
		ran = true
		execErr = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
	})
	if !ran {
		return errors.New("com initialization failed")
	}
	return execErr
}
