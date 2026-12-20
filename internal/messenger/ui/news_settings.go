// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/toggle"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// newsSiteKey is the setting of the feed's own site panel: the only one
// offered where the machine can host it.
const newsSiteKey = "news.site"

// newsArchiveKey is the switch of the Added feed's archived channels.
const newsArchiveKey = "news.include_archive"

// newsFolderChoice is a chat folder offered as a source of the Added
// feed.
type newsFolderChoice struct {
	folder model.Folder
	chip   surface
}

// newsSources is what the settings show of the Added feed's sources,
// Telegram's (FeedSettings): the archived channels and the folders whose
// channels Added reads. dirty marks a change the settings save as they
// close, as Telegram for Android saves them.
type newsSources struct {
	switches *toggle.Toggle[string]
	exclude  bool
	offered  []newsFolderChoice
	// picked are the folders Added reads; none is every channel, the
	// All channels chip, which allChip picks.
	picked  []int64
	allChip surface
	dirty   bool
	saving  chan error
	// hidden is how many channels Not interested hid, -1 until Telegram
	// tells; counted answers its request.
	hidden     int
	counted    chan int
	hiddenItem surface
}

// newsSettingsAnswer is Telegram's word of the feed's settings as News
// opens.
type newsSettingsAnswer struct {
	settings model.NewsSettings
	err      error
}

// newsSourceFolder tells whether a folder is offered as a source of the
// Added feed, as Telegram for Android offers them: one of the user's own
// folders of picked chats — not one that takes chats by their kind or
// leaves out the read or the muted — with a channel in it.
func newsSourceFolder(f model.Folder, chats []model.Chat) bool {
	if f.ID == 0 || f.FolderTypes != (model.FolderTypes{}) || f.ExcludeRead || f.ExcludeMuted {
		return false
	}
	return slices.ContainsFunc(f.Chats(chats), func(c model.Chat) bool { return c.Kind == model.KindChannel })
}

func (p *newsPage) openSettings(a *App) {
	// The webview the site panel needs was looked for as the feed was
	// first shown; the setting is offered where the machine can host it
	// and this window too, for a Wayland window has no native view of
	// its own to place a webview in.
	g := a.preferences.Global()
	var selected []string
	if g.NewsReactions {
		selected = append(selected, "news.show_reactions")
	}
	if g.NewsFollow {
		selected = append(selected, "news.follow_comments")
	}
	if g.NewsTelemetry {
		selected = append(selected, "news.telemetry")
	}
	keys := []string{"news.show_reactions", "news.follow_comments", "news.telemetry"}
	site := newsSiteSupported(a)
	if site {
		keys = append(keys, newsSiteKey)
		if g.NewsBrowser {
			selected = append(selected, newsSiteKey)
		}
	}
	p.switches = toggle.NewToggle(keys, selected, func(values []string) {
		if err := a.preferences.SetNewsOptions(slices.Contains(values, "news.show_reactions"), slices.Contains(values, "news.follow_comments"), slices.Contains(values, "news.telemetry")); err != nil {
			a.toast.Show(err.Error())
		}
		if site {
			on := slices.Contains(values, newsSiteKey)
			if err := a.preferences.SetNewsBrowser(on); err != nil {
				a.toast.Show(err.Error())
			}
			// Off closes the site the panel is showing: what is off was
			// not to stay open either.
			if !on && p.site != nil {
				p.closeSite()
				a.window.Invalidate()
			}
		}
	})
	p.openSources(a)
	p.openTranslation(a)
	p.settings.Open()
}

// openSources fills the settings' sources from the kept copy of
// Telegram's, and asks how many channels are hidden.
func (p *newsPage) openSources(a *App) {
	saving := p.sources.saving
	p.sources = newsSources{hidden: -1, saving: saving}
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return
	}
	settings, _ := source.NewsSettings()
	s := &p.sources
	s.exclude = settings.ExcludeArchive
	var on []string
	if !s.exclude {
		on = []string{newsArchiveKey}
	}
	s.switches = toggle.NewToggle([]string{newsArchiveKey}, on, func(values []string) {
		s.exclude = !slices.Contains(values, newsArchiveKey)
		s.dirty = true
	})
	chats := a.folderDialogs()
	for _, f := range a.store.Folders() {
		if newsSourceFolder(f, chats) {
			s.offered = append(s.offered, newsFolderChoice{folder: f})
		}
	}
	// No folder kept is every channel, the All channels chip.
	for _, c := range s.offered {
		if slices.Contains(settings.Folders, c.folder.ID) {
			s.picked = append(s.picked, c.folder.ID)
		}
	}
	counted := make(chan int, 1)
	s.counted = counted
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		count := -1
		defer func() { counted <- count; a.window.Invalidate() }()
		defer crash.Recover("news hidden count", nil)
		if page, err := source.HiddenNewsChannels(ctx, "", "", 1); err == nil {
			count = page.Count
		}
	}()
}

// saveSources sends the changed sources off the frame. The Added feed
// loads again once Telegram took them: its posts come from them.
func (p *newsPage) saveSources(a *App) {
	s := &p.sources
	s.dirty = false
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return
	}
	exclude := s.exclude
	// No folder picked is every channel.
	folders := slices.Clone(s.picked)
	done := make(chan error, 1)
	s.saving = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		finish := func(err error) { done <- err; a.window.Invalidate() }
		defer crash.Recover("news sources", func(p *crash.Panic) { finish(p) })
		_, err := source.SetNewsSources(ctx, exclude, folders)
		finish(err)
	}()
}

// pollSettings takes the answers the feed's settings wait for: the
// sources saved, the hidden channels counted, the settings Telegram
// keeps as News opens. It runs with the page closed too.
func (p *newsPage) pollSettings(a *App) {
	s := &p.sources
	select {
	case err := <-s.saving:
		s.saving = nil
		if err != nil {
			a.toast.Show(a.catalog().T("news.sources_save_error"))
		} else {
			p.lists[model.NewsAdded].reset()
			a.window.Invalidate()
		}
	default:
	}
	select {
	case n := <-s.counted:
		s.counted, s.hidden = nil, n
	default:
	}
	select {
	case r := <-p.settingsAnswer:
		p.settingsAnswer = nil
		// Telegram's tab, unless the user picked one meanwhile.
		if r.err == nil && !p.tabPicked {
			p.tab = newsTabOf(r.settings)
		}
	default:
	}
	p.hidden.poll(a)
	if p.hidden.changed && s.hidden >= 0 {
		s.hidden = p.hidden.count
	}
}

func newsTabOf(s model.NewsSettings) model.NewsTab {
	if s.OpenAdded {
		return model.NewsAdded
	}
	return model.NewsForYou
}

// restoreTab opens News on the tab Telegram keeps: the kept copy at
// once, Telegram's answer after it unless the user picked a tab first.
func (p *newsPage) restoreTab(a *App) {
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return
	}
	if settings, known := source.NewsSettings(); known {
		p.tab = newsTabOf(settings)
	}
	answer := make(chan newsSettingsAnswer, 1)
	p.settingsAnswer = answer
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		finish := func(r newsSettingsAnswer) { answer <- r; a.window.Invalidate() }
		defer crash.Recover("news settings", func(p *crash.Panic) { finish(newsSettingsAnswer{err: p}) })
		settings, err := source.LoadNewsSettings(ctx)
		finish(newsSettingsAnswer{settings: settings, err: err})
	}()
}

// pickTab keeps the tab the user switched to, on Telegram too.
func (p *newsPage) pickTab(a *App, tab model.NewsTab) {
	p.tab, p.tabPicked = tab, true
	if source, ok := a.store.(model.NewsSettingsSource); ok {
		source.SetNewsTab(tab)
	}
}

func (p *newsPage) updateSources(gtx layout.Context, a *App) {
	s := &p.sources
	// All channels and the folders exclude each other: a folder picked
	// leaves All channels, the last one unpicked comes back to it.
	if s.allChip.Clicked(gtx) && len(s.picked) > 0 {
		s.picked = nil
		s.dirty = true
	}
	for i := range s.offered {
		c := &s.offered[i]
		if !c.chip.Clicked(gtx) {
			continue
		}
		if at := slices.Index(s.picked, c.folder.ID); at >= 0 {
			s.picked = slices.Delete(s.picked, at, at+1)
		} else {
			s.picked = append(s.picked, c.folder.ID)
		}
		s.dirty = true
	}
	if s.hidden > 0 && s.hiddenItem.Clicked(gtx) {
		p.hidden.open(a)
	}
}

func (p *newsPage) layoutSettings(gtx layout.Context, a *App) {
	// The sources go to Telegram as the settings close, whichever way.
	if p.sources.dirty && (!p.settings.Shown() || p.settings.closing) {
		p.saveSources(a)
	}
	if p.translateDraft.dirty && (!p.settings.Shown() || p.settings.closing) {
		p.saveTranslation(a)
	}
	if !p.settings.Shown() {
		p.hidden.layout(gtx, a)
		return
	}
	// The hidden channels and the language picker over the settings take
	// the keys and clicks first.
	settingsGtx := gtx
	switch {
	case p.hidden.modal.Shown():
		p.hidden.modal.Update(gtx, false)
		settingsGtx = gtx.Disabled()
	case p.translateDraft.picker.Shown():
		p.translateDraft.picker.modal.Update(gtx, false)
		settingsGtx = gtx.Disabled()
	default:
		if p.settingsClose.Clicked(gtx) {
			p.settings.Close()
		}
		p.updateSources(gtx, a)
		p.updateTranslation(gtx, a)
	}
	l := a.catalog()
	p.settings.Layout(settingsGtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(500), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return p.settings.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			s := &p.sources
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("nav.settings"), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					// The switches name themselves by their labels.
					return p.switches.LayoutNamed(gtx, l.T, func(gtx layout.Context, key string) layout.Dimensions {
						return label(gtx, l.T(key), token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
					})
				}),
			}
			// For You comes before the Added tab's sources, as the tabs
			// stand: its translation, and the channels Not interested hid
			// from it.
			forYou := p.translationRows(a)
			if s.switches != nil && s.hidden > 0 {
				if len(forYou) == 0 {
					forYou = append(forYou, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("news.for_you"), token.TypestyleTitleSmall, sc.Primary.Color, 1)
					}))
				}
				forYou = append(forYou, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.hiddenRow(gtx, a)
				}))
			}
			children = append(children, forYou...)
			if s.switches != nil {
				children = append(children,
					vspace(16),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("news.added_sources"), token.TypestyleTitleSmall, sc.Primary.Color, 1)
					}),
					vspace(4),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.switches.LayoutNamed(gtx, l.T, func(gtx layout.Context, key string) layout.Dimensions {
							return label(gtx, l.T(key), token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
						})
					}))
				if len(s.offered) > 0 {
					children = append(children,
						vspace(8),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("news.added_folders"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
						}),
						vspace(8),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.folderChips(gtx, a) }))
				}
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &p.settingsClose, l.T("audio.close"))
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
	p.hidden.layout(gtx, a)
	p.layoutTranslatePicker(gtx, a)
}

// folderChips are All channels and the folders offered as Added's
// sources, wrapped as the interests' chips are.
func (p *newsPage) folderChips(gtx layout.Context, a *App) layout.Dimensions {
	s := &p.sources
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min = image.Point{}
	x, y, rowHeight := 0, 0, 0
	gap := gtx.Dp(8)
	for i := -1; i < len(s.offered); i++ {
		record := op.Record(gtx.Ops)
		var dims layout.Dimensions
		if i < 0 {
			dims = choiceChip(gtx, &s.allChip, a.catalog().T("news.added_all"), len(s.picked) == 0, nil)
		} else {
			c := &s.offered[i]
			dims = choiceChip(gtx, &c.chip, c.folder.Title, slices.Contains(s.picked, c.folder.ID), nil)
		}
		call := record.Stop()
		if x > 0 && x+dims.Size.X > width {
			x = 0
			y += rowHeight + gap
			rowHeight = 0
		}
		at := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		at.Pop()
		x += dims.Size.X + gap
		rowHeight = max(rowHeight, dims.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(width, y+rowHeight)}
}

// channelsRow opens a list of channels, with how many there are; shown
// only while some are, as Telegram for Android shows the hidden ones.
func (p *newsPage) hiddenRow(gtx layout.Context, a *App) layout.Dimensions {
	l := a.catalog()
	sc := scheme(gtx)
	item, n := &p.sources.hiddenItem, p.sources.hidden
	title := l.T("news.hidden")
	count := l.Count("news.hidden_count", n, map[string]string{"count": groupDigits(n)})
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(56))
	style := surfaceStyle{radius: gtx.Dp(12), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
	return item.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		// The surface passes its caller's constraints on: the content
		// keeps to the row.
		gtx.Constraints = layout.Exact(size)
		return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				// W keeps the row's height as the least: the lines
				// would fill it from the top instead of centring.
				gtx.Constraints.Min = image.Point{}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, title, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, count, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
					}))
			})
		})
	})
}
