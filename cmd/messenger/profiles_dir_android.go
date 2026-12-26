// SPDX-License-Identifier: Unlicense OR MIT

package main

import "komarugram/pkg/intent"

// profilesDir is where profiles are saved by default: the app's directory of
// the shared storage, which it writes and adb reads.
const profilesDir = "/sdcard/Android/data/io.github.komarugif.komarugram/files/profiles"

// makeProfilesDir has Android make the app's directory, where it is not there
// yet: made by the app or by adb, the other is kept out of it.
func makeProfilesDir() { intent.OwnFolder() }
