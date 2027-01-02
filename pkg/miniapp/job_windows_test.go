// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
)

type closingFirefox struct{ protocol }

func (closingFirefox) shutdown(context.Context) error { return nil }
func (closingFirefox) close()                         {}

// A normal Close suppresses the connection error. An empty job must still
// release the profile immediately, even when the launcher is long gone.
func TestFirefoxCloseEmptyJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(job)
		waited, closed := false, false
		b := &Bridge{handsOff: true, proto: closingFirefox{}, cancel: func() {},
			job: &browserJob{
				wait:  func(ctx context.Context) { waitForTree(ctx, job); waited = true },
				close: func() { closed = waited },
			},
		}
		start := time.Now()
		b.Close()
		if !closed || time.Since(start) != 0 || b.Err() != nil {
			t.Fatalf("empty Firefox job: waited %t, closed after wait %t, elapsed %v, error %v", waited, closed, time.Since(start), b.Err())
		}
	})
}
