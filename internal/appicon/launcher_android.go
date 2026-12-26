// SPDX-License-Identifier: Unlicense OR MIT

package appicon

import "komarugram/pkg/intent"

// SetLauncher has Android's launcher show the icon of choice, one of Choices.
// It is changed with the days there, whether the client runs or not
// (LauncherIcon.java).
func SetLauncher(choice string) error {
	_, err := intent.Call("komarugram.appicon.LauncherIcon", "choose", choice, "", 0)
	return err
}
