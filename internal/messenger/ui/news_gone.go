// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"

	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// remove takes a post out of the list at once, and what is under it on the
// screen stays there. Its messages stay seen, so a page that repeats them
// does not add the post back.
func (v *newsList) remove(post *newsPost) {
	i := slices.Index(v.posts, post)
	if i < 0 {
		return
	}
	v.revision++
	v.posts = slices.Delete(v.posts, i, i+1)
	if group := post.messages[0].GroupedID; group != 0 {
		delete(v.albums, newsAlbum{chat: post.messages[0].Key.ChatID, group: group})
	}
	if v.indexActive == post {
		v.indexActive = nil
	}
	for _, pos := range []*layout.Position{&v.list.Position, &v.index.Position} {
		switch {
		case i < pos.First:
			pos.First--
		case i == pos.First:
			pos.Offset = 0
		}
	}
}

// dropForbidden takes out the posts of the channels the account lost.
func (p *newsPage) dropForbidden(a *App) {
	store, ok := a.store.(model.NewsAccess)
	if !ok {
		return
	}
	revision := store.NewsAccessRevision()
	if p.accessChecked && p.access == revision {
		return
	}
	p.accessChecked, p.access = true, revision
	for _, v := range []*newsList{&p.lists[model.NewsForYou], &p.lists[model.NewsAdded], &p.results} {
		for _, post := range slices.Clone(v.posts) {
			if !store.NewsForbidden(post.channel.ID) {
				continue
			}
			v.remove(post)
			if rater, ok := a.store.(model.NewsRater); ok && post.held != 0 {
				rater.ReleaseNewsDislike(post.held)
				post.held = 0
			}
			if p.sidePost == post {
				p.panelOpen = false
			}
			if p.actionPost == post {
				p.actionPost = nil
			}
		}
	}
}
