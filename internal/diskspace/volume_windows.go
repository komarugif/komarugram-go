// SPDX-License-Identifier: Unlicense OR MIT

package diskspace

import (
	"encoding/binary"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func Volume(path string) (string, int64, int64) {
	p, err := windows.UTF16PtrFromString(path)
	var root [windows.MAX_PATH]uint16
	if err != nil || windows.GetVolumePathName(p, &root[0], uint32(len(root))) != nil {
		return "", 0, 0
	}
	id := strings.ToLower(windows.UTF16ToString(root[:]))
	var total, free uint64
	if windows.GetDiskFreeSpaceEx(p, &free, &total, nil) != nil {
		return id, 0, 0
	}
	return id, int64(total), int64(free)
}

// FILE_STANDARD_INFO starts with the allocation size. A file in use may
// deny even a metadata handle, in which case report an estimate.
func Allocated(path string, info os.FileInfo) (int64, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return info.Size(), true
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return info.Size(), true
	}
	defer windows.CloseHandle(h)
	var data [24]byte
	if windows.GetFileInformationByHandleEx(h, windows.FileStandardInfo, &data[0], uint32(len(data))) != nil {
		return info.Size(), true
	}
	return int64(binary.LittleEndian.Uint64(data[:8])), false
}
