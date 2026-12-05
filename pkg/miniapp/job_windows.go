// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package miniapp

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// holdTree puts the process and everything it spawns in a job that dies
// with the client: on Windows, Firefox starts as a launcher that spawns the
// browser and exits, so by then the browser is nobody's child and cannot be
// reached to close. The job keeps it the client's: the returned closer ends
// the tree, and a client that dies without closing takes the browser with
// it, leaving no orphan on the user's desktop.
func holdTree(cmd *exec.Cmd) (func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(
		job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	return func() { _ = windows.CloseHandle(job) }, nil
}
