// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

// AskLink opens a link that something outside the chat asked for, as a page of
// a site. Any goroutine may call it.
func (a *App) AskLink(link string) {
	a.later(func() {
		if a.session != nil && a.chat != nil {
			a.inChat = true
			a.openLink(link)
			a.setFocus()
		}
	})
}

// openLink opens a link of a message as the client with windows does: one of
// Telegram's leads to a chat here, a site the user trusts opens in the browser
// of the Mini Apps, and about any other the user is asked, who sees where it
// leads.
func (a *App) openLink(raw string) {
	if to, ok := model.ParseTelegramLink(raw); ok && a.openTelegramLink(to) {
		return
	}
	target, ok := model.WebAddress(raw)
	if u, err := url.Parse(raw); err == nil && u.Scheme == "mailto" && u.Opaque != "" {
		target, ok = u.String(), true
	}
	if !ok {
		a.tell(a.catalog().T("cli.link_none"))
		return
	}
	if a.siteBrowser() && miniapps.TrustedSite(target, a.Preferences.Global().TrustedSites) {
		a.openSite(target)
		return
	}
	a.askOutside(target)
}

// siteBrowser reports whether sites open in the browser of the Mini Apps.
func (a *App) siteBrowser() bool {
	s := a.session
	return s != nil && s.OpenSite != nil && s.SiteBrowser != nil && s.SiteBrowser()
}

func (a *App) openSite(target string) {
	a.session.OpenSite(target)
	a.tell(a.catalog().T("cli.link_opening"))
}

// askOutside asks whether to open target in the user's browser, or in that of
// the Mini Apps, where its site then opens without asking.
func (a *App) askOutside(target string) {
	l, trust := a.catalog(), new(bool)
	d := &dialog{title: l.T("history.external"), text: []line{styled(terminal.CleanLine(target), link)}}
	host, https := miniapps.SiteHost(target)
	if https && a.siteBrowser() {
		d.rows = append(d.rows, choice{text: l.T("miniapp.open_in_browser"), on: trust})
	}
	d.at = len(d.rows)
	d.rows = append(d.rows,
		choice{text: l.T("history.link"), act: func() {
			if *trust && a.siteBrowser() {
				if err := a.Preferences.AddTrustedSite(host); err != nil {
					a.tell(settingrules.ErrorText(err))
				}
				a.openSite(target)
				return
			}
			a.openOutside(target)
		}},
		choice{text: l.T("history.cancel")})
	a.ask(d)
}

// openOutside opens target in the user's browser.
func (a *App) openOutside(target string) {
	if a.OpenURL == nil {
		a.tell(a.catalog().T("cli.link_no_display"))
		return
	}
	a.tell(a.catalog().T("cli.link_opening"))
	a.request("open a link", func(context.Context) error { return a.OpenURL(target) }, func(err error) {
		switch {
		case errors.Is(err, ErrNoDisplay):
			a.tell(a.catalog().T("cli.link_no_display"))
		case err != nil:
			a.tell(settingrules.ErrorText(err))
		}
	})
}

// openTelegramLink goes where one of Telegram's links leads, and reports false
// for one that leads nowhere in this client, which is left to a browser.
func (a *App) openTelegramLink(to model.TelegramLink) bool {
	if to.Kind == model.LinkStickers || to.Kind == model.LinkEmoji {
		_, ok := storeAs[model.StickerSetStore](a)
		if ok {
			a.openSet(model.StickerSetRef{Type: "short_name", ShortName: to.Name}, "")
		}
		return ok
	}
	source, ok := storeAs[model.TelegramLinkSource](a)
	if !ok || to.Boost {
		return false
	}
	var chat model.Chat
	var invite model.ChatInvite
	var find func(ctx context.Context) error
	switch to.Kind {
	case model.LinkUsername:
		find = func(ctx context.Context) (err error) { chat, err = source.ResolveUsername(ctx, to.Name); return err }
	case model.LinkPrivatePost:
		find = func(ctx context.Context) (err error) { chat, err = source.ChannelByID(ctx, to.Channel); return err }
	case model.LinkUser:
		find = func(ctx context.Context) (err error) { chat, err = source.UserByID(ctx, to.User); return err }
	case model.LinkInvite:
		find = func(ctx context.Context) (err error) { invite, err = source.CheckInvite(ctx, to.Hash); return err }
	default:
		return false
	}
	a.tell(a.catalog().T("history.loading"))
	session := a.session
	a.request("open a link of Telegram's", find, func(err error) {
		if a.session != session {
			return
		}
		a.toast = ""
		switch {
		case err != nil:
			a.tell(a.linkError(to, err))
		case to.Kind != model.LinkInvite:
			a.follow(chat, to.Post)
		case invite.Chat != nil:
			a.follow(*invite.Chat, 0)
		case invite.Paid:
			// It is paid for in the browser.
			a.askOutside("https://t.me/+" + to.Hash)
		default:
			a.askJoin(source, to, invite)
		}
	})
	return true
}

// follow opens a chat a link leads to, at its message when it names one.
func (a *App) follow(c model.Chat, post model.MessageID) {
	if post != 0 {
		a.openAt(c, post)
	} else {
		a.openChat(c)
	}
	a.setFocus()
}

// linkError is why a link of Telegram's leads nowhere.
func (a *App) linkError(to model.TelegramLink, err error) string {
	l := a.catalog()
	if !errors.Is(err, model.ErrLinkNotFound) {
		return settingrules.MembershipError(err, false, l)
	}
	switch to.Kind {
	case model.LinkUsername:
		return l.Format("links.username_not_found", map[string]string{"user": "@" + to.Name})
	case model.LinkPrivatePost:
		return l.T("links.post_invalid")
	}
	return l.T("links.invite_bad")
}

// askJoin asks whether to join the chat an invite is to.
func (a *App) askJoin(source model.TelegramLinkSource, to model.TelegramLink, invite model.ChatInvite) {
	l := a.catalog()
	action, kind := l.T("links.join_group"), model.KindGroup
	if invite.Channel {
		action, kind = l.T("links.join_channel"), model.KindChannel
	}
	if invite.Request {
		action = l.T("links.request")
	}
	session := a.session
	a.ask(&dialog{
		title: strings.TrimSpace(terminal.CleanLine(invite.Title)),
		text:  []line{styled(l.Count(membersKey(kind), invite.Members, nil), dim)},
		rows: []choice{{text: action, act: func() {
			var chat model.Chat
			a.request("join by a link", func(ctx context.Context) (err error) {
				chat, err = source.JoinInvite(ctx, to.Hash)
				return err
			}, func(err error) {
				switch {
				case a.session != session:
				case err != nil:
					a.tell(settingrules.MembershipError(err, invite.Channel, a.catalog()))
				default:
					a.follow(chat, 0)
				}
			})
		}}, {text: l.T("history.cancel")}},
	})
	a.setFocus()
}
