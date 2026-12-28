// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/traffic"
)

// KeepText is how long k is, in words.
func KeepText(l localization.Catalog, k model.KeepMedia) string {
	switch k {
	case model.KeepForever:
		return l.T("usage.keep_never")
	case model.KeepDay:
		return l.T("usage.keep_day")
	case model.KeepTwoDays:
		return l.T("usage.keep_two_days")
	case model.KeepWeek:
		return l.T("usage.keep_week")
	case model.KeepMonth:
		return l.T("usage.keep_month")
	}
	return l.Count("duration.days", int(k), nil)
}

// RuleKeys are the texts of the types of chats media are kept by, in the order
// of model.StorageRule.
var RuleKeys = [model.StorageRules]string{"usage.rule_private", "folders.groups", "folders.channels", "usage.stories"}

// LimitText is the maximum size of gb, as preferences.MediaRules.MaxGB.
func LimitText(l localization.Catalog, gb int) string {
	switch gb {
	case preferences.MediaNoLimit:
		return l.T("usage.limit_none")
	case 0:
		return "512 " + l.T("size.megabytes")
	}
	return strconv.Itoa(gb) + " " + l.T("usage.gb")
}

// LimitChoices are the maximum sizes offered on a disk of capacity bytes, 0
// when not known: Telegram for Android's, and this client's own first one.
func LimitChoices(capacity int64, current int) []int {
	out := []int{0}
	for _, gb := range []int{2, 5, 16, 32} {
		if gb == 2 || capacity == 0 || capacity > int64(gb)<<30 {
			out = append(out, gb)
		}
	}
	if current > 0 && !slices.Contains(out, current) {
		out = append(out, current)
		slices.Sort(out)
	}
	return append(out, preferences.MediaNoLimit)
}

// ExceptionTitle names the chat of an exception, but for its name with private.
func ExceptionTitle(l localization.Catalog, e model.StorageException, private bool) string {
	switch {
	case private:
		return l.T("usage.chat")
	case e.Title == "":
		return fmt.Sprintf("%s %d", l.T("usage.chat"), e.Chat)
	}
	return e.Title
}

// LimitBytes is the maximum of gb, 0 for none.
func LimitBytes(gb int) int64 {
	switch gb {
	case preferences.MediaNoLimit:
		return 0
	case 0:
		return model.DefaultMediaLimit
	}
	return int64(gb) << 30
}

// KeepMessageDays are the days of messages offered to stay as the cache is
// cleared of them, 0 for none, and KeepMessageKeys their texts.
var KeepMessageDays = []int{30, 91, 365, 0}

var KeepMessageKeys = map[int]string{30: "messages.keep_month", 91: "messages.keep_quarter", 365: "messages.keep_year", 0: "messages.keep_none"}

// ClearedText says what clearing messages came to.
func ClearedText(l localization.Catalog, r model.CleanupResult) string {
	text := l.Count("messages.done", int(r.Removed.Count), map[string]string{"count": GroupDigits(int(r.Removed.Count))})
	if r.Freed > 0 {
		text += " " + l.T("cleanup.freed") + " " + UsageSize(l, r.Freed) + "."
	}
	switch {
	case r.Cancelled:
		return l.T("cleanup.cancelled") + " " + text
	case r.Partial:
		return l.T("messages.partial") + " " + text
	}
	return text
}

// NetworkKeys are the texts of traffic's categories.
var NetworkKeys = [...]string{
	traffic.Telegram: "network.telegram", traffic.Files: "network.files", traffic.CDN: "network.cdn",
	traffic.Service: "network.service", traffic.Web: "network.web", traffic.Resources: "network.resources",
}

// GroupDigits is n with a space between the thousands.
func GroupDigits(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteRune(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// SizeText is the size of a file, as sendfiles.Size writes it, in the units of
// the language.
func SizeText(l localization.Catalog, size int64) string {
	return sendfiles.SizeIn(size, l.T("size.bytes"), l.T("size.kilobytes"), l.T("size.megabytes"))
}

// UsageSize is a size that may be of gigabytes and more.
func UsageSize(l localization.Catalog, n int64) string {
	if n >= 1<<40 {
		return fmt.Sprintf("%.1f %s", float64(n)/(1<<40), l.T("usage.tb"))
	}
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f %s", float64(n)/(1<<30), l.T("usage.gb"))
	}
	return SizeText(l, n)
}

// UsageKeys are the texts of model.StorageCategory.
var UsageKeys = [...]string{"usage.photos", "usage.videos", "usage.gifs", "usage.files", "usage.music", "usage.voice", "usage.stories", "usage.stickers", "usage.avatars", "usage.misc"}

// ProfileName names a Mini App profile: its bot by the name its account's
// cache knows, or by its id; a site by its host; a username with its @.
func ProfileName(l localization.Catalog, sh model.StorageShare) string {
	if sh.Sites {
		name := l.T("usage.profile_sites")
		switch sh.App {
		case "chromium":
			name += " · Chromium"
		case "firefox":
			name += " · Firefox"
		case "webview2":
			name += " · WebView2"
		}
		return name
	}
	if sh.Gone {
		return l.T("usage.profile_gone") + " · " + sh.Account
	}
	if sh.App == "" {
		return l.T("usage.profile_shared")
	}
	name := sh.Name
	if name == "" {
		if _, err := strconv.ParseInt(sh.App, 10, 64); err == nil {
			name = l.Format("usage.bot", map[string]string{"id": sh.App})
		} else if strings.Contains(sh.App, ".") {
			name = sh.App
		} else {
			name = "@" + sh.App
		}
	}
	if sh.Legacy {
		// A profile of earlier versions, which every account shared.
		name += " · " + l.T("usage.profile_old")
	}
	return name
}

// ShareKeys are the texts of what the application keeps beside the accounts'
// data, by its kind.
var ShareKeys = [...]string{
	model.ShareOther: "usage.share_other", model.ShareMiniApps: "usage.share_miniapps", model.ShareDecoders: "usage.share_decoders",
	model.ShareEmoji: "usage.share_emoji", model.ShareLanguages: "usage.share_languages", model.ShareWallpapers: "usage.share_wallpapers",
	model.ShareCrashes: "usage.share_crashes", model.ShareSettings: "usage.share_settings", model.ShareFonts: "usage.share_fonts",
}

// CleanupText says what clearing the cache came to.
func CleanupText(l localization.Catalog, r model.CleanupResult) string {
	text := l.T("cleanup.removed") + " " + UsageSize(l, r.Removed.Bytes) + " · " + l.T("cleanup.freed") + " " + UsageSize(l, r.Freed)
	switch {
	case r.Cancelled:
		return l.T("cleanup.cancelled") + " " + text
	case r.Partial:
		return l.T("cleanup.partial") + " " + text
	}
	return text
}

// ProfileCleanupText says what clearing a Mini App's profile came to.
func ProfileCleanupText(l localization.Catalog, r model.CleanupResult) string {
	switch {
	case r.Partial && r.Err != nil:
		return l.T("cleanup.profile_error") + " " + r.Err.Error()
	case r.Partial:
		return l.T("cleanup.profile_failed")
	}
	return l.T("cleanup.freed") + " " + UsageSize(l, r.Freed)
}
