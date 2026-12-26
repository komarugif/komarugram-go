// SPDX-License-Identifier: Unlicense OR MIT

package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"komarugram/internal/appicon"
)

var shChangeNotify = shell32.NewProc("SHChangeNotify")

const (
	methodGetPath         = 3
	methodGetIconLocation = 16
	methodPersistLoad     = 5
	icoPrefix             = "komarugram-"
	maxICOBytes           = 1 << 20
)

// ShowIcon updates this executable's shortcuts in the current user's shell
// folders when they still use its stock icon or an icon written here.
func ShowIcon(name string) error {
	if packaged() || (name != appicon.Default && name != appicon.NewYear) {
		return nil
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	var paths []string
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Desktop, windows.FOLDERID_Programs} {
		if dir, err := knownFolder(folder); err == nil {
			for _, label := range []string{appName, listName, "KomaruGram Go"} {
				path := filepath.Join(dir, label+".lnk")
				if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
					paths = append(paths, path)
				}
			}
		}
	}
	if dir, err := knownFolder(windows.FOLDERID_QuickLaunch); err == nil {
		pins, _ := filepath.Glob(filepath.Join(dir, "User Pinned", "TaskBar", "*.lnk"))
		paths = append(paths, pins...)
	}
	if len(paths) == 0 {
		return nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, id, "shortcut-icons")
	icoPath := exe
	if name == appicon.NewYear {
		data, err := encodeICO(name)
		if err != nil {
			return err
		}
		icoPath, err = publishICO(dir, data)
		if err != nil {
			return err
		}
	}
	var errs []error
	for _, path := range paths {
		changed, err := updateShortcutIcon(path, exe, dir, icoPath)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
		if changed {
			path16, _ := windows.UTF16PtrFromString(path)
			const shcneUpdateItem, shcnfPathW = 0x2000, 0x5
			shChangeNotify.Call(shcneUpdateItem, shcnfPathW, uintptr(unsafe.Pointer(path16)), 0)
		}
	}
	return errors.Join(errs...)
}

func icoName(data []byte) string {
	return fmt.Sprintf("%s%x.ico", icoPrefix, sha256.Sum256(data))
}

// publishICO gives each icon version an immutable path for Explorer's cache.
// MoveFile never overwrites an existing file, even if another instance races.
func publishICO(dir string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, icoName(data))
	if managedICO(dir, path) {
		return path, nil
	}
	temp, err := os.CreateTemp(dir, ".icon-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	closeErr := temp.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	from, _ := windows.UTF16PtrFromString(temp.Name())
	to, _ := windows.UTF16PtrFromString(path)
	if err := windows.MoveFile(from, to); err != nil && !managedICO(dir, path) {
		return "", err
	}
	return path, nil
}

func managedICO(dir, path string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Dir(path), dir) {
		return false
	}
	name := filepath.Base(path)
	if !strings.HasPrefix(name, icoPrefix) || len(name) != len(icoPrefix)+64+len(".ico") {
		return false
	}
	f, err := lockShortcut(path)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxICOBytes+1))
	return err == nil && len(data) <= maxICOBytes && name == icoName(data)
}

func shortcutPathMatches(path, exe string) bool {
	return filepath.IsAbs(path) && strings.EqualFold(filepath.Clean(path), filepath.Clean(exe)) && sameFile(path, exe)
}

// lockShortcut denies in-place writes while the link is examined and saved,
// and opens reparse points themselves so they can be rejected.
func lockShortcut(path string) (*os.File, error) {
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path16, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	return os.NewFile(uintptr(h), path), nil
}

func updateShortcutIcon(path, exe, dir, icoPath string) (bool, error) {
	original, err := lockShortcut(path)
	if err != nil {
		return false, nil
	}
	defer original.Close()
	before, err := original.Stat()
	if err != nil {
		return false, err
	}
	updated := false
	err = withShellLink(func(link, file *comObject) error {
		var keep strings16
		defer runtime.KeepAlive(&keep)
		const stgmShareDenyNone = 0x40
		const slgpRawPath = 4
		if err := file.call(methodPersistLoad, keep.ptr(path), stgmShareDenyNone); err != nil {
			return err
		}
		var target, icon [32768]uint16
		var index int32
		if err := link.call(methodGetPath, uintptr(unsafe.Pointer(&target[0])), uintptr(len(target)), 0, slgpRawPath); err != nil {
			return err
		}
		if !shortcutPathMatches(windows.UTF16ToString(target[:]), exe) {
			return nil
		}
		if err := link.call(methodGetIconLocation, uintptr(unsafe.Pointer(&icon[0])), uintptr(len(icon)), uintptr(unsafe.Pointer(&index))); err != nil {
			return err
		}
		current := windows.UTF16ToString(icon[:])
		if index != 0 || strings.EqualFold(current, icoPath) || (current == "" && icoPath == exe) {
			return nil
		}
		if current != "" && !shortcutPathMatches(current, exe) && !managedICO(dir, current) {
			return nil
		}
		if err := link.call(methodSetIconLocation, keep.ptr(icoPath), 0); err != nil {
			return err
		}
		// Save beside the original, then replace it only if the name still
		// refers to the same file. A failed COM save leaves the link intact.
		temp, err := os.CreateTemp(filepath.Dir(path), ".komarugram-*.lnk")
		if err != nil {
			return err
		}
		defer os.Remove(temp.Name())
		if err := temp.Close(); err != nil {
			return err
		}
		if err := file.call(methodPersistSave, keep.ptr(temp.Name()), 0); err != nil {
			return err
		}
		now, err := os.Lstat(path)
		if err != nil || !os.SameFile(before, now) || !now.Mode().IsRegular() {
			return err
		}
		if err := replaceLockedShortcut(temp.Name(), path); err != nil {
			return err
		}
		updated = true
		return nil
	})
	return updated, err
}

// encodeICO packs the icon sizes the Windows shell uses as PNG frames.
func encodeICO(name string) ([]byte, error) {
	images := appicon.ImagesOf(name, appicon.WindowSizes...)
	var header, frames bytes.Buffer
	binary.Write(&header, binary.LittleEndian, [3]uint16{0, 1, uint16(len(images))})
	offset := uint32(6 + 16*len(images))
	for _, im := range images {
		start := frames.Len()
		if err := png.Encode(&frames, im); err != nil {
			return nil, err
		}
		dim := byte(im.Bounds().Dx()) // 0 encodes 256 in ICO entries.
		header.Write([]byte{dim, dim, 0, 0})
		binary.Write(&header, binary.LittleEndian, [2]uint16{1, 32})
		size := uint32(frames.Len() - start)
		binary.Write(&header, binary.LittleEndian, [2]uint32{size, offset})
		offset += size
	}
	return append(header.Bytes(), frames.Bytes()...), nil
}

// replaceLockedShortcut atomically replaces the directory entry while the
// checked shortcut is still held open against in-place edits.
func replaceLockedShortcut(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(src, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// FILE_RENAME_INFO has a variable-length UTF-16 path after the header.
	type renameInfo struct {
		Flags          uint32
		RootDirectory  windows.Handle
		FileNameLength uint32
		FileName       [1]uint16
	}
	var info renameInfo
	pathBytes := 2 * (len(dst) - 1)
	size := int(unsafe.Offsetof(info.FileName)) + pathBytes
	buf := make([]byte, size+2)
	header := (*renameInfo)(unsafe.Pointer(&buf[0]))
	header.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	header.FileNameLength = uint32(pathBytes)
	copy(unsafe.Slice(&header.FileName[0], len(dst)), dst)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, &buf[0], uint32(size))
}
