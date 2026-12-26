// SPDX-License-Identifier: Unlicense OR MIT

// What the calls of this package into Java share.

#include <jni.h>
#include <stddef.h>

// An env for the calling thread, attached for the call where it was not.
static inline JNIEnv *enter(JavaVM *vm, int *attached) {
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

static inline void leave(JavaVM *vm, JNIEnv *env, int attached) {
	(*env)->PopLocalFrame(env, NULL);
	if (attached) {
		(*vm)->DetachCurrentThread(vm);
	}
}

static inline int threw(JNIEnv *env) {
	if (!(*env)->ExceptionCheck(env)) {
		return 0;
	}
	(*env)->ExceptionClear(env);
	return 1;
}
