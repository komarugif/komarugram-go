// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

var secretTimers = [...]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 30, 60, 3600, 86400, 604800}

func secretDuration(l localization.Catalog, seconds int) string {
	switch seconds {
	case 0:
		return l.T("secret_chat.off")
	case 1:
		return l.T("secret_chat.t1")
	case 60:
		return l.T("secret_chat.minute")
	case 3600:
		return l.T("secret_chat.hour")
	case 86400:
		return l.T("secret_chat.day")
	case 604800:
		return l.T("secret_chat.week")
	}
	return l.Count("duration.seconds", seconds, nil)
}

func secretTitle(l localization.Catalog, c model.Chat) string {
	if c.Title != "" {
		return c.Title
	}
	if c.SecretPeer != 0 {
		return l.Format("secret_chat.user", map[string]string{"id": strconv.FormatInt(c.SecretPeer, 10)})
	}
	return l.T("secret_chat.title")
}

func secretStatus(l localization.Catalog, c secretchat.Chat) string {
	if c.Unsupported {
		return l.T("secret_chat.unsupported")
	}
	if c.State == secretchat.Established && !c.Ready {
		return l.T("secret_chat.negotiating")
	}
	if c.State == "" {
		return l.T("secret_chat.title")
	}
	return l.T("secret_chat." + string(c.State))
}

func secretAccent(gtx layout.Context) token.MatColor {
	if token.IsDarkColorSet(scheme(gtx).Surface) {
		return token.NewMatColorFromHexRGB(0x71DB9A)
	}
	return token.NewMatColorFromHexRGB(0x187748)
}

func (p *secretPage) layoutRow(gtx layout.Context, l localization.Catalog, narrow bool, list *chatList, d *secretDialog) layout.Dimensions {
	c := d.Chat
	c.Title = secretTitle(l, c)
	c.Last = model.Preview{Text: secretStatus(l, d.state)}
	return list.layoutRowWith(gtx, &d.row, &d.line, c, p.screen != "" && c.ID == p.chat.ID, narrow, gtx.Now, l)
}

func (p *secretPage) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p.expire(gtx)
	sc := scheme(gtx)
	fillRect(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max)
	page := func(gtx layout.Context) layout.Dimensions { return p.layoutScreen(gtx, l) }
	if p.screen == "setup" {
		// The form has fields and an Enter of its own.
		return page(gtx)
	}
	// The page has the keyboard as a dialog does: Enter does what it asks,
	// the arrows and Tab go over what is on it.
	event.Op(gtx.Ops, p)
	for {
		if _, ok := gtx.Event(key.FocusFilter{Target: p}); !ok {
			break
		}
	}
	if gtx.Focused(nil) {
		gtx.Execute(key.FocusCmd{Tag: p})
	}
	return keynav.Dialog{Holder: p, Main: []*widget.Clickable{&p.confirm.click}}.Layout(gtx, page)
}

func (p *secretPage) layoutScreen(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(840), gtx.Constraints.Max.X)
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.header(gtx, l) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.screen == "setup" {
					return layout.Dimensions{}
				}
				text := p.problem
				if !p.online {
					text = "offline"
				}
				if text == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 16, Right: 16, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("secret_chat."+text), token.TypestyleBodyMedium, sc.Error.Color, 0)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !p.online || p.chat.ID == 0 || text != "failed" {
								return layout.Dimensions{}
							}
							return textButton(gtx, &p.again, l.T("composer.retry"))
						}))
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				switch p.screen {
				case "key":
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = min(gtx.Dp(410), gtx.Constraints.Max.X)
						return card(gtx, func(gtx layout.Context) layout.Dimensions { return layoutSecretVerification(gtx, l, p.state, false) }, 4)
					})
				case "setup":
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = min(gtx.Dp(460), gtx.Constraints.Max.X)
						gtx.Constraints.Max.Y = min(gtx.Dp(550), gtx.Constraints.Max.Y)
						return card(gtx, func(gtx layout.Context) layout.Dimensions {
							return p.setup.secretSetupLayout(gtx, l, func(gtx layout.Context) layout.Dimensions {
								return textButton(gtx, &p.cancelButton, l.T("account.cancel"))
							})
						}, 18)
					})
				case "timer":
					return p.settings(gtx, l)
				}
				return p.prompt(gtx, l)
			}))
	})
}

func (p *secretPage) header(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, &p.back, iconBack, l.T("page.back"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				px := gtx.Dp(21)
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconPrivacy(gtx, sc.Primary.Color) })
			}), layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				status := secretStatus(l, p.state)
				if p.state.Ready {
					status = l.T("secret_chat.title")
				}
				if p.screen == "timer" {
					status = l.T("secret_chat." + p.screen)
				}
				if p.results != nil {
					status = l.T("secret_chat.working")
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, secretTitle(l, p.chat), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, status, token.TypestyleBodySmall, sc.Primary.Color, 1)
					}))
			}))
	})
}

func (p *secretPage) prompt(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	title, body, action := p.screen, "notice", p.screen
	chats := p.existingChats()
	padding := unit.Dp(22)
	var buttonGap unit.Dp
	if p.screen == "start" {
		buttonGap = 12
	}
	if len(chats) > 0 {
		title, action = "choose", "start_new"
		if gtx.Constraints.Max.X < gtx.Dp(400) {
			padding = 12
		}
	}
	decline := false
	if p.screen == "chat" {
		title, body = string(p.state.State), "device"
		switch p.state.State {
		case secretchat.Invited:
			body, action, decline = "notice", "accept", true
		case secretchat.Closed:
			action = "remove"
			if p.allClosed() {
				action = "retire"
			} else if p.chat.ID == 0 {
				action = ""
			}
		case secretchat.Requesting, secretchat.Accepting, secretchat.Closing:
			action, decline = "retry", p.state.State != secretchat.Closing
		case secretchat.Waiting:
			action = "discard"
		default:
			title, action = "negotiating", "discard"
			if p.state.Unsupported {
				title = "unsupported"
			}
		}
	} else if p.screen == "discard" && p.state.State == secretchat.Invited {
		title, body, action = "invited", "decline_hint", "decline"
	} else if p.screen != "start" {
		body = p.screen + "_hint"
	}
	sc := scheme(gtx)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(430), gtx.Constraints.Max.X)
		return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return card(gtx, func(gtx layout.Context) layout.Dimensions {
				if p.results != nil || !p.online && len(chats) == 0 && action != "remove" {
					gtx = gtx.Disabled()
				}
				description := func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, l.T("secret_chat."+body), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}
				middle := layout.Rigid(description)
				if len(chats) > 0 {
					// Keep the new chat button in reach even with a long list.
					middle = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = 0
						return keynav.PlainList(gtx, &p.options, len(chats)+1, func(gtx layout.Context, i int) layout.Dimensions {
							if i == len(chats) {
								return layout.Inset{Top: 12}.Layout(gtx, description)
							}
							return p.layoutChoice(gtx, l, chats[i])
						})
					})
				}
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return centeredLabel(gtx, l.T("secret_chat."+title), token.TypestyleTitleLarge, sc.Surface.OnColor, 0)
					}), vspace(12),
					middle, vspace(20),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if action == "" {
							return layout.Dimensions{}
						}
						if !p.online && action != "remove" {
							gtx = gtx.Disabled()
						}
						return filledButton(gtx, &p.confirm, l.T("secret_chat."+action))
					}), vspace(buttonGap),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if decline {
							return textButtonColor(gtx, &p.menu, l.T("secret_chat.decline"), sc.Error.Color)
						}
						if p.screen == "chat" {
							return layout.Dimensions{}
						}
						return textButton(gtx, &p.cancelButton, l.T("account.cancel"))
					}))
			}, padding)
		})
	})
}

func (p *secretPage) layoutChoice(gtx layout.Context, l localization.Catalog, d *secretDialog) layout.Dimensions {
	title := l.T("secret_chat.title") + " #" + strconv.Itoa(d.state.ID)
	if !d.LastTime.IsZero() {
		format := model.DateLongDate | model.DateShortTime
		if gtx.Constraints.Max.X < gtx.Dp(330) {
			format = model.DateShortDate | model.DateShortTime
		}
		title, _ = formattedDate(l, d.LastTime, gtx.Now, format)
	}
	status := secretStatus(l, d.state)
	if d.state.Ready {
		status = secretDuration(l, d.state.TTL)
		if d.state.TTL > 0 {
			status = l.Format("secret_chat.timer_value", map[string]string{"time": status})
		}
	}
	item := p.choice(d)
	item.label, item.badge = title+", "+status, nil
	if d.Unread > 0 {
		item.label += ", " + l.T("secret_chat.unread") + " " + strconv.Itoa(d.Unread)
		item.badge = func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Dimensions{Size: drawBadge(gtx, image.Point{}, d.Unread, sc.Primary.Color, sc.Primary.OnColor)}
		}
	}
	return item.Layout(gtx, iconPrivacy, title, status)
}

func (p *secretPage) settings(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(480), gtx.Constraints.Max.X)
		return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return card(gtx, func(gtx layout.Context) layout.Dimensions {
				return keynav.PlainList(gtx, &p.options, len(secretTimers), func(gtx layout.Context, i int) layout.Dimensions {
					v := secretTimers[i]
					var icon wdk.IconWidget = iconHistory
					if v == p.state.TTL {
						icon = iconCheck
					}
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)))
					return menuRowChosen(gtx, &p.timerRows[i], icon, secretDuration(l, v), false, v == p.state.TTL)
				})
			}, 6)
		})
	})
}
