// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

/*
#include <jni.h>
#include <stdint.h>

// Tells the class of the pages the view the client draws in, NULL when it is
// gone. FindClass knows only the system's classes on a thread of Go's, so the
// class comes from the loader of the application's context.
static void pages_host(uintptr_t vmPtr, uintptr_t ctxPtr, uintptr_t viewPtr) {
	JavaVM *vm = (JavaVM *)vmPtr;
	jobject ctx = (jobject)ctxPtr;
	JNIEnv *env = NULL;
	int attached = 0;
	if (vm == NULL || ctx == NULL) {
		return;
	}
	if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
		if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK) {
			return;
		}
		attached = 1;
	}
	if ((*env)->PushLocalFrame(env, 16) == 0) {
		jmethodID getLoader = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, ctx), "getClassLoader", "()Ljava/lang/ClassLoader;");
		jobject loader = getLoader != NULL ? (*env)->CallObjectMethod(env, ctx, getLoader) : NULL;
		jmethodID load = loader != NULL && !(*env)->ExceptionCheck(env) ? (*env)->GetMethodID(env, (*env)->GetObjectClass(env, loader), "loadClass", "(Ljava/lang/String;)Ljava/lang/Class;") : NULL;
		jstring name = load != NULL ? (*env)->NewStringUTF(env, "komarugram.miniapp.Pages") : NULL;
		jclass class = name != NULL ? (jclass)(*env)->CallObjectMethod(env, loader, load, name) : NULL;
		jmethodID host = class != NULL && !(*env)->ExceptionCheck(env) ? (*env)->GetStaticMethodID(env, class, "host", "(Landroid/view/View;)V") : NULL;
		if (host != NULL) {
			(*env)->CallStaticVoidMethod(env, class, host, (jobject)viewPtr);
		}
		(*env)->ExceptionClear(env);
		(*env)->PopLocalFrame(env, NULL);
	} else {
		(*env)->ExceptionClear(env);
	}
	if (attached) {
		(*vm)->DetachCurrentThread(vm);
	}
}

static inline int32_t pages_length(JNIEnv *env, jstring s) {
	return s != NULL ? (*env)->GetStringLength(env, s) : 0;
}

static inline void pages_text(JNIEnv *env, jstring s, int32_t n, uint16_t *out) {
	(*env)->GetStringRegion(env, s, 0, n, (jchar *)out);
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"gioui.org/app"

	"komarugram/pkg/intent"
)

// On Android a page is in the system's WebView, over the client's own view:
// Pages.java and Page.java, on the thread of Java's windows. Go asks them for
// things and does not wait, and they tell it what came of it (told).

const (
	viewStarted = "started"
	viewFailed  = "failed"
	viewStopped = "stopped"
	viewDrawn   = "drawn"
	viewPage    = "page"
	viewMessage = "message"
	viewAsk     = "ask"
	viewReply   = "reply"
	viewLog     = "log"
)

// viewScript is the Telegram transport of a page: what it sends goes through
// the object Page.java puts into every frame, which tells the frame's origin,
// and an answer comes back to the frame alone.
var viewScript = `(function () {
var bridge = window.komarugramBridge;
if (!bridge) return;
var send = function (text) { bridge.postMessage(text); };
` + strings.ReplaceAll(proxy, "SEND", "send") + `
bridge.onmessage = function (e) {
  var m = JSON.parse(e.data);
  window.Telegram.WebView.receiveEvent(m.type, m.data);
};
})();`

// systemWebView is the browser of this platform, found where the system has a
// WebView.
var systemWebView = sync.OnceValue(func() browser {
	version, err := viewCall("version", "", "", 0)
	if err != nil || version == "" {
		return browser{}
	}
	return browser{ref: "WebView", banner: "Android System WebView " + version, engine: engineAndroid, found: true}
})

// SetHostView tells the view the client draws in, 0 when it is gone. The view
// is Gio's, and is there only while the event that told of it is handled:
// Java keeps its own hold of it.
func SetHostView(view uintptr) {
	C.pages_host(C.uintptr_t(app.JavaVM()), C.uintptr_t(app.AppContext()), C.uintptr_t(view))
}

func viewCall(method, a, b string, id int64) (string, error) {
	return intent.Call("komarugram.miniapp.Pages", method, a, b, id)
}

// Uploading reports whether the system's dialog for the files a page asked for
// is open: it covers the client, and only Java knows of it.
func Uploading() bool {
	open, err := viewCall("uploading", "", "", 0)
	return err == nil && open != ""
}

// views are the pages by the numbers Java knows them by.
var views = struct {
	sync.Mutex
	last int64
	open map[int64]*androidView
}{open: map[int64]*androidView{}}

type viewResult struct {
	text string
	err  error
}

// androidView is one page: a Mini App's or a site's.
type androidView struct {
	id      int64
	bridge  *Bridge
	started chan struct{}
	exited  chan struct{}

	mu       sync.Mutex
	begun    bool
	stopped  bool
	drawn    bool
	page     EmbedState
	document string // the URL that was loaded last, without its fragment
	err      error
	frames   map[int64]string
	request  int64
	requests map[int64]chan viewResult
	notify   func(EmbedState)
}

func launchWebView(ctx context.Context, raw, dir string, ephemeral bool, transport bool) (*Bridge, error) {
	script := ""
	if transport {
		script = viewScript
	}
	name := "once/" + strconv.FormatInt(time.Now().UnixNano(), 36)
	once := "once"
	if !ephemeral {
		name, once = viewProfile(dir), ""
		// It tells whose the directory is, which holds nothing else:
		// Android keeps the profile itself.
		if err := os.WriteFile(filepath.Join(dir, viewMark), nil, 0o600); err != nil {
			return nil, err
		}
	}
	b := &Bridge{profile: dir, ephemeral: ephemeral, mainThread: true}
	v := &androidView{
		bridge: b, started: make(chan struct{}), exited: make(chan struct{}),
		page: EmbedState{URL: raw}, frames: map[int64]string{}, requests: map[int64]chan viewResult{},
	}
	b.proto, b.exited, b.cancel = v, v.exited, v.close
	views.Lock()
	views.last++
	v.id = views.last
	views.open[v.id] = v
	views.Unlock()
	options := strings.Join([]string{name, once, demoFiles(), script}, "\n")
	if _, err := viewCall("open", raw, options, v.id); err != nil {
		v.gone()
		return nil, err
	}
	select {
	case <-v.started:
	case <-ctx.Done():
		v.close()
		return nil, ctx.Err()
	}
	if err := v.failure(); err != nil {
		v.close()
		return nil, err
	}
	return b, nil
}

// viewMark is the file that marks the directory of a profile of the WebView.
const viewMark = "Android WebView"

// viewProfile names the profile of dir, a directory of profiles' root.
func viewProfile(dir string) string {
	// The kind, the account and the app: resolve makes the paths.
	parts := strings.Split(filepath.ToSlash(dir), "/")
	for i := len(parts) - 1; i >= 0 && i >= len(parts)-3; i-- {
		if parts[i] == "apps" || parts[i] == "shared" || parts[i] == "sites" {
			return "komarugram/" + strings.Join(parts[i:], "/")
		}
	}
	return "komarugram/" + profileKey(filepath.ToSlash(dir))
}

// tidyProfiles has Android delete the profiles whose directories under root
// are gone, and those of pages that were to leave nothing.
func tidyProfiles(root string) {
	if root == "" {
		return
	}
	var names []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Name() == viewMark {
			names = append(names, viewProfile(filepath.Dir(path)))
		}
		return nil
	})
	if err == nil {
		_, err = viewCall("keep", strings.Join(names, "\n"), "", 0)
	}
	if err != nil {
		log.Printf("mini apps: clear the profiles of pages: %v", err)
	}
}

//export Java_komarugram_miniapp_Pages_told
func Java_komarugram_miniapp_Pages_told(env *C.JNIEnv, _ C.jclass, id C.jlong, kind, text, more C.jstring, number C.jlong) {
	str := func(s C.jstring) string {
		n := C.pages_length(env, s)
		if n == 0 {
			return ""
		}
		units := make([]uint16, n)
		C.pages_text(env, s, n, (*C.uint16_t)(unsafe.Pointer(&units[0])))
		return string(utf16.Decode(units))
	}
	what := str(kind)
	if what == viewLog {
		log.Printf("mini apps: %s", str(text))
		return
	}
	views.Lock()
	v := views.open[int64(id)]
	views.Unlock()
	if v == nil {
		return
	}
	switch what {
	case viewStarted:
		v.begin(nil)
	case viewFailed:
		reason := str(text)
		err := fmt.Errorf("WebView: %s", reason)
		if reason == "old WebView" {
			err = ErrOldWebView
		}
		v.begin(err)
	case viewStopped:
		v.gone()
	case viewDrawn:
		v.mu.Lock()
		v.drawn = true
		v.mu.Unlock()
		v.tell()
	case viewPage:
		v.moved(str(text), number&1 != 0, number&2 != 0)
	case viewMessage:
		v.message(str(text), originOf(str(more)), int64(number))
	case viewAsk:
		v.bridge.windowAsk(str(text))
	case viewReply:
		v.reply(int64(number), str(text))
	}
}

// begin takes that the page started, or why it did not or ended.
func (v *androidView) begin(err error) {
	v.mu.Lock()
	if v.err == nil {
		v.err = err
	}
	first := !v.begun
	v.begun = true
	v.mu.Unlock()
	if err != nil {
		v.bridge.mu.Lock()
		if v.bridge.err == nil {
			v.bridge.err = err
		}
		v.bridge.mu.Unlock()
	}
	if first {
		close(v.started)
	}
	v.tell()
}

// gone takes that the page is closed.
func (v *androidView) gone() {
	views.Lock()
	delete(views.open, v.id)
	views.Unlock()
	v.mu.Lock()
	was := v.stopped
	v.stopped = true
	v.mu.Unlock()
	if was {
		return
	}
	v.begin(nil)
	close(v.exited)
	v.tell()
}

func (v *androidView) moved(url string, back, forward bool) {
	document, _, _ := strings.Cut(url, "#")
	v.mu.Lock()
	// Another place in the same document is no navigation.
	another := document != v.document
	v.document = document
	v.page = EmbedState{URL: url, CanBack: back, CanForward: forward}
	v.mu.Unlock()
	if another {
		v.bridge.navigated(url)
	}
	v.tell()
}

func (v *androidView) message(payload, origin string, frame int64) {
	v.mu.Lock()
	v.frames[frame] = origin
	// As many as Page.java can answer.
	delete(v.frames, frame-128)
	v.mu.Unlock()
	v.bridge.message(payload, strconv.FormatInt(frame, 10), origin)
}

func (v *androidView) reply(request int64, value string) {
	v.mu.Lock()
	ch := v.requests[request]
	delete(v.requests, request)
	v.mu.Unlock()
	if ch == nil {
		return
	}
	// The value comes as JSON; what is no string is not asked for.
	var text string
	_ = json.Unmarshal([]byte(value), &text)
	ch <- viewResult{text: text}
}

// tell has whoever shows the page look at it again.
func (v *androidView) tell() {
	v.mu.Lock()
	notify, page := v.notify, v.page
	v.mu.Unlock()
	if notify != nil {
		notify(page)
	}
}

// androidEmbed is the page as the window that shows it has it.
type androidEmbed struct{ *androidView }

func (e androidEmbed) navigate(raw string) { _ = e.androidView.navigate(context.Background(), raw) }

func (v *androidView) embed(changed func(EmbedState)) embedDriver {
	v.mu.Lock()
	v.notify = changed
	v.mu.Unlock()
	return androidEmbed{v}
}

// post asks Java for something; a page that is gone is asked nothing.
func (v *androidView) post(method, a, b string) {
	v.mu.Lock()
	stopped := v.stopped
	v.mu.Unlock()
	if stopped {
		return
	}
	if _, err := viewCall(method, a, b, v.id); err != nil {
		log.Printf("mini apps: %s: %v", method, err)
	}
}

func (v *androidView) setBounds(r image.Rectangle) {
	v.post("place", fmt.Sprintf("%d %d %d %d", r.Min.X, r.Min.Y, r.Dx(), r.Dy()), "")
}

func (v *androidView) setCorner(radius int) { v.post("corner", strconv.Itoa(radius), "") }

func (v *androidView) setBackground(c color.NRGBA) {
	argb := uint32(c.A)<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
	v.post("background", strconv.Itoa(int(int32(argb))), "")
}

func (v *androidView) setVisible(on bool) {
	shown := ""
	if on {
		shown = "on"
	}
	v.post("show", shown, "")
}

func (v *androidView) back()    { v.post("go", "back", "") }
func (v *androidView) forward() { v.post("go", "forward", "") }
func (v *androidView) reload()  { v.post("go", "reload", "") }
func (v *androidView) close()   { v.post("close", "", "") }

func (v *androidView) shutdown(context.Context) error { v.close(); return nil }

func (v *androidView) done() <-chan struct{} { return v.exited }

func (v *androidView) state() EmbedState {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.page
}

// ready reports whether there is something of the page to show.
func (v *androidView) ready() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.drawn && !v.stopped
}

func (v *androidView) failure() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

func (v *androidView) navigate(ctx context.Context, raw string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if originOf(raw) == "" {
		return errors.New("no page's URL")
	}
	v.post("go", "load", raw)
	return nil
}

func (v *androidView) pageOrigin() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return originOf(v.document)
}

func (v *androidView) frameOrigin(frame string) (string, bool) {
	id, err := strconv.ParseInt(frame, 10, 64)
	if err != nil {
		return "", false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	origin, ok := v.frames[id]
	return origin, ok && origin != ""
}

func (v *androidView) eval(ctx context.Context, expression string, value bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ch := make(chan viewResult, 1)
	v.mu.Lock()
	v.request++
	id := v.request
	v.requests[id] = ch
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		delete(v.requests, id)
		v.mu.Unlock()
	}()
	v.post("eval", expression, strconv.FormatInt(id, 10))
	select {
	case r := <-ch:
		return r.text, r.err
	case <-v.exited:
		return "", errors.New("the page is closed")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// evalIn is not Android's: a WebView runs scripts in the main frame alone.
// What is for another one is sent to it (deliver).
func (v *androidView) evalIn(context.Context, string, string) error {
	return errors.New("a WebView runs no script in one frame")
}

// deliver sends an event to the frame that sent a message: Android lets the
// answer through only to the document the message was of.
func (v *androidView) deliver(frame, eventType, data string) error {
	if !json.Valid([]byte(data)) {
		return fmt.Errorf("the data of %s is not JSON", eventType)
	}
	message, err := json.Marshal(map[string]any{"type": eventType, "data": json.RawMessage(data)})
	if err != nil {
		return err
	}
	v.post("send", string(message), frame)
	return nil
}

func (v *androidView) windowSize(context.Context) (int, int, error) {
	return 0, 0, errors.New("the page has no window of its own")
}

func (v *androidView) setWindowBounds(context.Context, int, int, int, int) error {
	return errors.New("the page has no window of its own")
}
