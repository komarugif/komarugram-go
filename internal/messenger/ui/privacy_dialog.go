// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"gio-mw/token"
	"gio-mw/widget/radio"
	"gio-mw/widget/scroll"
	"gio-mw/widget/toggle"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type privacyDialog struct {
	modal                                  modal
	key                                    model.PrivacyKey
	base, draft                            model.PrivacySettings
	remote                                 *model.PrivacySettings
	load                                   <-chan privacyResult[model.PrivacySettings]
	stopRead                               context.CancelFunc
	save                                   <-chan privacyResult[struct{}]
	loaded                                 bool
	audience, discovery                    *radio.Radios[model.PrivacyAudience]
	options                                []model.PrivacyAudience
	extra                                  *toggle.Toggle[string]
	stars                                  widget.Editor
	scroll                                 scroll.List
	retry, cancel, apply, allow, deny, p2p surface
	picker                                 *privacyPeerPicker
}

func (v *privacySettings) open(key model.PrivacyKey) *privacyDialog {
	d := &privacyDialog{key: key}
	d.scroll.List.Axis = layout.Vertical
	d.modal.Open()
	v.load(d)
	return d
}

func (v *privacySettings) load(d *privacyDialog) {
	if d.stopRead != nil {
		d.stopRead()
	}
	key := d.key
	d.load, d.stopRead = privacyRequest(v.invalidate, func(ctx context.Context) (model.PrivacySettings, error) {
		return v.source.ReadPrivacy(ctx, key)
	})
}

var giftOptions = []string{"gift_button", "gift_unlimited", "gift_limited", "gift_collectible", "gift_premium", "gift_channels"}

func (d *privacyDialog) init(settings model.PrivacySettings, caps model.PrivacyCapabilities) {
	d.base, d.draft, d.loaded = settings, settings, true
	if settings.Rule.Audience == model.PrivacyEveryone {
		// Telegram Desktop suggests these exceptions when narrowing the audience.
		switch d.key {
		case model.PrivacyInvites:
			d.draft.Rule.AllowPremium = true
		case model.PrivacyGifts:
			d.draft.Rule.AllowBots = true
		}
	}
	d.options = []model.PrivacyAudience{model.PrivacyEveryone, model.PrivacyContacts, model.PrivacyNobody}
	if d.key == model.PrivacyMessages {
		d.options = []model.PrivacyAudience{model.PrivacyEveryone, model.PrivacyRestricted}
		if caps.MaxMessageStars > 0 || settings.Rule.Audience == model.PrivacyPaid {
			d.options = append(d.options, model.PrivacyPaid)
		}
	}
	if settings.Rule.Audience == model.PrivacyCloseFriends {
		d.options = append(d.options, model.PrivacyCloseFriends)
	}
	d.audience = radio.NewRadios(d.options, settings.Rule.Audience, func(a model.PrivacyAudience) {
		d.draft.Rule.Audience = a
	})
	switch d.key {
	case model.PrivacyPhone:
		d.discovery = radio.NewRadios([]model.PrivacyAudience{model.PrivacyEveryone, model.PrivacyContacts},
			settings.Discovery, func(a model.PrivacyAudience) { d.draft.Discovery = a })
	case model.PrivacyLastSeen:
		var selected []string
		if settings.HideReadTime {
			selected = []string{"hide_read"}
		}
		d.extra = toggle.NewToggle([]string{"hide_read"}, selected, func(values []string) {
			d.draft.HideReadTime = len(values) != 0
		})
	case model.PrivacyGifts:
		g := settings.Gifts
		active := [...]bool{g.ShowButton, !g.BlockUnlimited, !g.BlockLimited, !g.BlockCollectible, !g.BlockPremium, !g.BlockChannels}
		var selected []string
		for i, key := range giftOptions {
			if active[i] {
				selected = append(selected, key)
			}
		}
		d.extra = toggle.NewToggle(giftOptions, selected, func(values []string) {
			d.draft.Gifts = model.PrivacyGiftsSettings{
				ShowButton: slices.Contains(values, "gift_button"), BlockUnlimited: !slices.Contains(values, "gift_unlimited"),
				BlockLimited: !slices.Contains(values, "gift_limited"), BlockCollectible: !slices.Contains(values, "gift_collectible"),
				BlockPremium: !slices.Contains(values, "gift_premium"), BlockChannels: !slices.Contains(values, "gift_channels"),
			}
		})
	case model.PrivacyMessages:
		d.stars.SingleLine = true
		d.stars.Filter = "0123456789"
		d.stars.InputHint = key.HintNumeric
		d.stars.MaxLen = 10
		price := settings.Stars
		if price < 1 {
			price = max(1, min(10, caps.MaxMessageStars))
		}
		fillField(&d.stars, strconv.FormatInt(price, 10))
	}
}

func (v *privacySettings) overlay(gtx layout.Context, l localization.Catalog) {
	if v.blocked != nil {
		v.blocked.overlay(gtx, v, l)
	}
	if v.dialog == nil {
		return
	}
	caps := v.source.PrivacyCapabilities()
	if v.p2p != nil {
		v.p2p.update(gtx, v, l, caps)
	}
	v.dialog.update(gtx, v, l, caps)
	v.dialog.layout(gtx, v, l, caps, v.p2p != nil)
	if v.p2p != nil && !v.p2p.layout(gtx, v, l, caps, false) {
		v.p2p.stopRead()
		v.p2p = nil
		v.dialog.modal.focus = true
	}
	if !v.dialog.modal.Shown() {
		v.dialog.stopRead()
		v.dialog = nil
	}
}

func (d *privacyDialog) update(gtx layout.Context, v *privacySettings, l localization.Catalog, caps model.PrivacyCapabilities) {
	select {
	case result := <-d.load:
		d.load = nil
		if result.err != nil {
			if !d.loaded {
				d.modal.Toast(l.T("privacy.rules.load_failed"))
			}
		} else {
			v.setSummaryFromDialog(d.key, result.value.Rule)
			d.remote = &result.value
		}
	default:
	}
	select {
	case result := <-d.save:
		d.save = nil
		if result.err != nil {
			key := "privacy.rules.save_failed"
			if errors.Is(result.err, model.ErrPrivacyRequiresPremium) {
				key = "privacy.rules.premium_required"
			}
			d.modal.Toast(l.T(key))
		} else {
			v.setSummaryFromDialog(d.key, d.draft.Rule)
			d.modal.Close()
		}
		if v.sync != nil {
			v.requestSummary(d.key)
		}
	default:
	}
	if d.modal.closing || d.save != nil || d.picker != nil || d == v.dialog && v.p2p != nil {
		return
	}
	if d.cancel.Clicked(gtx) {
		d.modal.Close()
		return
	}
	// Here, past the returns above: the radios made of the answer refuse to be
	// drawn before their Update, below. An answer that comes while the dialog
	// takes no input waits, or goes with it as it closes.
	if d.remote != nil && !d.hasEdits() {
		d.init(*d.remote, caps)
		d.remote = nil
	}
	if !d.loaded {
		if d.load == nil && d.retry.Clicked(gtx) {
			v.load(d)
		}
		return
	}
	d.audience.Update(gtx)
	if d.discovery != nil && d.draft.Rule.Audience == model.PrivacyNobody {
		d.discovery.Update(gtx)
	}
	if d.showAllow() && d.allow.Clicked(gtx) {
		d.openPicker(v, true)
	} else if d.showDeny() && d.deny.Clicked(gtx) {
		d.openPicker(v, false)
	} else if d.key == model.PrivacyCalls && d.p2p.Clicked(gtx) {
		v.p2p = v.open(model.PrivacyP2P)
	} else if d.apply.Clicked(gtx) {
		if d.draft.Rule.Audience == model.PrivacyPaid {
			maxStars := max(caps.MaxMessageStars, d.base.Stars)
			price, err := strconv.ParseInt(d.stars.Text(), 10, 64)
			if err != nil || price < 1 || price > maxStars {
				d.modal.Toast(l.Format("privacy.rules.price_invalid", map[string]string{"max": strconv.FormatInt(maxStars, 10)}))
				return
			}
			d.draft.Stars = price
		}
		if d.key == model.PrivacyMessages && d.draft.Rule.Audience != model.PrivacyPaid {
			d.draft.Stars = 0
		}
		key, before, after := d.key, d.base, d.persistedDraft()
		d.save, _ = privacyRequest(v.invalidate, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, v.source.SavePrivacy(ctx, key, before, after)
		})
		d.draft = after
	}
}

func (d *privacyDialog) hasEdits() bool {
	if !d.loaded {
		return false
	}
	draft := d.persistedDraft()
	return !draft.Rule.Equal(d.base.Rule) || draft.Discovery != d.base.Discovery ||
		draft.HideReadTime != d.base.HideReadTime || draft.Gifts != d.base.Gifts ||
		d.base.Rule.Audience == model.PrivacyPaid && d.stars.Text() != strconv.FormatInt(d.base.Stars, 10)
}

func (d *privacyDialog) persistedDraft() model.PrivacySettings {
	out := d.draft
	if !d.showAllow() {
		out.Rule.Allow, out.Rule.AllowPremium, out.Rule.AllowBots = nil, false, false
		if out.Rule.Audience == d.base.Rule.Audience {
			out.Rule.Allow, out.Rule.AllowPremium, out.Rule.AllowBots = d.base.Rule.Allow, d.base.Rule.AllowPremium, d.base.Rule.AllowBots
		}
	}
	if !d.showDeny() {
		out.Rule.Deny, out.Rule.DenyBots, out.Rule.DenyContacts = nil, false, false
		if out.Rule.Audience == d.base.Rule.Audience {
			out.Rule.Deny, out.Rule.DenyBots, out.Rule.DenyContacts = d.base.Rule.Deny, d.base.Rule.DenyBots, d.base.Rule.DenyContacts
		}
	}
	if d.key == model.PrivacyLastSeen && out.Rule.Audience == model.PrivacyEveryone && len(out.Rule.Deny) == 0 {
		out.HideReadTime = d.base.HideReadTime
	}
	return out
}

func (d *privacyDialog) showAllow() bool {
	mode := d.draft.Rule.Audience
	return mode == model.PrivacyContacts || mode == model.PrivacyNobody ||
		mode == model.PrivacyCloseFriends || mode == model.PrivacyPaid
}

func (d *privacyDialog) showDeny() bool {
	mode := d.draft.Rule.Audience
	return mode == model.PrivacyEveryone && d.key != model.PrivacyMessages ||
		mode == model.PrivacyContacts || mode == model.PrivacyCloseFriends
}

func (d *privacyDialog) layout(gtx layout.Context, v *privacySettings, l localization.Catalog, caps model.PrivacyCapabilities, child bool) bool {
	locked := child || d.picker != nil || d.save != nil
	d.modal.confirms(&d.apply.click)
	shown := d.modal.Layout(gtx, locked, func(gtx layout.Context) layout.Dimensions {
		if locked {
			gtx = gtx.Disabled()
		}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(460))
		gtx.Constraints.Max.Y = max(0, min(gtx.Constraints.Max.Y-gtx.Dp(32), gtx.Dp(590)))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{privacyHeading(privacyTitle(l, d.key)), vspace(12)}
			if d.loaded {
				body := d.body(l, caps)
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					// Reserve space for the actions while letting short lists fit their content.
					gtx.Constraints.Min.Y = 0
					return d.scroll.Layout(gtx, len(body), func(gtx layout.Context, i int) layout.Dimensions {
						return body[i](gtx)
					})
				}))
			} else if d.load != nil || d.remote != nil {
				children = append(children, privacyNote(l.T("composer.loading")))
			} else {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &d.retry, l.T("connection.retry"))
				}))
			}
			children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !d.loaded {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &d.cancel, l.T("account.cancel"))
					})
				}
				return folderDialogActions(gtx, &d.cancel, l.T("account.cancel"), &d.apply, l.T("composer.save"))
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
	if d.picker != nil && !d.layoutPicker(gtx, v, l) {
		d.picker.stop()
		d.picker = nil
		d.modal.focus = true
	}
	return shown
}

func (d *privacyDialog) body(l localization.Catalog, caps model.PrivacyCapabilities) []layout.Widget {
	r := d.draft.Rule
	labels := make(map[model.PrivacyAudience]string, len(d.options))
	locked := false
	for _, option := range d.options {
		text := privacyAudienceLabel(l, option)
		unavailable := option != d.base.Rule.Audience && (d.key == model.PrivacyVoice && !caps.Premium && option != model.PrivacyEveryone ||
			option == model.PrivacyRestricted && !caps.Premium && !caps.RestrictMessagesWithoutPremium ||
			option == model.PrivacyPaid && !caps.Premium)
		d.audience.EnableOption(option)
		if unavailable {
			locked = true
			d.audience.DisableOption(option)
			text = l.Format("privacy.rules.premium_option", map[string]string{"option": text})
		}
		labels[option] = text
	}
	body := []layout.Widget{
		privacyDescription(l.T("privacy.rules.question." + string(d.key))),
		func(gtx layout.Context) layout.Dimensions {
			return d.audience.Layout(gtx, radio.LeadingKind, labels)
		},
	}
	if locked {
		body = append(body, privacyDescription(l.T("privacy.rules.premium_required")))
	}
	if d.key == model.PrivacyMessages {
		body = append(body, privacyDescription(l.T("privacy.rules.messages_body")))
	}
	if d.key == model.PrivacyPhone && r.Audience == model.PrivacyContacts {
		body = append(body, privacyDescription(l.T("privacy.rules.phone_contacts_body")))
	}
	if d.key == model.PrivacyPhone && r.Audience == model.PrivacyNobody {
		body = append(body,
			privacyDescription(l.T("privacy.rules.question.discovery")),
			func(gtx layout.Context) layout.Dimensions {
				return d.discovery.Layout(gtx, radio.LeadingKind, map[model.PrivacyAudience]string{
					model.PrivacyEveryone: privacyAudienceLabel(l, model.PrivacyEveryone),
					model.PrivacyContacts: privacyAudienceLabel(l, model.PrivacyContacts),
				})
			})
	}
	if r.Audience == model.PrivacyPaid {
		body = append(body, privacyDescription(l.T("privacy.rules.paid_body")),
			privacyDescription(l.T("privacy.rules.price")), func(gtx layout.Context) layout.Dimensions {
				return flatEditor(gtx, &d.stars, l.T("privacy.rules.price"))
			})
	}
	if (d.key != model.PrivacyVoice || caps.Premium) && (d.showAllow() || d.showDeny()) {
		body = append(body, privacyDescription(l.T("privacy.rules.exceptions")))
		if d.showAllow() {
			body = append(body, func(gtx layout.Context) layout.Dimensions {
				count := len(r.Allow)
				if r.AllowPremium {
					count++
				}
				if r.AllowBots {
					count++
				}
				return privacyRow(gtx, &d.allow, privacyExceptionTitle(l, d, true), privacyExceptionCount(l, count))
			})
		}
		if d.showDeny() {
			body = append(body, func(gtx layout.Context) layout.Dimensions {
				count := len(r.Deny)
				if r.DenyBots {
					count++
				}
				return privacyRow(gtx, &d.deny, privacyExceptionTitle(l, d, false), privacyExceptionCount(l, count))
			})
		}
		body = append(body, privacyDescription(l.T("privacy.rules.exceptions_body")))
	}
	if d.key == model.PrivacyCalls {
		body = append(body, func(gtx layout.Context) layout.Dimensions {
			return privacyRow(gtx, &d.p2p, privacyTitle(l, model.PrivacyP2P), "›")
		})
	}
	if d.key == model.PrivacyP2P {
		body = append(body, privacyDescription(l.T("privacy.rules.p2p_body")))
	}
	if d.key == model.PrivacyLastSeen && (r.Audience != model.PrivacyEveryone || len(r.Deny) != 0) {
		body = append(body, func(gtx layout.Context) layout.Dimensions {
			return d.extra.Layout(gtx, map[string]string{"hide_read": l.T("privacy.rules.hide_read")})
		}, privacyDescription(l.T("privacy.rules.hide_read_body")))
		if !caps.Premium {
			body = append(body, privacyDescription(l.T("privacy.rules.last_seen_reciprocity")))
		}
	}
	if d.key == model.PrivacyForwards {
		body = append(body, privacyDescription(l.T("privacy.rules.forwards_body")))
	}
	if d.key == model.PrivacyGifts {
		body = append(body, privacyDescription(l.T("privacy.rules.gift_types")), func(gtx layout.Context) layout.Dimensions {
			labels := make(map[string]string, len(giftOptions))
			for _, key := range giftOptions {
				labels[key] = l.T("privacy.rules." + key)
				if caps.Premium {
					d.extra.EnableOption(key)
				} else {
					d.extra.DisableOption(key)
				}
			}
			return d.extra.Layout(gtx, labels)
		})
		if !caps.Premium {
			body = append(body, privacyDescription(l.T("privacy.rules.gifts_premium")))
		}
	}
	return body
}

func privacyDescription(text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
		})
	}
}

func privacyExceptionCount(l localization.Catalog, count int) string {
	if count == 0 {
		return l.T("privacy.rules.add_exceptions")
	}
	return strconv.Itoa(count)
}

func privacyExceptionTitle(l localization.Catalog, d *privacyDialog, allow bool) string {
	switch d.key {
	case model.PrivacyMessages:
		return l.T("privacy.rules.free")
	case model.PrivacyLastSeen, model.PrivacyPhoto, model.PrivacyBio, model.PrivacyMusic, model.PrivacyBirthday:
		if allow {
			return l.T("privacy.rules.always_share")
		}
		return l.T("privacy.rules.never_share")
	default:
		if allow {
			return l.T("privacy.rules.allow")
		}
		return l.T("privacy.rules.deny")
	}
}
