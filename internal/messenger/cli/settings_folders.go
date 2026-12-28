// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// folderTitle names f in the list.
func folderTitle(l localization.Catalog, f model.Folder) string {
	if f.ID == 0 {
		return l.T("nav.all")
	}
	return f.Title
}

// foldersPage has the folders of the chats: ← and → move the chosen one, Enter
// changes it.
func (a *App) foldersPage() *page {
	loading := false
	// order is what the folders are moved to, nil once Telegram has it: they
	// move at once, and what is asked of it meanwhile is asked after.
	var order []int64
	saving := false
	var suggested []model.Folder
	asked := false
	var save func(l localization.Catalog, s model.FolderManager)
	save = func(l localization.Catalog, s model.FolderManager) {
		saving = true
		before, after := model.FolderIDs(s.Folders()), order
		a.request("order the folders", func(ctx context.Context) error { return s.ReorderFolders(ctx, before, after) }, func(err error) {
			saving = false
			switch {
			case err != nil:
				order = nil
				a.tell(l.T(settingrules.FolderErrorKey(err, false)))
			case !slices.Equal(order, after):
				save(l, s)
			default:
				order = nil
			}
		})
	}
	p := &page{title: titled("folders.title")}
	p.rows = func(l localization.Catalog) []row {
		s, ok := storeAs[model.FolderManager](a)
		if !ok {
			return nil
		}
		premium := false
		if source, ok := storeAs[model.PremiumSource](a); ok {
			premium = source.Premium().Active
		}
		folders := s.Folders()
		if ids := model.FolderIDs(folders); order != nil {
			if moved, err := model.ReorderedFolders(folders, ids, order, premium); err == nil {
				folders = moved
			}
		}
		var rows []row
		if tags, ok := storeAs[model.FolderTagStore](a); ok && premium {
			on, known := tags.FolderTagSnapshot()
			if known != nil {
				rows = append(rows, toggle(l.T("folder_tags.show"), on, func(on bool) error {
					a.saveTags(l, func(ctx context.Context) error { return tags.SetFolderTags(ctx, on) })
					return nil
				}))
			}
		}
		if len(folders) <= 1 {
			rows = append(rows, words(l.T("folders.empty")))
		}
		first := 0
		if !premium {
			// Telegram keeps All chats at the start.
			first = 1
		}
		for i, f := range folders {
			if len(folders) <= 1 {
				break
			}
			if f.ID == 0 && !premium {
				rows = append(rows, words(folderTitle(l, f)))
				continue
			}
			open := func(int) error {
				if f.ID != 0 {
					a.settings.open(a.folderPage(&f, f))
				}
				return nil
			}
			move := func(dir int) error {
				to := i + dir
				if to < first || to >= len(folders) {
					return nil
				}
				order = model.FolderIDs(folders)
				order[i], order[to] = order[to], order[i]
				if !saving {
					save(l, s)
				}
				return nil
			}
			rows = append(rows, row{text: folderTitle(l, f), opens: f.ID != 0, act: open, move: move})
		}
		if len(folders) > 2 || premium && len(folders) > 1 {
			rows = append(rows, words(l.T("cli.folders_move")))
		}
		rows = append(rows, do(l.T("folders.create"), func() { a.settings.open(a.folderPage(nil, model.Folder{})) }))
		switch {
		case loading:
			rows = append(rows, words(l.T("composer.loading")))
		case !asked:
			rows = append(rows, do(l.T("folders.recommended"), func() {
				loading = true
				var got []model.Folder
				a.request("suggested folders", func(ctx context.Context) (err error) {
					got, err = s.SuggestedFolders(ctx)
					return err
				}, func(err error) {
					loading = false
					if err != nil {
						a.tell(l.T("folders.suggestions_failed"))
						return
					}
					suggested, asked = got, true
				})
			}))
		case len(suggested) == 0:
			rows = append(rows, words(l.T("folders.no_suggestions")))
		default:
			rows = append(rows, heading(l.T("folders.recommended")))
			for _, f := range suggested {
				rows = append(rows, leads(f.Title, "", func() { a.settings.open(a.folderPage(nil, f)) }))
			}
		}
		return rows
	}
	return p
}

// saveTags changes the tags of the folders in Telegram.
func (a *App) saveTags(l localization.Catalog, work func(context.Context) error) {
	a.request("folder tags", work, func(err error) {
		switch {
		case errors.Is(err, model.ErrFolderCache):
			a.tell(l.T("folders.cache_failed"))
		case err != nil:
			a.tell(l.T("folder_tags.failed"))
		}
	})
}

// folderPage changes the folder base, or makes one from draft with none. The
// draft is Telegram's once it is saved.
func (a *App) folderPage(base *model.Folder, draft model.Folder) *page {
	title := "folders.new"
	if base != nil {
		title = "folders.edit"
	}
	p := &page{title: titled(title)}
	saving := false
	if s, ok := storeAs[model.FolderManager](a); ok && base == nil {
		draft.ID = model.NewFolderID(s.Folders())
	}
	initial := draft
	save := func(l localization.Catalog) {
		s, ok := storeAs[model.FolderManager](a)
		f := draft
		f.Title = strings.TrimSpace(f.Title)
		switch {
		case !ok || saving:
			return
		case !model.ValidFolderTitle(f.Title):
			a.tell(l.T("folders.name_limit"))
			return
		case f.FolderTypes == (model.FolderTypes{}) && len(f.Included)+len(f.Pinned) == 0:
			a.tell(l.T("folders.types_required"))
			return
		}
		saving = true
		a.request("save a folder", func(ctx context.Context) error { return s.SaveFolder(ctx, base, f) }, func(err error) {
			saving = false
			if err != nil {
				a.tell(l.T(settingrules.FolderErrorKey(err, base == nil)))
				if errors.Is(err, model.ErrFolderConflict) && base == nil {
					draft.ID = model.NewFolderID(s.Folders())
				}
			}
			if err == nil || errors.Is(err, model.ErrFolderCache) {
				a.settings.closePage(p)
			}
		})
	}
	peers := func(l localization.Catalog, key string, include bool) row {
		chosen := func() []int64 {
			if include {
				return slices.Concat(draft.Pinned, draft.Included)
			}
			return draft.Excluded
		}
		return leads(l.T(key), strconv.Itoa(len(chosen())), func() {
			a.pickPeers(l.T(key), func() [][]model.Chat { return [][]model.Chat{a.dialogs()} }, nil, chosen,
				func(ids []int64) { settingrules.SetFolderPeers(&draft, include, ids) }, nil)
		})
	}
	p.rows = func(l localization.Catalog) []row {
		if saving {
			return []row{words(l.T("page.saving"))}
		}
		icon := draft.Emoticon
		if icon == "" {
			icon = l.T("folders.auto_icon")
		}
		rows := []row{
			leads(l.T("folders.name"), draft.Title, func() {
				a.settings.ask(question{label: l.T("folders.name"), text: draft.Title, done: func(text string) string {
					if text = strings.TrimSpace(text); !model.ValidFolderTitle(text) {
						return l.T("folders.name_limit")
					}
					draft.Title = text
					return ""
				}})
			}),
			leads(l.T("folders.icon"), icon, func() {
				options := append([]string{""}, settingrules.FolderIcons...)
				names := slices.Clone(options)
				names[0] = l.T("folders.auto_icon")
				a.choose(l.T("folders.icon"), names, slices.Index(options, draft.Emoticon), nil, func(i int) error {
					draft.Emoticon = options[i]
					return nil
				})
			}),
			heading(l.T("folders.include")),
		}
		switches := func(keys []string, fields []*bool) {
			for i, field := range fields {
				rows = append(rows, toggle(l.T(keys[i]), *field, func(on bool) error { *field = on; return nil }))
			}
		}
		if !draft.Shared {
			switches(settingrules.FolderTypeKeys, settingrules.FolderTypes(&draft))
		}
		rows = append(rows, peers(l, "folders.select_include", true))
		if !draft.Shared {
			rows = append(rows, heading(l.T("folders.exclude")))
			switches(settingrules.FolderExcludeKeys, settingrules.FolderExcludes(&draft))
			rows = append(rows, peers(l, "folders.select_exclude", false))
		}
		if base != nil {
			rows = append(rows, a.tagRows(l, base.ID)...)
		}
		if base == nil || !initial.SameRules(draft) {
			action := "page.save"
			if base == nil {
				action = "folders.save"
			}
			rows = append(rows, heading(l.T("cli.unsaved")), do(l.T(action), func() { save(l) }), a.cancelRow(l, p))
		}
		return rows
	}
	return p
}

// tagRows choose the color of the tag of folder id: Telegram's with Premium,
// or this device's with Local Premium.
func (a *App) tagRows(l localization.Catalog, id int64) []row {
	tags, ok := storeAs[model.FolderTagStore](a)
	if !ok {
		return nil
	}
	premium := a.session.Store.Me().Premium
	local := !premium && a.localPremium().FolderTags
	on, folders := tags.FolderTagSnapshot()
	i := slices.IndexFunc(folders, func(f model.Folder) bool { return f.ID == id })
	if i < 0 || !local && !(on && premium) {
		return nil
	}
	f := folders[i]
	color := f.TagColor()
	if own, ok := a.Preferences.FolderColors(a.accountID())[id]; ok && local {
		color = own
	}
	names := []string{settingrules.TagText(l, model.FolderColorNone)}
	for i := range settingrules.TagNames {
		names = append(names, settingrules.TagText(l, i))
	}
	return []row{leads(l.T("folder_tags.color"), settingrules.TagText(l, color), func() {
		a.choose(l.T("folder_tags.color"), names, color+1, nil, func(i int) error {
			if local {
				return a.Preferences.SetFolderColor(a.accountID(), id, i-1)
			}
			a.saveTags(l, func(ctx context.Context) error { return tags.SetFolderColor(ctx, f, i-1) })
			return nil
		})
	})}
}
