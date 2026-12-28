// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"syscall/js"
	"time"
)

// lockPrefix starts the names of the Web Locks of the client's sessions.
const lockPrefix = "komarugram-go/"

// lockFile takes the exclusive Web Lock named after path's last element,
// the auth key's, failing at once if another tab or worker of the origin
// holds it. This is what flock is on the desktop: two tabs on one auth key
// would make Telegram end it with AUTH_KEY_DUPLICATED. The browser lets
// the lock go with the tab, however it ends.
//
// A browser without Web Locks (an insecure context, an old browser) gets
// no lock, and the client fails closed: it does not connect.
//
// lockFile waits for the browser's answer, so it must not be called from
// inside a JavaScript callback, where nothing would answer it.
func lockFile(path string) (unlock func(), err error) {
	locks := js.Global().Get("navigator").Get("locks")
	if locks.IsUndefined() || locks.IsNull() {
		return nil, errors.New("Web Locks are not available, so another tab could use the same session")
	}
	name := lockPrefix + filepath.Base(path)

	// granted gets one answer: the lock, none, or the browser's refusal.
	granted := make(chan error, 1)
	answer := func(err error) {
		select {
		case granted <- err:
		default:
		}
	}
	// The lock is held while the promise its callback returns is pending:
	// release settles it.
	var release js.Value
	resolver := js.FuncOf(func(this js.Value, args []js.Value) any {
		release = args[0]
		return nil
	})
	held := js.Global().Get("Promise").New(resolver)
	resolver.Release()
	callback := js.FuncOf(func(this js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].IsNull() {
			answer(errInUseByTab)
			return nil
		}
		answer(nil)
		return held
	})
	// settled is closed once the request's promise is: after the lock has
	// been let go, when there was none to hold, or when the browser refused.
	settled := make(chan struct{})
	finished := js.FuncOf(func(this js.Value, args []js.Value) any {
		close(settled)
		return nil
	})
	refused := js.FuncOf(func(this js.Value, args []js.Value) any {
		reason := "the lock request failed"
		if len(args) > 0 {
			reason = args[0].Call("toString").String()
		}
		answer(errors.New(reason))
		close(settled)
		return nil
	})
	// The functions are let go once the browser will call none of them.
	waitSettled := func() {
		select {
		case <-settled:
		case <-time.After(5 * time.Second):
			log.Printf("account: the lock %s was not let go", name)
		}
	}
	release1 := func() {
		callback.Release()
		refused.Release()
		finished.Release()
	}
	if err := request(locks, name, callback, finished, refused); err != nil {
		release1()
		return nil, err
	}
	if err := <-granted; err != nil {
		waitSettled()
		release1()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			// The browser lets the lock go after the promise settles: a
			// connection made again at once would find it still held.
			release.Invoke()
			waitSettled()
			release1()
		})
	}, nil
}

// errInUseByTab is the answer when the lock is held elsewhere.
var errInUseByTab = fmt.Errorf("another tab is connected with this session: %w", errLockHeld)

// request asks for the lock with ifAvailable, so that a held lock is
// answered with none at once instead of waited for. A request the browser
// throws on is an error.
func request(locks js.Value, name string, callback, finished, refused js.Func) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Web Locks: %v", r)
		}
	}()
	options := js.Global().Get("Object").New()
	options.Set("ifAvailable", true)
	options.Set("mode", "exclusive")
	locks.Call("request", name, options, callback).Call("then", finished, refused)
	return nil
}
