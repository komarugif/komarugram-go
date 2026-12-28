// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// AutoPeerKeys are the texts of the types of chats, in the order of
// model.AutoPeer.
var AutoPeerKeys = [model.AutoPeers]string{"autoload.private", "autoload.groups", "autoload.channels"}

// AutoKinds are the texts of the kinds of media, in the order of
// AutoKindFlags.
var AutoKinds = []string{"autoload.photos", "autoload.gifs", "autoload.videos", "autoload.files"}

// AutoLimits are the sizes offered, in mebibytes.
var AutoLimits = []int{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, preferences.AutoLimitMax}

// AutoKindFlags are the kinds of AutoKinds r downloads.
func AutoKindFlags(r preferences.AutoDownloadRule) [4]bool {
	return [4]bool{!r.NoPhotos, !r.NoGIFs, r.Videos, r.Files}
}

// SetAutoKind has r download the kind i of AutoKinds, or not.
func SetAutoKind(r *preferences.AutoDownloadRule, i int, on bool) {
	switch i {
	case 0:
		r.NoPhotos = !on
	case 1:
		r.NoGIFs = !on
	case 2:
		r.Videos = on
	case 3:
		r.Files = on
	}
}

// AutoLimitOf is the size of the largest video or file r downloads, in
// mebibytes.
func AutoLimitOf(r preferences.AutoDownloadRule) int {
	if r.LimitMB == 0 {
		return preferences.AutoLimitDefault
	}
	return r.LimitMB
}

// AutoUpTo is "up to N MB".
func AutoUpTo(l localization.Catalog, mb int) string {
	return l.Format("autoload.up_to", map[string]string{"size": strconv.Itoa(mb) + " " + l.T("size.megabytes")})
}

// AutoText is what r downloads, in words.
func AutoText(l localization.Catalog, r preferences.AutoDownloadRule) string {
	var parts []string
	for i, on := range AutoKindFlags(r) {
		if on {
			parts = append(parts, l.T(AutoKinds[i]))
		}
	}
	if len(parts) == 0 {
		return l.T("autoload.nothing")
	}
	text := strings.Join(parts, ", ")
	if r.Videos || r.Files {
		text += " " + AutoUpTo(l, AutoLimitOf(r))
	}
	return text
}

// AutoLimitChoices are the sizes offered beside the one chosen.
func AutoLimitChoices(current int) []int {
	limits := slices.Clone(AutoLimits)
	if !slices.Contains(limits, current) {
		limits = append(limits, current)
		slices.Sort(limits)
	}
	return limits
}
