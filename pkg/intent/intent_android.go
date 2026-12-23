// SPDX-License-Identifier: Unlicense OR MIT

package intent

/*
#include <jni.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// An env for the calling thread, attached for the call where it was not.
static JNIEnv *enter(JavaVM *vm, int *attached) {
	JNIEnv *env = NULL;
	*attached = 0;
	if (vm == NULL) {
		return NULL;
	}
	if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
		if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK) {
			return NULL;
		}
		*attached = 1;
	}
	if ((*env)->PushLocalFrame(env, 24) != 0) {
		(*env)->ExceptionClear(env);
		if (*attached) {
			(*vm)->DetachCurrentThread(vm);
		}
		return NULL;
	}
	return env;
}

static void leave(JavaVM *vm, JNIEnv *env, int attached) {
	(*env)->PopLocalFrame(env, NULL);
	if (attached) {
		(*vm)->DetachCurrentThread(vm);
	}
}

static int threw(JNIEnv *env) {
	if (!(*env)->ExceptionCheck(env)) {
		return 0;
	}
	(*env)->ExceptionClear(env);
	return 1;
}

enum { text_uri, text_type, text_package, text_class, text_title, texts };

// Starts the activity: 0 once it is started, 1 where none takes the intent or
// lets itself be started, -1 where the calls fail. The texts, in UTF-16, lie
// one after another in text; one of no length is not given. position is in
// milliseconds, below 0 for none.
static int view(uintptr_t vmPtr, uintptr_t ctxPtr, const uint16_t *text, const int32_t *lengths, int32_t position) {
	JavaVM *vm = (JavaVM *)vmPtr;
	jobject ctx = (jobject)ctxPtr;
	int attached;
	JNIEnv *env = ctx != NULL ? enter(vm, &attached) : NULL;
	if (env == NULL) {
		return -1;
	}
	int result = -1;
	jstring s[texts] = {0};
	for (int i = 0; i < texts; i++) {
		if (lengths[i] > 0) {
			s[i] = (*env)->NewString(env, (const jchar *)text, lengths[i]);
			if (s[i] == NULL) {
				goto done;
			}
		}
		text += lengths[i];
	}
	jclass uriClass = (*env)->FindClass(env, "android/net/Uri");
	jclass intentClass = uriClass != NULL ? (*env)->FindClass(env, "android/content/Intent") : NULL;
	if (intentClass == NULL) {
		goto done;
	}
	jmethodID parse = (*env)->GetStaticMethodID(env, uriClass, "parse", "(Ljava/lang/String;)Landroid/net/Uri;");
	jmethodID make = (*env)->GetMethodID(env, intentClass, "<init>", "(Ljava/lang/String;Landroid/net/Uri;)V");
	jmethodID setDataAndType = (*env)->GetMethodID(env, intentClass, "setDataAndType", "(Landroid/net/Uri;Ljava/lang/String;)Landroid/content/Intent;");
	jmethodID setPackage = (*env)->GetMethodID(env, intentClass, "setPackage", "(Ljava/lang/String;)Landroid/content/Intent;");
	jmethodID setClassName = (*env)->GetMethodID(env, intentClass, "setClassName", "(Ljava/lang/String;Ljava/lang/String;)Landroid/content/Intent;");
	jmethodID addFlags = (*env)->GetMethodID(env, intentClass, "addFlags", "(I)Landroid/content/Intent;");
	jmethodID putString = (*env)->GetMethodID(env, intentClass, "putExtra", "(Ljava/lang/String;Ljava/lang/String;)Landroid/content/Intent;");
	jmethodID putInt = (*env)->GetMethodID(env, intentClass, "putExtra", "(Ljava/lang/String;I)Landroid/content/Intent;");
	jmethodID start = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, ctx), "startActivity", "(Landroid/content/Intent;)V");
	if ((*env)->ExceptionCheck(env)) {
		goto done;
	}
	jobject uri = (*env)->CallStaticObjectMethod(env, uriClass, parse, s[text_uri]);
	jstring action = !(*env)->ExceptionCheck(env) ? (*env)->NewStringUTF(env, "android.intent.action.VIEW") : NULL;
	jobject intent = action != NULL ? (*env)->NewObject(env, intentClass, make, action, uri) : NULL;
	if (intent == NULL) {
		goto done;
	}
	if (s[text_type] != NULL) {
		(*env)->CallObjectMethod(env, intent, setDataAndType, uri, s[text_type]);
	}
	if (s[text_class] != NULL) {
		(*env)->CallObjectMethod(env, intent, setClassName, s[text_package], s[text_class]);
	} else if (s[text_package] != NULL) {
		(*env)->CallObjectMethod(env, intent, setPackage, s[text_package]);
	}
	// FLAG_ACTIVITY_NEW_TASK: it is not started from an activity.
	(*env)->CallObjectMethod(env, intent, addFlags, 0x10000000);
	if ((*env)->ExceptionCheck(env)) {
		goto done;
	}
	if (s[text_title] != NULL) {
		(*env)->CallObjectMethod(env, intent, putString, (*env)->NewStringUTF(env, "title"), s[text_title]);
	}
	if (position >= 0) {
		(*env)->CallObjectMethod(env, intent, putInt, (*env)->NewStringUTF(env, "position"), (jint)position);
	}
	if ((*env)->ExceptionCheck(env)) {
		goto done;
	}
	(*env)->CallVoidMethod(env, ctx, start, intent);
	result = threw(env);
done:
	threw(env);
	leave(vm, env, attached);
	return result;
}

// Writes the version of the app name to out, "" for one of none, and returns
// 1; 0 where the app is not there, or not told of.
static int version(uintptr_t vmPtr, uintptr_t ctxPtr, const char *name, char *out, size_t size) {
	JavaVM *vm = (JavaVM *)vmPtr;
	jobject ctx = (jobject)ctxPtr;
	int attached;
	JNIEnv *env = ctx != NULL ? enter(vm, &attached) : NULL;
	if (env == NULL) {
		return 0;
	}
	int found = 0;
	out[0] = 0;
	jmethodID getManager = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, ctx), "getPackageManager", "()Landroid/content/pm/PackageManager;");
	jobject manager = getManager != NULL ? (*env)->CallObjectMethod(env, ctx, getManager) : NULL;
	if ((*env)->ExceptionCheck(env) || manager == NULL) {
		goto done;
	}
	jmethodID getInfo = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, manager), "getPackageInfo", "(Ljava/lang/String;I)Landroid/content/pm/PackageInfo;");
	jstring package = getInfo != NULL ? (*env)->NewStringUTF(env, name) : NULL;
	jobject info = package != NULL ? (*env)->CallObjectMethod(env, manager, getInfo, package, 0) : NULL;
	if ((*env)->ExceptionCheck(env) || info == NULL) {
		goto done;
	}
	found = 1;
	jfieldID field = (*env)->GetFieldID(env, (*env)->GetObjectClass(env, info), "versionName", "Ljava/lang/String;");
	jstring told = field != NULL ? (jstring)(*env)->GetObjectField(env, info, field) : NULL;
	const char *chars = told != NULL ? (*env)->GetStringUTFChars(env, told, NULL) : NULL;
	if (chars != NULL) {
		strncpy(out, chars, size - 1);
		out[size - 1] = 0;
		(*env)->ReleaseStringUTFChars(env, told, chars);
	}
done:
	threw(env);
	leave(vm, env, attached);
	return found;
}
*/
import "C"

import (
	"errors"
	"math"
	"unicode/utf16"
	"unsafe"

	"gioui.org/app"
)

// Start opens v, ErrNoApp where no app does.
func Start(v View) error {
	if v.URI == "" || v.Class != "" && v.Package == "" {
		return errors.New("intent: nothing to open")
	}
	var text []uint16
	var lengths [C.texts]C.int32_t
	for i, s := range [C.texts]string{C.text_uri: v.URI, C.text_type: v.Type, C.text_package: v.Package, C.text_class: v.Class, C.text_title: v.Title} {
		// In UTF-16: JNI's own UTF-8 is not the one of strings with emoji.
		units := utf16.Encode([]rune(s))
		text = append(text, units...)
		lengths[i] = C.int32_t(len(units))
	}
	position := C.int32_t(-1)
	if ms := v.Position.Milliseconds(); ms > 0 && ms <= math.MaxInt32 {
		position = C.int32_t(ms)
	}
	switch C.view(C.uintptr_t(app.JavaVM()), C.uintptr_t(app.AppContext()), (*C.uint16_t)(unsafe.SliceData(text)), &lengths[0], position) {
	case 0:
		return nil
	case 1:
		return ErrNoApp
	}
	return errors.New("intent: Android's calls failed")
}

// Version is the version of the app name, and whether it is installed. The
// app's manifest must name it in its queries (gogio's -queries): from Android
// 11 on the rest are not told of.
func Version(name string) (string, bool) {
	id := C.CString(name)
	defer C.free(unsafe.Pointer(id))
	var out [64]C.char
	if C.version(C.uintptr_t(app.JavaVM()), C.uintptr_t(app.AppContext()), id, &out[0], C.size_t(len(out))) == 0 {
		return "", false
	}
	return C.GoString(&out[0]), true
}
