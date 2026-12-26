// SPDX-License-Identifier: Unlicense OR MIT

package main

// demoArgs returns the demo's arguments from a system property, which adb
// sets and an app cannot: Android starts an app without a command line. A
// restart of the device clears it (docs/BUILD_ANDROID.md, "The demo").
func demoArgs() string { return systemProperty("debug.komarugram.args") }
