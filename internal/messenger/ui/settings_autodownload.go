// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"strconv"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/slider"

	"gioui.org/io/key"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// autoDownloadView is the card of Data and Storage that says which media
// download on their own, by the type of the chat, as Telegram Desktop's
// "Automatic media download"; a dialog changes each type, and saves it with a
// button.
type autoDownloadView struct {
	prefs *preferences.Store

	rows         [model.AutoPeers]settingsItem
	dialog       modal
	scroll       layout.List
	peer         model.AutoPeer
	kinds        *checkbox.Checkboxes[string]
	limit        *slider.Slider
	cancel, save surface
}

var (
	autoPeerKeys = [model.AutoPeers]string{"autoload.private", "autoload.groups", "autoload.channels"}
	autoKinds    = []string{"autoload.photos", "autoload.gifs", "autoload.videos", "autoload.files"}
	// autoLimits are the sizes offered, in mebibytes.
	autoLimits = []int{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, preferences.AutoLimitMax}
)

// autoKindFlags are the kinds of autoKinds r downloads.
func autoKindFlags(r preferences.AutoDownloadRule) [4]bool {
	return [4]bool{!r.NoPhotos, !r.NoGIFs, r.Videos, r.Files}
}

func autoLimitOf(r preferences.AutoDownloadRule) int {
	if r.LimitMB == 0 {
		return preferences.AutoLimitDefault
	}
	return r.LimitMB
}

// autoUpTo is "up to N MB".
func autoUpTo(l localization.Catalog, mb int) string {
	return l.Format("autoload.up_to", map[string]string{"size": strconv.Itoa(mb) + " " + l.T("size.megabytes")})
}

// autoText is what r downloads, in words.
func autoText(l localization.Catalog, r preferences.AutoDownloadRule) string {
	var parts []string
	for i, on := range autoKindFlags(r) {
		if on {
			parts = append(parts, l.T(autoKinds[i]))
		}
	}
	if len(parts) == 0 {
		return l.T("autoload.nothing")
	}
	text := strings.Join(parts, ", ")
	if r.Videos || r.Files {
		text += " " + autoUpTo(l, autoLimitOf(r))
	}
	return text
}

func (v *autoDownloadView) open(peer model.AutoPeer) {
	a := v.prefs.Global().AutoDownload
	r := *a.Rules()[peer]
	var on []string
	for i, set := range autoKindFlags(r) {
		if set {
			on = append(on, autoKinds[i])
		}
	}
	limits := slices.Clone(autoLimits)
	if limit := autoLimitOf(r); !slices.Contains(limits, limit) {
		limits = append(limits, limit)
		slices.Sort(limits)
	}
	v.peer = peer
	v.scroll = layout.List{Axis: layout.Vertical}
	v.kinds = checkbox.NewCheckboxes(autoKinds, on, func([]string) {})
	v.limit = slider.StandardSlider(limits, autoLimitOf(r), func(int) {})
	v.dialog.Open()
}

// chosen is the rule the dialog is set to.
func (v *autoDownloadView) chosen() preferences.AutoDownloadRule {
	on := v.kinds.GetValues()
	has := func(i int) bool { return slices.Contains(on, autoKinds[i]) }
	r := preferences.AutoDownloadRule{NoPhotos: !has(0), NoGIFs: !has(1), Videos: has(2), Files: has(3), LimitMB: v.limit.GetValue()}
	if r.LimitMB == preferences.AutoLimitDefault {
		r.LimitMB = 0
	}
	return r
}

// update handles the rows and the dialog; it reports whether the dialog is
// over the page.
func (v *autoDownloadView) update(gtx layout.Context) bool {
	if v.prefs == nil {
		return false
	}
	if !v.dialog.Shown() {
		for i := range v.rows {
			if v.rows[i].Clicked(gtx) {
				v.open(model.AutoPeer(i))
			}
		}
		return v.dialog.Shown()
	}
	v.dialog.Update(gtx, false)
	if v.dialog.closing {
		return true
	}
	if e, ok := gtx.Event(key.Filter{Name: key.NameEscape}); ok && e.(key.Event).State == key.Press || v.cancel.Clicked(gtx) {
		v.dialog.Close()
		return true
	}
	if v.save.Clicked(gtx) {
		a := v.prefs.Global().AutoDownload
		*a.Rules()[v.peer] = v.chosen()
		if err := v.prefs.SetAutoDownload(a); err != nil {
			v.dialog.Toast(err.Error())
			return true
		}
		v.dialog.Close()
	}
	return true
}

func (v *autoDownloadView) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if v.prefs == nil {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	a := v.prefs.Global().AutoDownload
	text := func(s string, style token.Typestyle, col token.MatColor) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return label(gtx, s, style, col, 0) })
		})
	}
	children := []layout.FlexChild{vspace(8), text(l.T("autoload.title"), token.TypestyleTitleMedium, sc.Surface.OnColor), vspace(4)}
	for i, rule := range a.Rules() {
		icon := [model.AutoPeers]wdk.IconWidget{iconPersonal, iconGroups, iconKindChannel}[i]
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.rows[i].Layout(gtx, icon, l.T(autoPeerKeys[i]), autoText(l, *rule))
		}))
	}
	children = append(children, vspace(4), text(l.T("autoload.note"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor), vspace(8))
	return card(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}, 6)
}

func (v *autoDownloadView) overlay(gtx layout.Context, l localization.Catalog) {
	if v.prefs == nil || !v.dialog.Shown() {
		return
	}
	labels := map[string]string{}
	for _, kind := range autoKinds {
		labels[kind] = l.T(kind)
	}
	v.dialog.confirms(&v.save.click)
	v.dialog.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return v.dialog.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return keynav.PlainList(gtx, &v.scroll, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				sc := scheme(gtx)
				v.kinds.Update(gtx)
				return storageDialog(gtx, l.T(autoPeerKeys[v.peer]), []string{l.T("autoload.pick")}, "",
					vspace(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.kinds.Layout(gtx, labels) }),
					vspace(12),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("autoload.limit")+": "+autoUpTo(l, v.limit.GetValue()), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
					}),
					vspace(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.limit.Layout(gtx) }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						cache := limitBytes(v.prefs.Global().MediaRules.MaxGB)
						if cache == 0 || int64(v.limit.GetValue())<<20 <= cache/2 {
							return layout.Dimensions{}
						}
						return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							text := l.Format("autoload.over_cache", map[string]string{"size": usageSize(l, cache)})
							return label(gtx, text, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
						})
					}),
					vspace(16),
					storageButtons(
						func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.cancel, l.T("account.cancel")) },
						func(gtx layout.Context) layout.Dimensions { return tonalButton(gtx, &v.save, l.T("page.save"), 0) },
					))
			})
		}, defaultCardPadding)
	})
}
