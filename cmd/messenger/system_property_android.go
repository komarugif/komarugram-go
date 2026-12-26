// SPDX-License-Identifier: Unlicense OR MIT

package main

/*
#include <stdlib.h>
#include <sys/system_properties.h>
*/
import "C"

import "unsafe"

// systemProperty is the value of Android's system property name, "" for none.
func systemProperty(name string) string {
	key := C.CString(name)
	defer C.free(unsafe.Pointer(key))
	var value [C.PROP_VALUE_MAX]C.char
	n := C.__system_property_get(key, &value[0])
	return C.GoStringN(&value[0], n)
}
