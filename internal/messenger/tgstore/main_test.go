// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestMain has the store's waits shortened: the history's pages paced
// without the waits between them (the pace is reckoned as ever, and the
// tests of it, and of what waits for it, set a sleep of their own:
// history_pace_test.go, archive_test.go), and the retries and the storage's
// channel waiting a hundredth as long.
func TestMain(m *testing.M) {
	paceSleep = func(context.Context, time.Duration) error { return nil }
	// Retries, and the channel of the storage's pace, a hundredth as long:
	// their order and their number are as ever.
	outgoingBackoff = 10 * time.Millisecond
	outgoingPace /= 100
	storagePace, storageDebounce = storagePace/100, storageDebounce/100
	// The status after a request, and the messages scheduled that Telegram
	// told nothing of.
	offlineAfter, offlineRetry = 100*time.Millisecond, 20*time.Millisecond
	sendLaterCheck = 50 * time.Millisecond
	// A scroll that goes on asks within half the time: less, and a page may
	// take longer to load under the race detector.
	pageActiveGap /= 2
	os.Exit(m.Run())
}
