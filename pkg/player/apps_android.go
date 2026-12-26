// SPDX-License-Identifier: Unlicense OR MIT

package player

import (
	"errors"

	"komarugram/pkg/intent"
)

// HandsOver tells a system whose players are handed a file (HandOver)
// rather than started and driven (Open).
const HandsOver = true

// appPackages are the players known by name. The build names them in the
// manifest's queries (.github/workflows/android.yml), or Android would not
// tell whether they are there.
var appPackages = map[Kind]string{MPV: "is.xyz.mpv", VLC: "org.videolan.vlc"}

// vlcVideo is VLC's player itself. The activity that takes intents asks for
// all the device's files before it plays even a stream; for sound there is no
// other.
const vlcVideo = "org.videolan.vlc.gui.video.VideoPlayerActivity"

// appPackage is the app of kind that is installed, "" for none; System needs
// none, and is named as itself.
func appPackage(kind Kind) string {
	if kind == System {
		return string(System)
	}
	if name := appPackages[kind]; name != "" {
		if _, ok := intent.Version(name); ok {
			return name
		}
	}
	return ""
}

func appVersion(kind Kind) (string, bool) { return intent.Version(appPackages[kind]) }

// HandOver has the app kind play source, a URL; System leaves it to Android
// which one, as Telegram's own client does: it asks the user among all that
// open such a file.
func HandOver(kind Kind, source string, media Media) error {
	v := intent.View{URI: source, Type: media.kind(), Package: appPackages[kind], Title: media.Title, Position: media.Start}
	if kind == VLC && !media.Audio {
		direct := v
		direct.Class = vlcVideo
		if intent.Start(direct) == nil {
			return nil
		}
		// Another version of VLC may not have it.
	}
	err := intent.Start(v)
	if errors.Is(err, intent.ErrNoApp) {
		return ErrNoApp
	}
	return err
}
