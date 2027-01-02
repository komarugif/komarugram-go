// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package miniapp

import (
	"context"
	"os/exec"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// holdTree puts the process and everything it spawns in a job that dies
// with the client: on Windows, Firefox starts as a launcher that spawns the
// browser and exits, so by then the browser is nobody's child and cannot be
// reached to close. The job keeps it the client's: closing the job ends
// the tree, and a client that dies without closing takes the browser with
// it, leaving no orphan on the user's desktop.
func holdTree(cmd *exec.Cmd) (*browserJob, error) {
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
	return &browserJob{
		wait:  func(ctx context.Context) { waitForTree(ctx, job) },
		close: func() { _ = windows.CloseHandle(job) },
	}, nil
}

// waitForTree waits for Firefox and its children, including any still writing
// the profile. A job handle itself is not signaled on normal process exit.
func waitForTree(ctx context.Context, job windows.Handle) {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
		var info struct {
			times                                 [4]int64
			pageFaults, total, active, terminated uint32
		}
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
		if err != nil {
			// A failed query is no evidence that it is safe to kill the tree.
			<-ctx.Done()
			return
		}
		if info.active == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
