// SPDX-License-Identifier: Unlicense OR MIT

package main

/*
#include <jni.h>
#include <stdint.h>

// simState returns TelephonyManager.getSimState(), which needs no permission,
// or 0 (SIM_STATE_UNKNOWN) where there is no telephony or the call fails.
static jint simState(uintptr_t vmPtr, uintptr_t ctxPtr) {
	JavaVM *vm = (JavaVM *)vmPtr;
	jobject ctx = (jobject)ctxPtr;
	JNIEnv *env = NULL;
	if (vm == NULL || ctx == NULL) {
		return 0;
	}
	int attached = 0;
	if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
		if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK) {
			return 0;
		}
		attached = 1;
	}
	jint state = 0;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		jmethodID getService = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, ctx),
			"getSystemService", "(Ljava/lang/String;)Ljava/lang/Object;");
		jstring name = getService != NULL ? (*env)->NewStringUTF(env, "phone") : NULL;
		jobject phone = name != NULL ? (*env)->CallObjectMethod(env, ctx, getService, name) : NULL;
		if (!(*env)->ExceptionCheck(env) && phone != NULL) {
			jmethodID getState = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, phone), "getSimState", "()I");
			if (getState != NULL) {
				state = (*env)->CallIntMethod(env, phone, getState);
			}
		}
		if ((*env)->ExceptionCheck(env)) {
			// Android 15 throws on a device without telephony.
			(*env)->ExceptionClear(env);
			state = 0;
		}
		(*env)->PopLocalFrame(env, NULL);
	} else {
		(*env)->ExceptionClear(env);
	}
	if (attached) {
		(*vm)->DetachCurrentThread(vm);
	}
	return state;
}
*/
import "C"

import "gioui.org/app"

// hasSIM reports whether the device has a SIM card, a locked one and an eSIM
// too. Where Android does not know, or not yet, it has none.
func hasSIM() bool {
	const (
		unknown  = 0
		absent   = 1
		notReady = 6
	)
	switch C.simState(C.uintptr_t(app.JavaVM()), C.uintptr_t(app.AppContext())) {
	case unknown, absent, notReady:
		return false
	}
	return true
}
