// SPDX-License-Identifier: Unlicense OR MIT

package intent

/*
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "jni_android.h"

// Calls a static method of a class of the client's that takes a context, two
// texts and a number and returns a text. The texts are UTF-16. The answer is
// malloc'ed, NULL where the call fails.
static uint16_t *java_call(uintptr_t vmPtr, uintptr_t ctxPtr, const char *className, const char *method, const uint16_t *a, int32_t aLen, const uint16_t *b, int32_t bLen, int64_t id, int32_t *outLen) {
	static const uint16_t none = 0;
	JavaVM *vm = (JavaVM *)vmPtr;
	jobject ctx = (jobject)ctxPtr;
	int attached;
	JNIEnv *env = ctx != NULL ? enter(vm, &attached) : NULL;
	if (env == NULL) {
		return NULL;
	}
	uint16_t *out = NULL;
	*outLen = 0;
	// FindClass knows only the system's classes on a thread of Go's.
	jmethodID getLoader = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, ctx), "getClassLoader", "()Ljava/lang/ClassLoader;");
	jobject loader = getLoader != NULL ? (*env)->CallObjectMethod(env, ctx, getLoader) : NULL;
	if ((*env)->ExceptionCheck(env) || loader == NULL) {
		goto done;
	}
	jmethodID load = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, loader), "loadClass", "(Ljava/lang/String;)Ljava/lang/Class;");
	jstring name = load != NULL ? (*env)->NewStringUTF(env, className) : NULL;
	jclass class = name != NULL ? (jclass)(*env)->CallObjectMethod(env, loader, load, name) : NULL;
	if ((*env)->ExceptionCheck(env) || class == NULL) {
		goto done;
	}
	jmethodID m = (*env)->GetStaticMethodID(env, class, method, "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;J)Ljava/lang/String;");
	jstring ja = m != NULL ? (*env)->NewString(env, (const jchar *)(a != NULL ? a : &none), aLen) : NULL;
	jstring jb = ja != NULL ? (*env)->NewString(env, (const jchar *)(b != NULL ? b : &none), bLen) : NULL;
	if (jb == NULL) {
		goto done;
	}
	jstring got = (jstring)(*env)->CallStaticObjectMethod(env, class, m, ctx, ja, jb, (jlong)id);
	if ((*env)->ExceptionCheck(env) || got == NULL) {
		goto done;
	}
	jsize n = (*env)->GetStringLength(env, got);
	out = malloc(((size_t)n + 1) * sizeof *out);
	if (out != NULL) {
		(*env)->GetStringRegion(env, got, 0, n, (jchar *)out);
		*outLen = n;
	}
done:
	threw(env);
	leave(vm, env, attached);
	return out;
}

static inline int32_t files_length(JNIEnv *env, jstring s) {
	return s != NULL ? (*env)->GetStringLength(env, s) : 0;
}

static inline void files_text(JNIEnv *env, jstring s, int32_t n, uint16_t *out) {
	(*env)->GetStringRegion(env, s, 0, n, (jchar *)out);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"gioui.org/app"
)

// File is a file of another app's, chosen in a dialog of the system's.
type File struct {
	*os.File
	// Called is its name, as the app has it: anything at all.
	Called string
	// address is where a file being written is, "" where it cannot be
	// removed.
	address string
}

// answer is what a dialog came back with.
type answer struct {
	files, names []string
	problem      string
}

var dialogs = struct {
	sync.Mutex
	last int64
	open map[int64]chan answer
}{open: map[int64]chan answer{}}

// call calls method of Files.java.
func call(method, a, b string, id int64) (string, error) {
	return Call("komarugram.intent.Files", method, a, b, id)
}

// Call calls a static method of a Java class of the client's, one that lies
// beside the Go files of its package: it takes the application's context, two
// texts and a number, and returns a text, a problem after "!".
func Call(class, method, a, b string, id int64) (string, error) {
	className := C.CString(class)
	defer C.free(unsafe.Pointer(className))
	name := C.CString(method)
	defer C.free(unsafe.Pointer(name))
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	var n C.int32_t
	out := C.java_call(C.uintptr_t(app.JavaVM()), C.uintptr_t(app.AppContext()), className, name,
		(*C.uint16_t)(unsafe.SliceData(ua)), C.int32_t(len(ua)), (*C.uint16_t)(unsafe.SliceData(ub)), C.int32_t(len(ub)), C.int64_t(id), &n)
	if out == nil {
		return "", fmt.Errorf("intent: %s: Android's calls failed", method)
	}
	defer C.free(unsafe.Pointer(out))
	text := string(utf16.Decode(unsafe.Slice((*uint16)(unsafe.Pointer(out)), int(n))))
	if problem, failed := strings.CutPrefix(text, "!"); failed {
		return "", problemOf(problem)
	}
	return text, nil
}

func problemOf(problem string) error {
	if problem == "no app" {
		return ErrNoApp
	}
	return errors.New(problem)
}

// ask opens a dialog with method and waits for its answer.
func ask(ctx context.Context, method, a, b string) (answer, error) {
	came := make(chan answer, 1)
	dialogs.Lock()
	dialogs.last++
	id := dialogs.last
	dialogs.open[id] = came
	dialogs.Unlock()
	forget := func() {
		dialogs.Lock()
		delete(dialogs.open, id)
		dialogs.Unlock()
	}
	if _, err := call(method, a, b, id); err != nil {
		forget()
		return answer{}, err
	}
	select {
	case got := <-came:
		if got.problem != "" {
			return answer{}, problemOf(got.problem)
		}
		return got, nil
	case <-ctx.Done():
		forget()
		// It may have come at the same time.
		select {
		case got := <-came:
			got.close()
		default:
		}
		return answer{}, ctx.Err()
	}
}

func (a answer) close() {
	for _, number := range a.files {
		if f := fileOf(number); f != nil {
			f.Close()
		}
	}
}

// fileOf is the open file Java gave the number of, which is ours from then on.
func fileOf(number string) *os.File {
	fd, err := strconv.Atoi(number)
	if err != nil || fd < 0 {
		return nil
	}
	return os.NewFile(uintptr(fd), "chosen")
}

//export Java_komarugram_intent_Files_chosen
func Java_komarugram_intent_Files_chosen(env *C.JNIEnv, _ C.jclass, id C.jlong, files, names, problem C.jstring) {
	text := func(s C.jstring) string {
		n := C.files_length(env, s)
		if n == 0 {
			return ""
		}
		units := make([]uint16, n)
		C.files_text(env, s, n, (*C.uint16_t)(unsafe.Pointer(&units[0])))
		return string(utf16.Decode(units))
	}
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	got := answer{files: lines(text(files)), names: lines(text(names)), problem: text(problem)}
	dialogs.Lock()
	came := dialogs.open[int64(id)]
	delete(dialogs.open, int64(id))
	if came != nil {
		came <- got
	}
	dialogs.Unlock()
	if came == nil {
		got.close()
	}
}

// Choose asks for files in the system's dialog, with one of extensions, dots
// included, or any for none: a hint, which the app that keeps them may not
// heed. The caller closes them. A cancelled dialog chooses none.
func Choose(ctx context.Context, extensions []string, several bool) ([]*File, error) {
	many := ""
	if several {
		many = "several"
	}
	got, err := ask(ctx, "choose", strings.Join(extensions, "\n"), many)
	if err != nil {
		return nil, err
	}
	if len(got.names) != len(got.files) {
		got.close()
		return nil, errors.New("intent: files without names")
	}
	var chosen []*File
	for i, number := range got.files {
		if f := fileOf(number); f != nil {
			chosen = append(chosen, &File{File: f, Called: got.names[i]})
		}
	}
	return chosen, nil
}

// Create asks in the system's dialog where to save a file called name, and
// returns it empty, to be written and given to Finish; nil when the dialog
// was cancelled.
func Create(ctx context.Context, name string) (*File, error) {
	got, err := ask(ctx, "create", name, "")
	if err != nil || len(got.files) == 0 {
		return nil, err
	}
	if len(got.files) != 1 || len(got.names) != 2 {
		got.close()
		return nil, errors.New("intent: not one file to write")
	}
	f := fileOf(got.files[0])
	if f == nil {
		return nil, errors.New("intent: no file to write")
	}
	return &File{File: f, Called: got.names[0], address: got.names[1]}, nil
}

// Finish closes a file of Create's written with err, and removes it where it
// is not whole.
func (f *File) Finish(err error) error {
	if closed := f.Close(); err == nil {
		// One kept on the network may fail only here.
		err = closed
	}
	if f.address != "" {
		failed := ""
		if err != nil {
			failed = "failed"
		}
		// Of a whole file, only a permission nothing needs is left.
		_, _ = call("done", f.address, failed, 0)
	}
	return err
}

// Answer is what came of asking the user for a permission.
type Answer uint8

const (
	Refused Answer = iota
	Allowed
	// NotAsked is Android's own refusal, after the user's: only the settings
	// of the app give the permission then.
	NotAsked
)

// RequestPermission has Android ask the user for permission, one of the
// manifest's, and waits for the answer.
func RequestPermission(ctx context.Context, permission string) (Answer, error) {
	got, err := ask(ctx, "permission", permission, "")
	if err != nil || len(got.names) == 0 {
		return Refused, err
	}
	switch got.names[0] {
	case "allowed":
		return Allowed, nil
	case "not asked":
		return NotAsked, nil
	}
	return Refused, nil
}

// Permit reports whether the client has permission, asking the user for one it
// does not have.
func Permit(ctx context.Context, permission string) (bool, error) {
	if granted, err := call("granted", permission, "", 0); err != nil || granted != "" {
		return granted != "", err
	}
	answer, err := RequestPermission(ctx, permission)
	return answer == Allowed, err
}

// Folder is the directory "Download" or "Pictures" that the user sees and the
// client writes to: the one all apps share from Android 11 on, the client's
// own before it. It is "" where there is none.
func Folder(kind string) string {
	path, err := call("folder", kind, "", 0)
	if err != nil {
		return ""
	}
	return path
}

// OwnFolder is the client's own directory of the shared storage, made if it is
// not there, or "" without one. Other apps do not see it, and adb does.
func OwnFolder() string {
	path, err := call("own", "", "", 0)
	if err != nil {
		return ""
	}
	return path
}

// Open opens the file at path in the app of its kind, which the user picks.
func Open(path string) error {
	address, err := call("address", path, "", 0)
	if err != nil {
		return err
	}
	// Its type is told by SharedFiles.java.
	return Start(View{URI: address, Read: true})
}

// Show opens the directory at path in the app of files.
func Show(path string) error {
	_, err := call("show", path, "", 0)
	return err
}

// CopyPicture puts a PNG picture on the clipboard: Android keeps there only
// the address of a file, which stays until the next one is copied.
func CopyPicture(png []byte) error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	// SharedFiles.java reads from there.
	dir := filepath.Join(cache, "shared")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	before, _ := filepath.Glob(filepath.Join(dir, "picture-*.png"))
	f, err := os.CreateTemp(dir, "picture-*.png")
	if err != nil {
		return err
	}
	_, err = f.Write(png)
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err == nil {
		_, err = call("copy", f.Name(), "", 0)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	for _, path := range before {
		os.Remove(path)
	}
	return nil
}

// PastePicture opens the picture on the clipboard, of any format; nil where
// there is none.
func PastePicture() (*os.File, error) {
	number, err := call("paste", "", "", 0)
	if err != nil || number == "" {
		return nil, err
	}
	return fileOf(number), nil
}
