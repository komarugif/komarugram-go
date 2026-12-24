// SPDX-License-Identifier: Unlicense OR MIT

package notify

/*
#include <jni.h>
#include <stdint.h>

static inline int32_t notices_length(JNIEnv *env, jstring s) {
	return s != NULL ? (*env)->GetStringLength(env, s) : 0;
}

static inline void notices_text(JNIEnv *env, jstring s, int32_t n, uint16_t *out) {
	(*env)->GetStringRegion(env, s, 0, n, (jchar *)out);
}
*/
import "C"

import (
	"context"
	"encoding/base64"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"komarugram/internal/crash"
	"komarugram/pkg/intent"
)

const postNotifications = "android.permission.POST_NOTIFICATIONS"

func call(method, a, b string, id int64) (string, error) {
	return intent.Call("komarugram.notify.Notices", method, a, b, id)
}

// New returns the notifier of Android: its NotificationManager, through
// Notices.java. They come while the client runs, and Android may stop it once
// its window is gone: nothing here keeps it running, or is told by a server.
func New(app string, _ Balloon) Notifier {
	n := &androidNotifier{}
	// Some may be there from a process before this one.
	n.some.Store(true)
	return n
}

type androidNotifier struct {
	// icon has Java given the picture of the status bar.
	icon sync.Once
	// some is false while none is known to be shown.
	some atomic.Bool
}

func (a *androidNotifier) Show(n Notification) {
	if Allowed() != Granted {
		return
	}
	a.icon.Do(func() {
		if _, err := call("icon", base64.StdEncoding.EncodeToString(statusIcon(96)), "", 0); err != nil {
			log.Printf("notify: %v", err)
		}
	})
	sound := int64(0)
	if n.Sound {
		sound = 1
	}
	// Zeros part the fields: none may have its own.
	field := func(s string, most int) string { return strings.ReplaceAll(clip(s, most), "\x00", "") }
	fields := strings.Join([]string{field(n.Title, 200), field(n.Kind, 100), field(n.KindName, 100), field(n.Body, 1000)}, "\x00")
	if _, err := call("show", n.Tag, fields, sound); err != nil {
		log.Printf("notify: %v", err)
	}
	a.some.Store(true)
}

func (a *androidNotifier) Clicked(string) {}

// Close leaves what is shown: a touch of it starts the client again.
func (a *androidNotifier) Close() {}

// touched is what is done with a touch of a notification.
var touched struct {
	sync.Mutex
	open func(tag string)
	// waiting is one touched before there was an open, "" for none.
	waiting string
}

func (a *androidNotifier) Opens(open func(tag string)) {
	tag, err := call("waiting", "", "", 0)
	if err != nil {
		log.Printf("notify: %v", err)
	}
	touched.Lock()
	if touched.waiting != "" {
		tag = touched.waiting
	}
	touched.open, touched.waiting = open, ""
	touched.Unlock()
	if tag != "" {
		open(tag)
	}
}

//export Java_komarugram_notify_Notices_opened
func Java_komarugram_notify_Notices_opened(env *C.JNIEnv, _ C.jclass, text C.jstring) {
	n := C.notices_length(env, text)
	if n == 0 {
		return
	}
	units := make([]uint16, n)
	C.notices_text(env, text, n, (*C.uint16_t)(unsafe.Pointer(&units[0])))
	tag := string(utf16.Decode(units))
	touched.Lock()
	open := touched.open
	if open == nil {
		touched.waiting = tag
	}
	touched.Unlock()
	if open != nil {
		// Java waits for this on the thread of the windows.
		go func() {
			defer crash.Recover("open a notification", nil)
			open(tag)
		}()
	}
}

func (a *androidNotifier) Withdraw(read func(tag string) bool) {
	if !a.some.Swap(false) {
		return
	}
	tags, err := call("tags", "", "", 0)
	if err != nil {
		log.Printf("notify: %v", err)
		a.some.Store(true)
		return
	}
	for tag := range strings.Lines(tags) {
		if tag = strings.TrimSuffix(tag, "\n"); read(tag) {
			if _, err := call("cancel", tag, "", 0); err != nil {
				log.Printf("notify: %v", err)
			}
		} else {
			a.some.Store(true)
		}
	}
}

// allowed is what Android last told, kept for a while: the settings ask at
// each frame, and the user may have changed it in Android's own meanwhile.
var allowed struct {
	sync.Mutex
	at time.Time
	is Permission
}

// Allowed reports whether Android shows notifications of the client. It is
// never Denied: Ask leads to Android's settings where Android asks no more.
func Allowed() Permission {
	allowed.Lock()
	defer allowed.Unlock()
	if allowed.at.IsZero() || time.Since(allowed.at) > time.Second {
		allowed.at, allowed.is = time.Now(), Askable
		if yes, err := call("allowed", "", "", 0); err != nil {
			log.Printf("notify: %v", err)
		} else if yes != "" {
			allowed.is = Granted
		}
	}
	return allowed.is
}

// Ask has Android ask the user, or opens its settings of the client's
// notifications where it does not, and calls done once there is an answer.
func Ask(done func()) {
	go func() {
		defer crash.Recover("ask to show notifications", nil)
		defer done()
		defer func() {
			allowed.Lock()
			allowed.at = time.Time{}
			allowed.Unlock()
		}()
		// Before Android 13 there is nothing to ask for: they were turned off.
		answer := intent.NotAsked
		if sdk, _ := call("sdk", "", "", 0); atLeast(sdk, 33) {
			var err error
			if answer, err = intent.RequestPermission(context.Background(), postNotifications); err != nil {
				log.Printf("notify: %v", err)
				return
			}
		}
		if answer == intent.NotAsked {
			if _, err := call("settings", "", "", 0); err != nil {
				log.Printf("notify: %v", err)
			}
		}
	}()
}

func atLeast(sdk string, version int) bool {
	n, err := strconv.Atoi(sdk)
	return err == nil && n >= version
}
