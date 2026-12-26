// SPDX-License-Identifier: Unlicense OR MIT

package install

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"komarugram/internal/appicon"
)

func TestUpdateShortcutIcon(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "KomaruGram.exe")
	other := filepath.Join(dir, "Other.exe")
	for _, path := range []string{exe, other} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	icoDir := filepath.Join(dir, "icons")
	data, err := encodeICO(appicon.NewYear)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 22 || binary.LittleEndian.Uint32(data) != 0x10000 ||
		int(binary.LittleEndian.Uint16(data[4:])) != len(appicon.WindowSizes) {
		t.Fatal("invalid ICO directory")
	}
	ico, err := publishICO(icoDir, data)
	if err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(dir, "custom.ico")
	changed := filepath.Join(icoDir, icoName([]byte("previous icon")))
	if err := os.WriteFile(changed, []byte("user icon"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, target, icon string
		index              uintptr
		want               bool
	}{
		{"stock", exe, exe, 0, true},
		{"implicit", exe, "", 0, true},
		{"custom path", exe, custom, 0, false},
		{"custom index", exe, exe, 1, false},
		{"modified generated icon", exe, changed, 0, false},
		{"foreign target", other, other, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".lnk")
			if err := withShellLink(func(link, file *comObject) error {
				var keep strings16
				defer runtime.KeepAlive(&keep)
				if err := link.call(methodSetPath, keep.ptr(tc.target)); err != nil {
					return err
				}
				if tc.icon != "" {
					if err := link.call(methodSetIconLocation, keep.ptr(tc.icon), tc.index); err != nil {
						return err
					}
				}
				return file.call(methodPersistSave, keep.ptr(path), 1)
			}); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := updateShortcutIcon(path, exe, icoDir, ico); got != tc.want || err != nil {
				t.Fatalf("updated = %v, want %v: %v", got, tc.want, err)
			}
			if !tc.want {
				after, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("shortcut bytes changed: %v", err)
				}
				return
			}
			checkShortcutIcon(t, path, ico)
			if got, err := updateShortcutIcon(path, exe, icoDir, ico); got || err != nil {
				t.Fatal("rewrote an up-to-date shortcut")
			}
			if got, err := updateShortcutIcon(path, exe, icoDir, exe); !got || err != nil {
				t.Fatalf("managed icon did not return to the executable: %v", err)
			}
			checkShortcutIcon(t, path, exe)
		})
	}

	if err := os.WriteFile(ico, []byte("user replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := publishICO(icoDir, data); err == nil {
		t.Fatal("published over an existing custom icon")
	}
	if got, err := os.ReadFile(ico); err != nil || string(got) != "user replacement" {
		t.Fatalf("custom icon was changed: %v", err)
	}
}

func checkShortcutIcon(t *testing.T, path, want string) {
	t.Helper()
	var icon [windows.MAX_PATH]uint16
	var index int32
	if err := withShellLink(func(link, file *comObject) error {
		var keep strings16
		defer runtime.KeepAlive(&keep)
		if err := file.call(methodPersistLoad, keep.ptr(path), 0); err != nil {
			return err
		}
		return link.call(methodGetIconLocation, uintptr(unsafe.Pointer(&icon[0])), uintptr(len(icon)), uintptr(unsafe.Pointer(&index)))
	}); err != nil {
		t.Fatal(err)
	}
	if got := windows.UTF16ToString(icon[:]); got != want || index != 0 {
		t.Fatalf("icon = %q,%d, want %q,0", got, index, want)
	}
}
