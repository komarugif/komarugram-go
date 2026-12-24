// SPDX-License-Identifier: Unlicense OR MIT

package program

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"komarugram/pkg/intent"
)

// OpenURL opens a link in the app that takes it, as Telegram for Android
// does; a file in one of its kind, and a directory in the app of files.
func OpenURL(target string) error {
	if filepath.IsAbs(target) {
		info, err := os.Stat(target)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return intent.Show(target)
		}
		return intent.Open(target)
	}
	u, err := url.Parse(target)
	if err != nil {
		return err
	}
	switch strings.ToLower(u.Scheme) {
	case "", "file", "content", "javascript", "intent", "android-app":
		// Not links: what they name is on the device, and a message must
		// not have the client open it.
		return errors.New("unsupported external link")
	}
	return intent.Start(intent.View{URI: target})
}
