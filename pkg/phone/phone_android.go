// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package phone

/*
#include <jni.h>
#include <stdint.h>

static inline int32_t phone_length(JNIEnv *env, jstring s) {
	return s != NULL ? (*env)->GetStringLength(env, s) : 0;
}

static inline void phone_text(JNIEnv *env, jstring s, int32_t n, uint16_t *out) {
	(*env)->GetStringRegion(env, s, 0, n, (jchar *)out);
}
*/
import "C"

import (
	"context"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"komarugram/internal/crash"
	"komarugram/pkg/intent"
)

const Rings = true

var phone struct {
	sync.Mutex
	shown   Call
	speaker bool
	watched bool
	// asked is set once the user was asked for the microphone in this call.
	asked bool
	act   func(Action)
}

func call(method, text string, id int64) error {
	_, err := intent.Call("komarugram.phone.Phone", method, text, "", id)
	return err
}

func Show(c *Call) error {
	phone.Lock()
	defer phone.Unlock()
	if c == nil {
		if phone.shown == (Call{}) {
			return nil
		}
		phone.shown, phone.speaker, phone.asked, phone.watched = Call{}, false, false, false
		return call("hide", "", 0)
	}
	if *c == phone.shown {
		return nil
	}
	phone.shown = *c
	texts := []string{c.Name, c.Status, c.Answer, c.Decline, c.End, c.Kind}
	for i := range texts {
		texts[i] = strings.ReplaceAll(texts[i], "\x00", "")
	}
	told := strings.Join(texts, "\x00")
	if c.State != Incoming && !phone.asked {
		// The service of a call is only for one with a microphone: the user is
		// asked for it at once, not when the sound starts.
		phone.asked = true
		shown := *c
		go func() {
			defer crash.Recover("ask for the microphone", nil)
			if yes, err := intent.Permit(context.Background(), "android.permission.RECORD_AUDIO"); err != nil || !yes {
				return
			}
			phone.Lock()
			defer phone.Unlock()
			if phone.shown == shown {
				_ = call("show", told, int64(shown.State))
			}
		}()
	}
	return call("show", told, int64(c.State))
}

func OnAction(f func(Action)) {
	phone.Lock()
	defer phone.Unlock()
	phone.act = f
}

func HasSpeaker() bool { return true }

func SetSpeaker(on bool) error {
	phone.Lock()
	defer phone.Unlock()
	phone.speaker = on
	id := int64(0)
	if on {
		id = 1
	}
	return call("speaker", "", id)
}

func Watch(on bool) error {
	phone.Lock()
	defer phone.Unlock()
	if on == phone.watched || on && phone.shown.State < Calling {
		return nil
	}
	id := int64(0)
	if on {
		id = 1
	}
	// It is not tried again with every frame where it fails.
	phone.watched = on
	told, err := intent.Call("komarugram.phone.Phone", "pictures", "", "", id)
	if err != nil {
		return err
	}
	phone.speaker = phone.speaker || told == "loud"
	return nil
}

func Speaker() bool {
	phone.Lock()
	defer phone.Unlock()
	return phone.speaker
}

//export Java_komarugram_phone_Phone_acted
func Java_komarugram_phone_Phone_acted(env *C.JNIEnv, _ C.jclass, text C.jstring) {
	n := C.phone_length(env, text)
	if n == 0 {
		return
	}
	units := make([]uint16, n)
	C.phone_text(env, text, n, (*C.uint16_t)(unsafe.Pointer(&units[0])))
	action := map[string]Action{"answer": Answer, "hangup": HangUp}[string(utf16.Decode(units))]
	// Java waits for this on the thread of the windows, and may hold what Show
	// waits for.
	go func() {
		defer crash.Recover("a call's button", nil)
		phone.Lock()
		act := phone.act
		phone.Unlock()
		if act != nil && action != 0 {
			act(action)
		}
	}()
}
