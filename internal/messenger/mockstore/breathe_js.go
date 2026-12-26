// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"sync"
	"time"
)

// breathe gives the page its turn while the demo paints: Go has its only
// thread. Only a wait gives it, not runtime.Gosched.
func breathe() { time.Sleep(time.Millisecond) }

var painting sync.Mutex

// paintAlone waits until no other picture is painted, and returns what lets
// the next one be: several that breathe at once wake together, and work one
// after another with no turn for the page between them.
func paintAlone() func() {
	painting.Lock()
	return painting.Unlock
}
