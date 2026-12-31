// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"gio-mw/token"
	"gio-mw/widget/toggle"
	"gioui.org/layout"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func manageField(text string, limit int) *textField {
	f := newTextField(0, "")
	f.editor.MaxLen = limit
	f.editor.SetText(text)
	return f
}

func (m *managePage) dirty() bool {
	return m.ready && m.original.NextEdit(m.draft) != model.ChannelClean
}

// takeFields brings what is typed into the draft. A field nobody changed is no
// edit, whatever it makes of the text.
func (m *managePage) takeFields() {
	if !m.draft.CanEditInfo() {
		return
	}
	m.draft.Title, m.draft.About = m.original.Title, m.original.About
	if text := m.title.Text(); text != m.titleRead {
		m.draft.Title = text
	}
	if text := m.about.Text(); text != m.aboutRead {
		m.draft.About = text
	}
}

func (m *managePage) valid() bool { return m.dirty() && strings.TrimSpace(m.draft.Title) != "" }
func (m *managePage) edit(gtx layout.Context, l localization.Catalog) {
	if !m.ready {
		return
	}
	if t := m.top().toggles["forum"]; t != nil {
		t.Update(gtx)
	}
	if m.draft.CanEditInfo() {
		m.title.Submitted(gtx)
		m.about.Submitted(gtx)
		m.takeFields()
	}
	if m.revision != m.store.ManageRevision(m.id) {
		if s, ok := m.store.(model.GroupMigration); ok && m.original.Kind == model.BasicGroup {
			if to := s.MigratedGroup(m.id); to != 0 {
				m.adoptGroup(to, nil)
				return
			}
		}
		if !m.dirty() {
			m.read()
		}
	}
}

func (m *managePage) save() {
	if m.busy() || !m.dirty() {
		return
	}
	if m.awaitingGroup {
		m.top().reload()
		return
	}
	for len(m.stack) > 1 {
		m.back()
	}
	if !m.valid() {
		// The field without a title is marked, and is now in sight.
		m.top().scroll.list.Position = layout.Position{}
		return
	}
	m.saving = true
	m.sendNext()
}

func (m *managePage) sendNext() {
	b := m.draft
	k := m.original.NextEdit(b)
	if k == model.ChannelMigrate {
		m.saving = false
		m.upgrade(func() { m.saving = true; m.sendNext() })
		return
	}
	if k == model.ChannelLink && (b.Discussion.Basic || b.Discussion.Hidden) {
		manageJob(m, func(ctx context.Context) (model.DiscussionGroup, error) {
			return m.store.(model.ChannelDiscussions).PrepareDiscussion(ctx, m.id, b.Discussion)
		}, func(g model.DiscussionGroup, err error, l localization.Catalog) {
			if err != nil {
				m.saving = false
				m.toast(err, l)
				return
			}
			m.draft.Discussion = g
			m.sendNext()
		})
		return
	}
	b.Toggle = m.original.NameToggle(b)
	if k == model.ChannelClean {
		m.saving = false
		p := m.info
		p.chat.Title = b.Title
		if b.Group() {
			p.chat.Forum = b.Forum
		}
		p.stopManagement()
		p.loadProfile()
		return
	}
	manageJob(m, func(ctx context.Context) (struct{}, error) { return struct{}{}, m.store.SaveChannel(ctx, m.id, k, b) }, func(_ struct{}, err error, l localization.Catalog) {
		if err != nil {
			m.saving = false
			if k == model.ChannelUsername && nameProblem(err) != "" {
				m.openType(err)
				return
			}
			m.toast(err, l)
			return
		}
		m.original.Accept(k, b)
		switch k {
		case model.ChannelTitle:
			m.titleRead = m.title.Text()
		case model.ChannelAbout:
			m.aboutRead = m.about.Text()
		}
		m.sendNext()
	})
}

func (m *managePage) toast(err error, l localization.Catalog) {
	if level, ok := err.(model.ChannelLevelRequired); ok {
		m.info.modal.Toast(levelText(l, int(level)))
		return
	}
	m.info.modal.Toast(m.errorText(err, l))
}

func (m *managePage) errorText(err error, l localization.Catalog) string {
	if m.info.chat.Kind == model.KindGroup {
		var key string
		switch {
		case errors.Is(err, model.ErrChatInaccessible), tgerr.Is(err, "CHAT_ADMIN_REQUIRED", "CHAT_WRITE_FORBIDDEN", "RIGHT_FORBIDDEN", "CHANNEL_PRIVATE", "BROADCAST_ID_INVALID", "CHANNEL_INVALID", "CHAT_ID_INVALID", "MEGAGROUP_ID_INVALID"):
			key = "denied"
		case tgerr.Is(err, "USER_PRIVACY_RESTRICTED", "USER_NOT_MUTUAL_CONTACT"):
			key = "privacy"
		case tgerr.Is(err, "USER_ADMIN_INVALID", "CHAT_ADMIN_INVITE_REQUIRED", "FRESH_CHANGE_ADMINS_FORBIDDEN"):
			key = "cantEdit"
		case tgerr.Is(err, "USER_ALREADY_PARTICIPANT"):
			key = "alreadyMember"
		case tgerr.Is(err, "USER_NOT_PARTICIPANT"):
			key = "notMember"
		case tgerr.Is(err, "USER_CHANNELS_TOO_MUCH"):
			key = "tooManyChats"
		case tgerr.Is(err, "USER_KICKED", "USER_BANNED_IN_CHANNEL"):
			key = "blockedInvite"
		case errors.Is(err, model.ErrGroupTooSmall), tgerr.Is(err, "PARTICIPANTS_TOO_FEW", "CHAT_TOO_SMALL"):
			key = "tooSmall"
		case tgerr.Is(err, "CHAT_DISCUSSION_UNALLOWED"):
			key = "forumLinked"
		case tgerr.Is(err, "FORUM_ENABLED", "CHAT_LINK_EXISTS", "LINK_NOT_MODIFIED", "MEGAGROUP_PREHISTORY_HIDDEN", "CHAT_PUBLIC_REQUIRED"):
			key = "settingsChanged"
		case tgerr.Is(err, "USERS_TOO_MUCH"):
			key = "full"
		case tgerr.Is(err, "ADMINS_TOO_MUCH"):
			key = "tooManyAdmins"
		case tgerr.Is(err, "BOTS_TOO_MUCH"):
			key = "tooManyBots"
		case tgerr.Is(err, "BOT_GROUPS_BLOCKED", "BOT_CHANNELS_NA"):
			key = "bot"
		case tgerr.Is(err, "INVITE_REQUEST_MISSING", "HIDE_REQUESTER_MISSING"):
			key = "requestGone"
		case tgerr.Is(err, "INVITE_HASH_EXPIRED", "INVITE_HASH_INVALID"):
			key = "invalidLink"
		}
		if key != "" {
			return m.text(l, key)
		}
	}
	return linksErrorText(err, l)
}

func levelText(l localization.Catalog, n int) string {
	return l.Format("manage.level", map[string]string{"level": strconv.Itoa(n)})
}

func (m *managePage) fields(l localization.Catalog) layout.Widget {
	v := m.top()
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return v.heights[0].Card(gtx, func(gtx layout.Context) layout.Dimensions {
				return manageColumn(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.title.Layout(gtx, m.text(l, "name"), strings.TrimSpace(m.title.Text()) == "")
				}, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return m.about.Layout(gtx, l.T("info.description"), false) })
				}, func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, fmt.Sprintf("%d/255", utf8.RuneCountInString(m.about.Text())), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 1)
					})
				})
			}, defaultCardPadding)
		})
	}
}

func manageHint(text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: 14, Right: 14, Top: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 0)
		})
	}
}

func (v *manageSection) toggle(key, title string, on bool, set func(bool)) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		t := v.toggles[key]
		if t == nil {
			t = toggle.NewToggle([]string{key}, nil, func(values []string) {
				if set != nil {
					set(len(values) > 0)
				}
			})
			v.toggles[key] = t
		}
		if (len(t.GetValues()) > 0) != on {
			if on {
				t.SetValues([]string{key})
			} else {
				t.SetValues(nil)
			}
		}
		if set == nil {
			t.Disable()
		} else {
			t.Enable()
		}
		return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return t.Layout(gtx, map[string]string{key: title}) })
	}
}

func (m *managePage) options(l localization.Catalog) []layout.Widget {
	v, b := m.top(), &m.draft
	var rows []layout.Widget
	if !b.AutoTranslation && b.Level < b.Limits.Translation {
		why := levelText(l, b.Limits.Translation)
		rows = append(rows, v.row("level", iconPrivacy, l.T("manage.translate"), why, func() { m.locked(l, needTranslation, b.Limits.Translation) }))
	} else {
		rows = append(rows, v.toggle("translate", l.T("manage.translate"), b.AutoTranslation, func(on bool) { b.AutoTranslation = on }))
	}
	rows = append(rows, v.toggle("sign", l.T("manage.sign"), b.Signatures, func(on bool) {
		// Turned off and on again, it is as it was.
		b.Signatures, b.SignatureProfiles = on, on && m.original.SignatureProfiles
	}))
	if b.Signatures {
		rows = append(rows, v.toggle("profiles", l.T("manage.authors"), b.SignatureProfiles, func(on bool) { b.SignatureProfiles = on }), manageHint(l.T("manage.authorsHint")))
	}
	return rows
}

func (m *managePage) ask(text, action string, accept func()) {
	m.prompt, m.positive, m.accept, m.decline = text, action, accept, nil
	m.question.Open()
}

func (m *managePage) leave(exit func()) {
	if !m.dirty() {
		exit()
		return
	}
	m.ask("", "", m.save)
	m.decline = exit
}

func (m *managePage) dialog(gtx layout.Context, l localization.Catalog) {
	question, positive, negative := m.prompt, m.positive, l.T("page.cancel")
	unsaved := question == ""
	if !unsaved && m.decline != nil {
		negative = l.T("sessions.no")
	}
	if unsaved {
		question, positive, negative = m.text(l, "unsaved"), l.T("page.save"), l.T("folders.no_save")
	}
	if m.question.closing {
		gtx = gtx.Disabled()
	}
	if m.no.Clicked(gtx) {
		m.question.Hide()
		if m.decline != nil {
			m.decline()
		}
		return
	}
	if m.yes.Clicked(gtx) {
		m.question.Hide()
		m.accept()
		return
	}
	if unsaved && m.stay.Clicked(gtx) {
		m.question.Close()
	}
	m.question.confirms(&m.yes.click)
	m.question.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		return m.question.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return manageColumn(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, question, token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return folderDialogActions(gtx, &m.no, negative, &m.yes, positive)
				})
			}, func(gtx layout.Context) layout.Dimensions {
				if !unsaved {
					return layout.Dimensions{}
				}
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &m.stay, l.T("folders.keep_editing"))
				})
			})
		}, defaultCardPadding)
	})
}
