// SPDX-License-Identifier: Unlicense OR MIT

package main

/*
#include <stdlib.h>
#include <sys/system_properties.h>
*/
import "C"

import "unsafe"

// demoArgs returns the demo's arguments from a system property, which adb
// sets and an app cannot: Android starts an app without a command line. A
// restart of the device clears it (docs/BUILD_ANDROID.md, "The demo").
func demoArgs() string {
	name := C.CString("debug.komarugram.args")
	defer C.free(unsafe.Pointer(name))
	var value [C.PROP_VALUE_MAX]C.char
	n := C.__system_property_get(name, &value[0])
	return C.GoStringN(&value[0], n)
}
