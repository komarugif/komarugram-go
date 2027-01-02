// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"gio-mw/defaults"
	"gio-mw/defaults/schemes"
	"gio-mw/exp/appearance"
	"gio-mw/exp/powersave"
	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/overlay"

	"gioui.org/app"
	"gioui.org/gpu"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/appicon"
	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/emojipacks"
	"komarugram/internal/messenger/favicons"
	"komarugram/internal/messenger/filters"
	"komarugram/internal/messenger/fonts"
	"komarugram/internal/messenger/formula"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/login"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/peerbadges"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/speech"
	"komarugram/internal/messenger/storeprefs"
	"komarugram/internal/messenger/translation"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/notify"
	"komarugram/internal/pagevideo"
	"komarugram/internal/wallpaper"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/player"
	"komarugram/pkg/sandbox"
)

// App is the messenger window content.
type App struct {
	secrets       secretPage
	recentFor     int64
	journal       *accountJournal
	quit          func()
	mediaLeases   [3]mediaLease
	mediaRevision uint64
	roundLayer    recordingLayer
	// slide slides the pages that open over a chat's.
	slide pageSlide
	// frame counts the window's frames.
	frame uint64
	// touch tells whether the window is used with fingers.
	touch     touchInput
	modeSaved <-chan struct{}
	images    imageOps
	// sprites are avatars as pictures, for motion blur.
	sprites avatarSprites
	// effects are the particles of the window's spoilers.
	effects effects
	window  *appwindow.Window
	// currentAccount is the ID of the account the window shows.
	currentAccount func() string
	store          model.Store
	// nativeView is the window's own native window, the zero handle where
	// the platform has none to give, and nativeCaption the height of the
	// window's own frame over the content: what a web view hosted beside
	// the news feed needs to be placed over the content. pageOrigin is
	// where the page begins in the window, as the last frame laid it out.
	nativeView    uintptr
	nativeCaption int
	pageOrigin    image.Point

	windowFx windowEffects

	preferences *preferences.Store
	// layouts is the layout of messages the histories are kept in.
	layouts layoutKept
	// softwareChecked is set once the window was found drawn by a software
	// rasterizer, and animations were turned off if their mode was not set.
	softwareChecked bool
	// gpuInfo is what the windows were last seen drawn with, for the
	// Vulkan device the automatic choice drew with to be remembered.
	gpuInfo gpu.DeviceInfo
	// vulkanFailed is whether Gio was last seen to tell that Vulkan could
	// not draw a window (app.Graphics.VulkanFailed).
	vulkanFailed bool
	// ownUsers are the users of the accounts signed in here, which Local
	// Premium marks.
	ownUsers atomic.Pointer[map[int64]string]
	// peerBadges knows the marks of the forks of Telegram clients; nil shows
	// none. badgeClicks are the clicks on them, and stopBadges stops the
	// window following the lists.
	peerBadges     *peerbadges.Registry
	overlayUpdated bool
	// statusClicked is what a click on an emoji status in the profile does:
	// it shows the emoji's set.
	statusClicked func(emoji int64)
	badgeClicks   map[badgeKey]*widget.Clickable
	stopBadges    func()
	// premiumSet, komaruSet and arrowSet are the emoji sets the Premium star,
	// the Komaru faces and the arrow beside names are taken from
	// (peer_badges.go).
	premiumSet, komaruSet, arrowSet emojiSet
	// statusSets are the emoji sets KomaruGram's emoji statuses are taken
	// from, by their names; only the window's goroutine reads them.
	statusSets map[string]*emojiSet
	// focused is set while the window has the focus.
	focused bool
	// shownChat and shownFocus tell other goroutines the open chat and the
	// focus (see Showing); openChat is a chat to open (see OpenChat and
	// OpenMessage).
	shownChat       atomic.Int64
	shownFocus      atomic.Bool
	openChat        atomic.Pointer[chatPick]
	requestedFolder atomic.Int64 // Folder navigation can originate in an article window.
	// usernames are the chats the settings asked for by their usernames,
	// as Telegram resolved them.
	usernames chan usernameResult
	// senders are the chats with the senders whose avatars were clicked in
	// a group, as Telegram found them; senderBusy is set while one is
	// asked for.
	senders    chan senderResult
	senderBusy bool
	// returns is the way back through the chats opened from others, and
	// returnBack the header's button that goes it (see openReturning).
	returns    []chatReturn
	returnBack *button.Button
	// filter hides messages as the settings ask.
	filter     *filters.Filter
	lightTheme *token.Theme
	darkTheme  *token.Theme
	// themeFonts is the version of the fonts the themes were made with,
	// and themeColors the colors they were made of.
	themeFonts uint64
	// away are the themes of a window hidden a moment ago: putThemesAway.
	away        atomic.Pointer[awayThemes]
	themeColors appColors
	pageWindows pageWindows
	// emojiPacks keeps the emoji packs installed, beside the settings.
	emojiPacks *emojipacks.Store
	// speech recognizes speech on the device.
	speech *speechTools
	// translate translates on the device.
	translate *translateTools

	// panel is the panel of commands, by F1.
	panel commandPanel

	section section
	// beforeSearch is the section search was opened from; opening search
	// again goes back there.
	beforeSearch section
	selected     int64 // Open chat, 0 when none.
	// found is the open chat when a search found it outside the chat list.
	found model.Chat

	folderMenu    folderContextMenu
	sharedFolders sharedFoldersView
	sidebar       *sidebar
	chats         *chatList
	splitter      splitter

	// When the window is too small for the sidebar, its items move to a
	// drawer opened by the menu button, and the folders to a bar over the
	// chat list.
	compact bool
	// oneColumn is set when it is too narrow for the list and the page side
	// by side too: one of them takes the window (one_column.go).
	oneColumn bool
	menu      *button.Button
	drawer    *drawer
	folderBar *folderBar
	overlay   *overlay.Overlay
	// listRequest is the chat list width the user asked for by dragging;
	// the shown width follows from it and the window size.
	listRequest unit.Dp
	profile     *profilePage
	avatars     *avatarImages
	// cachedAvatars are those Storage Usage draws, from the cache alone.
	cachedAvatars *avatarImages
	info          *chatInfo
	themes        *chatThemeController
	history       *chatPage
	// comments is the page of the comments to a channel post, which thread
	// shows over its channel while it is set.
	comments *chatPage
	// attachments are the window's downloads, which its pages share.
	attachments *attachmentFiles
	// downloads is the Downloads section; downloadMessages, the messages
	// of its files found to go to.
	news             newsPage
	downloads        *downloadsPage
	downloadMessages chan downloadMessage
	// dappSeen names the dApp requests a window was opened for; dappWindow
	// is the request window that is open, nil when none is.
	dappSeen   map[walletDappKey]bool
	dappWindow *walletDappDialog
	// wallet is the Money section, nil when the store has no wallet.
	wallet *walletPage
	// playlists are the chats found of users whose playlist is to open:
	// see openPlaylist.
	playlists chan model.Chat
	thread    *commentsView
	// toast tells over the window what the chat list told, when no chat
	// is open to tell it in: see relayListToast.
	toast toast
	// drop is a drag of files over the window.
	drop fileDrop
	// mini runs the Mini Apps of bots; nil when the store cannot ask for
	// them.
	mini   *webApps
	inline inlineActions
	// gifts sends gifts, in dialogs over the window; nil where the store
	// cannot.
	gifts *giftSend
	// market is the Gift Market section, nil where the store has none.
	market *giftMarketPage
	stats  *channelStats
	// boosts are the dialogs about the boosts of a chat.
	boosts *boostDialogs
	// giftPeers brings the chat of a peer of a gift's table, one at a time.
	giftPeers struct {
		results chan giftPeerResult
		busy    bool
	}
	// forum is the list of topics that shows in place of the history of a
	// forum; a topic opens as thread, like comments.
	forum *forumPage
	// community is the page of the community open, nil when the store has
	// none.
	community *communityPage
	viewer    *mediaViewer
	// boxViewer shows the files of a box of files about to go, while it is
	// open, and boxViewerClosed is told when it closes: viewer_box.go.
	boxViewer       *mediaViewer
	boxViewerClosed func()
	// openWindow is the host of the windows the viewer and articles open
	// in; viewerWindows and articleWindows, their lists, which close with
	// this window and when it locks.
	openWindow func(appwindow.Spec)
	// music is the account's player, and the window of its music, which
	// outlive this window when the session keeps them (Services.Music);
	// ownMusic says this window made its own, which closes with it.
	music    *Music
	ownMusic bool
	// mediaControls are the desktop's media controls: see Services.
	mediaControls  *MediaControls
	mediaLocked    bool
	viewerWindows  viewerWindows
	articleWindows articleWindows
	settings       *settingsPage
	// sessionEnded asks what to do once Telegram ended the session.
	sessionEnded *sessionEndedDialog
	// connectionFailed offers to connect again once the connection stopped.
	connectionFailed *connectionFailedDialog
	// emojiOffer offers an emoji pack where the system has no emoji.
	emojiOffer *emojiOffer
	// registrationOffer asks to send the registration points of the chats.
	registrationOffer *registrationOffer
	// notifyOffer offers to have the browser allow notifications.
	notifyOffer *notifyOffer
	// storageOffer asks where Local Premium keeps its lists.
	storageOffer *storageOffer
	// storageTold is the account whose channel the store was told of.
	storageTold string
	// frozen tells that Telegram froze the account.
	frozen *frozenView
	// newFolderFor is the chat a new folder is to be made with, 0 for none.
	newFolderFor int64
	// autoRead marks mentions and reactions read by itself.
	autoRead autoRead
	// removal clears, deletes and leaves chats; blocking blocks users, nil for a
	// store that cannot.
	removal chatRemoval
	// undo offers to undo the last action of the window.
	undo undoBar
	// secretRemoval is the same of the secret chats.
	secretRemoval secretRemoval
	blocking      *userBlocking

	// signIn is the sign-in window shown instead of everything else until
	// the account is signed in; nil when no sign-in is needed.
	signIn *loginPage
	// proxies are the proxies of the window, for its settings and its sign-in.
	proxies      *proxyView
	importTData  func(ctx context.Context, archive []byte) error
	leaveSignIn  func()
	security     *securityView
	windowLocked *atomic.Bool
	// outOfSight is set from when the window was minimized to when it is
	// shown again.
	outOfSight bool
	visualLock *visualLockView
	// compaction covers the window while the account's cache is compacted.
	compaction compactionView
	// lentOut covers the window while another client has its account.
	lentOut *lentOutView
	// disk tells of a disk without room for the cache.
	disk      diskFullBar
	lastInput time.Time
	// panics counts the frames in a row that panicked, for RecoverFrame.
	panics      int
	unsubscribe []func()
}

// Services are process-wide dependencies shared by every account window.
type Services struct {
	// Quit closes the application and its background accounts.
	Quit        func()
	Preferences *preferences.Store
	MiniApps    *miniappprefs.Settings
	Accounts    model.Accounts
	AccountID   string
	// CurrentAccount, if set, replaces AccountID for a window whose account
	// is not known when it opens: a sign-in window.
	CurrentAccount func() string
	Security       *security.Manager
	WindowLocked   *atomic.Bool
	// LentOut reports whether another client has the account of the window,
	// which shows nothing of it then, and TakeBack asks for it; nil where the
	// accounts are nobody else's.
	LentOut  func() bool
	TakeBack func()
	// Following tells that the store follows another client, which has the
	// account: the window shows it, and offers to take it back in place of
	// what would change it.
	Following bool
	// OpenWindow opens another window in this process, such as a photo
	// viewer of its own. Without it, the viewer offers no such button.
	OpenWindow func(appwindow.Spec)
	// OneWindow tells that what OpenWindow opens shows over this window, as
	// on Android: a photo has nothing to gain from it over the viewer.
	OneWindow bool
	// LeaveSignIn goes back to the account the user added another one from,
	// where the sign-in took its window's place; nil where the sign-in has
	// a window of its own, to close, or no account to go back to.
	LeaveSignIn func()
	// AccountsTakeTurns tells that the accounts, and a sign-in, take turns
	// in this window rather than open windows of their own: the settings
	// word their list so.
	AccountsTakeTurns bool
	// OfferEmoji lets the window offer an emoji pack where no font of the
	// system has emoji (emoji_offer.go); tests and renders leave it off.
	OfferEmoji bool
	// OfferRegistrationPoints lets the window ask the user to send the
	// registration points the account's chats tell (registration_offer.go),
	// where the store collects them; tests and renders leave it off.
	OfferRegistrationPoints bool
	// OfferNotifications lets the window offer to have the browser, or
	// Android, ask for the permission to show notifications (notify_offer.go).
	OfferNotifications bool
	// PeerBadges knows who wears the marks of exteraGram, AyuGram and
	// KomaruGram beside a name; nil shows none, as in tests and the demo,
	// which reach no one.
	PeerBadges *peerbadges.Registry
	// Favicons keeps the icons of the sites the client opens in the
	// browser of its Mini Apps, for the settings' list of them; nil has
	// the list show the sites' first letters.
	Favicons *favicons.Store
	// Uninstall opens the window that uninstalls the program and quits
	// it; the settings offer it beside leaving the account. It is set
	// where the program installs itself (Windows and Linux), whether or
	// not this copy was installed.
	Uninstall func()
	// Proxies are the proxies the user keeps, and the one in use; without them
	// the window keeps a list of its own, in memory, that nothing connects through.
	Proxies *proxy.Store
	// PingProxy measures how long a proxy takes to answer; nil measures it
	// for real, which a demo, that reaches nothing, does not.
	PingProxy func(ctx context.Context, p *proxy.Proxy) (time.Duration, error)
	// Music is the account's player, which goes on, with the window of
	// its music, while no main window is open; the account's session keeps
	// it, and closes it when the account stops. Without it the window has
	// a player of its own, which stops when it closes.
	Music *Music
	// MediaControls are the desktop's media controls, which show and
	// control what the account's player and the window's media viewer
	// play; nil shows them nothing, as in tests.
	MediaControls *MediaControls
	// ImportTData adds the accounts of a Telegram Desktop tdata archive, as
	// -tdata does, and makes the first the account of this window, whose
	// sign-in then ends: the sign-in offers it in its corner. It returns
	// ErrNothingImported when every account of the archive was added
	// before. Nil offers no import.
	ImportTData func(ctx context.Context, archive []byte) error
}

// New creates the messenger UI.
func New(w *appwindow.Window, store model.Store, services Services) *App {
	if services.Preferences == nil {
		services.Preferences = preferences.Memory()
	}
	if services.MiniApps == nil {
		services.MiniApps = miniappprefs.New(services.Preferences.Global().MiniAppStorage)
	}
	a := &App{
		window:       w,
		store:        store,
		preferences:  services.Preferences,
		quit:         services.Quit,
		peerBadges:   services.PeerBadges,
		sidebar:      newSidebar(),
		chats:        newChatList(),
		menu:         button.Text(),
		drawer:       newDrawer(),
		folderBar:    newFolderBar(),
		overlay:      &overlay.Overlay{},
		listRequest:  listDefaultWidth,
		windowLocked: services.WindowLocked,
		visualLock:   newVisualLockView(services.Security, w.Invalidate),
		dappSeen:     map[walletDappKey]bool{},
	}
	editor, _ := store.(model.ProfileEditor)
	a.profile = newProfilePage(editor)
	a.profile.premium, _ = store.(model.PremiumSource)
	a.removal.store, _ = store.(model.ChatRemover)
	a.undo.invalidate, a.undo.tell = w.Invalidate, a.tellOver
	a.undo.editor, a.undo.held = a.chatField, a.viewerShown
	a.removal.invalidate, a.removal.avatar, a.removal.take = w.Invalidate, a.layoutAvatar, a.takeChats
	if blocker, ok := store.(model.Blocker); ok {
		a.blocking = newUserBlocking(blocker, w.Invalidate)
		a.chats.menu.blocker, a.chats.menu.block = blocker, a.askBlock
	}
	a.chats.menu.marker, _ = store.(model.UnreadMarker)
	a.chats.menu.remover, a.chats.menu.remove = a.removal.store, a.removal.open
	a.secretRemoval = secretRemoval{page: &a.secrets, invalidate: w.Invalidate, avatar: a.layoutAvatar, toast: &a.chats.toast}
	a.chats.menu.secrets, a.chats.menu.secret = &a.secrets, &a.secretRemoval
	a.chats.badges = a.badges
	a.chats.menu.store, _ = store.(model.ChatListActions)
	a.chats.menu.selection = &a.chats.selection
	a.chats.selection.take = a.takeChats
	a.chats.queue.source, _ = store.(model.WorkQueue)
	a.chats.queue.invalidate = w.Invalidate
	a.chats.menu.pinnedOrder, a.chats.menu.unpinned, a.chats.menu.archived = a.pinnedOrder, a.chatsUnpinned, a.chatsArchived
	a.chats.menu.folderStore, _ = store.(model.FolderManager)
	if a.chats.menu.folderStore != nil {
		// The menu is updated as the list is laid out: the editor opens
		// before the next layout.
		a.chats.menu.createFolder = func(chat int64) { a.newFolderFor = chat; w.Invalidate() }
	}
	a.chats.menu.archiveStore, _ = store.(model.ChatArchiveActions)
	a.chats.menu.archiveOn = a.chatArchiveEnabled
	a.chats.menu.touch = &a.touch
	a.chats.archiveEnabled = a.chatArchiveEnabled
	a.chats.menu.premium, _ = store.(model.PremiumSource)
	a.chats.menu.invalidate = w.Invalidate
	a.chats.reorder.store, _ = store.(model.PinReorderer)
	a.chats.reorder.invalidate = w.Invalidate
	if _, ok := store.(model.CommunitySource); ok {
		a.community = newCommunityPage()
		a.chats.menu.ungroup = func(id int64) { a.setCommunityCollapsed(id, false) }
		a.chats.menu.openCommunity = a.openCommunity
	}
	if searcher, ok := store.(model.Searcher); ok {
		a.chats.panel = newSearchPanel(searcher)
	}
	a.drawer.badges = a.badges
	global := services.Preferences.Global()
	w.Motion.ApplyPreferences(global.MotionMode, global.LowBattery, global.DisabledAnimations)
	w.Motion.SetPreferenceChanged(func(mode powersave.Mode, lowBattery int) {
		if err := services.Preferences.SetMotion(mode, lowBattery); err != nil {
			log.Printf("save settings: %v", err)
		}
	})
	a.unsubscribe = append(a.unsubscribe, services.Preferences.Subscribe(func() {
		global := services.Preferences.Global()
		w.Motion.ApplyPreferences(global.MotionMode, global.LowBattery, global.DisabledAnimations)
		services.MiniApps.SetStorage(global.MiniAppStorage)
		miniapp.SetBrowser(global.BrowserPath)
		applyFonts(global.Fonts, a.emojiPacks)
		if a.history != nil {
			a.history.audio.plainBar.Store(global.MusicAppearance.PlainBar)
			a.history.audio.setSpeeds(global.VoiceSpeed, global.MusicSpeed)
			a.history.audio.setOrder(repeatOf(global.MusicRepeat), global.MusicShuffle)
			a.history.audio.setTransitions(global.MusicAppearance.Transitions())
			a.history.audio.setVolume(float64(global.AudioVolume)/100, false)
		}
		title := localization.For(global.Language).T("app.title")
		if services.WindowLocked == nil || !services.WindowLocked.Load() {
			if name := store.Me().Name(); name != "" {
				title += " — " + name
			}
		}
		w.SetTitle(title)
		w.Invalidate()
	}))
	if services.Accounts != nil {
		a.refreshOwnUsers(services.Accounts)
		a.unsubscribe = append(a.unsubscribe, services.Accounts.Subscribe(func() {
			a.refreshOwnUsers(services.Accounts)
			w.Invalidate()
		}))
	}
	currentAccount := services.CurrentAccount
	if currentAccount == nil {
		id := services.AccountID
		currentAccount = func() string { return id }
	}
	a.currentAccount = currentAccount
	a.initMiniApps(store, services.MiniApps.Storage, currentAccount)
	var leave func()
	if services.Accounts != nil {
		leave = func() {
			if services.Following {
				a.chats.toast.Show(a.catalog().T("lent.title"))
			} else if id := currentAccount(); id != "" {
				services.Accounts.LogOut(id)
			}
		}
	}
	a.sessionEnded = newSessionEndedDialog(leave)
	a.connectionFailed = newConnectionFailedDialog()
	a.lentOut = newLentOutView(services, currentAccount)
	if services.OfferEmoji {
		a.emojiOffer = newEmojiOffer()
	}
	if services.OfferNotifications {
		a.notifyOffer = newNotifyOffer()
	}
	if source, ok := store.(model.RegistrationPointSource); ok && services.OfferRegistrationPoints {
		a.registrationOffer = newRegistrationOffer(source)
	}
	if source, ok := store.(model.StorageChannels); ok {
		a.storageOffer = newStorageOffer(source)
	}
	a.frozen = newFrozenView(store)
	a.profile.frozen = a.frozen
	a.chats.menu.frozen = a.frozen
	a.settings = newSettingsPage(w.Motion, services.MiniApps, services.Security, w.Invalidate, services.Accounts, currentAccount, themeMode(global.Theme), global.Language, a.setThemeMode, a.setLanguage)
	// The chats of Storage Usage show their photos as the chat list does,
	// from the avatars the window keeps.
	a.settings.network.init(store, currentAccount)
	a.settings.usage.avatar = a.cachedAvatar
	a.settings.autoload.prefs = a.preferences
	a.settings.usage.rules.prefs, a.settings.usage.rules.chats = a.preferences, a.folderDialogs
	a.settings.usage.left = func() {
		if a.cachedAvatars != nil {
			// What was missing may come to the cache meanwhile.
			a.cachedAvatars.media.Clear()
		}
	}
	a.settings.usage.service, _ = services.Accounts.(model.StorageService)
	if a.settings.usage.service == nil {
		a.settings.usage.service, _ = store.(model.StorageService)
	}
	a.proxies = newProxyView(services.Proxies, services.PingProxy, w.Invalidate)
	a.settings.proxy = a.proxies
	a.settings.uninstall = services.Uninstall
	a.importTData = services.ImportTData
	a.leaveSignIn = services.LeaveSignIn
	a.settings.shortcuts = newShortcutSettings(a.shortcutPrefs, a.preferences.SetShortcuts, a.shortcutCatalog, w.Invalidate, &a.settings.toast)
	a.settings.security.SetPreferences(services.Preferences)
	a.settings.images = &a.images
	a.settings.trusted = newTrustedSitesView(services.Preferences, services.Favicons, &a.images, w.Invalidate)
	if stop := a.settings.trusted.unsubscribe; stop != nil {
		a.unsubscribe = append(a.unsubscribe, stop)
	}
	a.settings.private = a.private
	a.settings.premium, _ = store.(model.PremiumSource)
	if source, ok := store.(model.PrivacyStore); ok {
		v := newPrivacySettings(source, w.Invalidate)
		v.dialogs, v.avatar = a.folderDialogs, a.layoutAvatar
		v.usernames, _ = store.(model.UsernameSource)
		if b := a.blocking; b != nil {
			v.blocked = &blockedSettings{store: b.store, invalidate: w.Invalidate, set: b.set, busy: func(peer int64) bool { return b.busy[peer] },
				openChat: func(chat model.Chat) { a.openFromHere(chatPick{ID: chat.ID, Chat: &chat}) }}
		}
		a.settings.cloudPrivacy = v
	}
	if source, ok := store.(model.FolderManager); ok {
		a.settings.folders = newFolderSettings(source)
		if tags, ok := store.(model.FolderTagStore); ok {
			t := &folderTagSettings{store: tags, prefs: services.Preferences, account: a.accountID, premium: func() bool { return store.Me().Premium }, wake: w.Invalidate}
			a.settings.folders.tags = t
			a.chats.tags = t
		}
		if actions, ok := store.(model.FolderActions); ok {
			a.folderMenu.store = actions
			a.sharedFolders.source, _ = store.(model.SharedFolderActions)
			a.sidebar.folderMenu = &a.folderMenu
			a.folderBar.folderMenu = &a.folderMenu
		}
		a.settings.folders.dialogs = a.folderDialogs
		a.settings.folders.avatar = a.layoutAvatar
		a.settings.folders.peers.usernames, _ = store.(model.UsernameSource)
		a.settings.folders.peers.presence, _ = store.(model.PresenceSource)
	}
	a.settings.setPrivate = func(on bool) {
		if err := services.Preferences.SetVisualPrivacy(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.chatArchive = a.chatArchiveEnabled
	if source, ok := store.(model.ArchiveMuteStore); ok {
		a.settings.archiveMute = newArchiveMuteSettings(source, w.Invalidate, func() {
			a.settings.toast.Show(a.catalog().T("privacy.archive_mute_premium_required"))
		})
		a.settings.archiveMute.localAvailable = func() bool {
			return !a.settings.archiveMute.source.ArchiveMute().CanEnable && a.localParts(a.accountID()).ArchiveMute
		}
		a.settings.archiveMute.localEnabled = func() bool { return a.settings.localParts().ArchiveMuteEnabled }
		a.settings.archiveMute.setLocal = func(on bool) {
			parts := a.settings.localParts()
			parts.ArchiveMuteEnabled = on
			a.settings.setLocalPremium(parts)
		}
	}
	a.settings.setChatArchive = func(on bool) {
		if err := a.preferences.ChangeVisibility(a.accountID(), func(v *preferences.Visibility) { v.ChatArchive = on }); err != nil {
			a.settings.toast.Show(a.catalog().T("privacy.chat_archive_failed"))
		}
	}
	a.settings.filtersView.filters = func() preferences.Filters { return a.visibility().Filters }
	a.settings.filtersView.setFilters = func(f preferences.Filters) {
		a.changeVisibility(func(v *preferences.Visibility) { v.Filters = f })
	}
	a.settings.visibilityPinned = func() bool { return a.preferences.VisibilityPinned(a.accountID()) }
	a.settings.setVisibilityPinned = func(on bool) {
		if err := services.Preferences.PinVisibility(a.accountID(), on); err != nil {
			log.Printf("save settings: %v", err)
		}
		a.visibilityChanged()
	}
	a.settings.accountsTakeTurns = services.AccountsTakeTurns
	a.settings.hasAccount = func() bool { return a.accountID() != "" }
	a.settings.lookView.look = func() preferences.Look { return a.preferences.Global().Look }
	a.settings.lookView.setLook = func(l preferences.Look) {
		if err := services.Preferences.SetLook(l); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.fontsView.files = func() preferences.Fonts { return a.preferences.Global().Fonts }
	if chosenCopies {
		a.settings.fontsView.copies = services.Preferences.DataDir("fonts")
	}
	a.settings.fontsView.setFiles = func(f preferences.Fonts) {
		if err := services.Preferences.SetFonts(f); err != nil {
			log.Printf("save settings: %v", err)
		} else if copies := a.settings.fontsView.copies; copies != "" {
			fonts.Prune(copies, f)
		}
	}
	a.emojiPacks = emojipacks.Open(emojiPackDir(services.Preferences))
	a.speech = newSpeechTools(speech.Open(speechDir(services.Preferences)), func() preferences.Speech { return a.preferences.Global().Speech }, a.catalog, w.Invalidate)
	a.settings.speech.tools = a.speech
	a.settings.speech.save = func(v preferences.Speech) {
		if err := services.Preferences.SetSpeech(v); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.translate = newTranslateTools(translation.Open(translationDir(services.Preferences)), func() preferences.Translation { return a.preferences.Global().Translation }, w.Invalidate)
	a.settings.deviceTranslation.tools = a.translate
	a.settings.deviceTranslation.save = func(device bool) {
		v := a.preferences.Global().Translation
		v.Device = device
		if err := services.Preferences.SetTranslation(v); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.emojiView.files = a.settings.fontsView.files
	a.settings.emojiView.setFiles = a.settings.fontsView.setFiles
	a.settings.emojiView.store = a.emojiPacks
	// The packs whose files are in Telegram's cloud are downloaded through
	// the window's account, which only reads the channel they are in. The
	// demo's store has no way there, and its settings do not offer them.
	a.settings.emojiView.source = emojipacks.SourceFromEnv()
	if files, ok := store.(interface {
		ChannelFile(ctx context.Context, username string, post int, progress func(done, total int64)) ([]byte, error)
	}); ok {
		a.settings.emojiView.source = emojipacks.WithTelegram(a.settings.emojiView.source, files.ChannelFile)
	}
	a.settings.emojiView.applied = func() {
		applyFonts(a.preferences.Global().Fonts, a.emojiPacks)
		w.Invalidate()
	}
	a.settings.journal.get = func() preferences.Journal { return a.visibility().Journal }
	a.settings.journal.set = func(j preferences.Journal) { a.changeVisibility(func(v *preferences.Visibility) { v.Journal = j }) }
	a.settings.keep = func() preferences.Keep { return a.visibility().Keep }
	a.settings.setKeep = func(k preferences.Keep) {
		a.changeVisibility(func(v *preferences.Visibility) { v.Keep = k })
	}
	a.settings.translation = &translationSettings{
		get: func() preferences.Translation { return a.preferences.Global().Translation },
		set: a.preferences.SetTranslation,
		premium: func() bool {
			ps, ok := a.store.(model.PremiumSource)
			return ok && ps.Premium().Active
		},
		device: func() bool { return a.translate.device() },
		toast:  &a.settings.toast,
	}
	a.settings.notifyView.get = func() preferences.Notify { return a.preferences.Global().Notify }
	a.settings.notifyView.set = func(n preferences.Notify) {
		if err := services.Preferences.SetNotify(n); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.notifyView.ask = func() { notify.Ask(w.Invalidate) }
	a.settings.ghost = func() preferences.Ghost { return a.visibility().Ghost }
	a.settings.setGhost = func(g preferences.Ghost) {
		a.changeVisibility(func(v *preferences.Visibility) { v.Ghost = g })
	}
	a.settings.streamer = func() bool { return a.preferences.Global().StreamerMode }
	a.settings.setStreamer = func(on bool) {
		if err := services.Preferences.SetStreamerMode(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	if a.peerBadges != nil {
		a.stopBadges = a.peerBadges.Subscribe(w.Invalidate)
	}
	a.settings.premiumMark = a.layoutPremiumMark
	a.settings.hidePeerBadges = func() bool { return a.visibility().HidePeerBadges }
	a.settings.setHidePeerBadges = func(on bool) {
		a.changeVisibility(func(v *preferences.Visibility) { v.HidePeerBadges = on })
	}
	a.settings.calm = func() preferences.Calm { return a.visibility().Calm }
	a.settings.setCalm = func(c preferences.Calm) {
		a.changeVisibility(func(v *preferences.Visibility) { v.Calm = c })
	}
	a.settings.keepPeerBadges = func() (bool, bool) {
		v := a.visibility()
		return v.KeepPeerArrows, v.KeepPeerFaces
	}
	a.settings.setKeepPeerBadges = func(arrows, faces bool) {
		a.changeVisibility(func(v *preferences.Visibility) { v.KeepPeerArrows, v.KeepPeerFaces = arrows, faces })
	}
	a.settings.localPremium = func() model.LocalPremium { return a.localParts(a.accountID()) }
	a.settings.localPremiumOf = a.localParts
	a.settings.setLocalPremium = func(parts model.LocalPremium) {
		parts = parts.Consistent()
		was := a.settings.localPremium()
		if err := services.Preferences.SetLocalPremiumOf(a.accountID(), preferences.LocalPremium(parts)); err != nil {
			log.Printf("save settings: %v", err)
		}
		if local, ok := a.store.(model.LocalPremiumStore); ok {
			local.SetLocalPremium(parts)
		}
		if parts.AsksForChannel(was) && a.storageOffer != nil {
			a.storageOffer.Activated(w.Invalidate)
		}
		w.Invalidate()
	}
	if a.storageOffer != nil {
		// Without a channel there is nothing to sync, and ticking it asks again.
		a.storageOffer.declined = func() {
			parts := a.settings.localPremium()
			parts.Sync = false
			a.settings.setLocalPremium(parts)
		}
		a.storageOffer.again = func() {
			parts := a.settings.localPremium()
			parts.Sync = true
			a.settings.setLocalPremium(parts)
		}
	}
	a.settings.premiumMedia = func() bool { return a.preferences.PremiumMediaOf(a.accountID()) }
	a.settings.setPremiumMedia = func(on bool) {
		if err := services.Preferences.SetPremiumMediaOf(a.accountID(), on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.confirmations = func() (bool, bool) {
		g := a.preferences.Global()
		return g.ConfirmSticker, g.ConfirmGIF
	}
	a.settings.setConfirmations = func(sticker, gif bool) {
		if err := services.Preferences.SetConfirmations(sticker, gif); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.input = func() (bool, bool) {
		g := a.preferences.Global()
		return g.ManualFocus, g.PickerOnClick
	}
	a.settings.setInput = func(manualFocus, pickerOnClick bool) {
		if err := services.Preferences.SetComposerInput(manualFocus, pickerOnClick); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.silentAsVideo = func() bool { return a.preferences.Global().SilentVideoAsVideo }
	a.settings.setSilentAsVideo = func(on bool) {
		if err := services.Preferences.SetSilentVideoAsVideo(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.autoRead = func() preferences.AutoRead { return a.preferences.Global().AutoRead }
	a.settings.setAutoRead = func(r preferences.AutoRead) {
		if err := services.Preferences.SetAutoRead(r); err != nil {
			log.Printf("save settings: %v", err)
		}
		a.window.Invalidate()
	}
	a.settings.autoReadBlocked = func() bool { return !a.visibility().Ghost.Tells().Online }
	a.settings.deleteEffect = func() preferences.DeleteEffect { return a.preferences.Global().DeleteEffect }
	a.settings.setDeleteEffect = func(effect preferences.DeleteEffect) {
		if err := services.Preferences.SetDeleteEffect(effect); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.composerStyle = a.composerStyle
	a.settings.setComposerStyle = func(style preferences.ComposerStyle) {
		if err := services.Preferences.SetComposer(style); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.systemAccent = func() bool { return a.preferences.Global().SystemAccent }
	a.settings.setSystemAccent = func(on bool) {
		if err := services.Preferences.SetSystemAccent(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.systemAccentAvailable = func() bool {
		_, ok := a.window.Appearance.Accent()
		return ok
	}
	a.settings.neutralSurfaces = func() bool { return a.preferences.Global().NeutralSurfaces }
	a.settings.setNeutralSurfaces = func(on bool) {
		if err := services.Preferences.SetNeutralSurfaces(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.composerBlur = func() bool { return a.preferences.Global().ComposerBlur }
	a.settings.setComposerBlur = func(on bool) {
		if err := services.Preferences.SetComposerBlur(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.pauseInactive = func() bool { return a.preferences.Global().PauseInactive }
	a.settings.animationOptions = newAnimationOptions(a.preferences)
	a.settings.setPauseInactive = func(on bool) {
		if err := services.Preferences.SetPauseInactive(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.graphics.get = func() preferences.Graphics { return a.preferences.Global().Graphics }
	a.settings.graphics.set = func(g preferences.Graphics) {
		before := a.preferences.Global().Graphics
		if err := services.Preferences.SetGraphics(g); err != nil {
			log.Printf("save settings: %v", err)
		}
		ApplyGraphics(g)
		if graphicsChanged(before, g) {
			app.ResetGPUs()
		}
	}
	a.settings.windowBlur = func() bool { return a.preferences.Global().WindowBlur }
	a.settings.setWindowBlur = func(on bool) {
		if err := services.Preferences.SetWindowBlur(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.viewerBlur = func() bool { return a.preferences.Global().ViewerBlur }
	a.settings.setViewerBlur = func(on bool) {
		if err := services.Preferences.SetViewerBlur(on); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.windowTransparency = func() int { return a.preferences.Global().WindowTransparency }
	a.settings.setWindowTransparency = func(value int) {
		if err := services.Preferences.SetWindowTransparency(value); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.windowTransparencyAvailable = func() bool {
		return w.CanBeTransparent() || w.OwnBlurSupported()
	}
	a.settings.windowBlurOwn = func() bool { return a.preferences.Global().WindowBlurOwn }
	a.settings.setWindowBlurOwn = func(own bool) {
		if err := services.Preferences.SetWindowBlurOwn(own); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.windowOwnFrame = func() (own, forced bool) {
		forced = w.OwnFrameForced()
		return forced || a.preferences.Global().WindowOwnFrame, forced
	}
	a.settings.setWindowOwnFrame = func(own bool) {
		if err := services.Preferences.SetWindowOwnFrame(own); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.windowOwnFrameSupported = appwindow.OwnFrameSupported
	a.settings.windowColor.color = func() uint32 { return a.preferences.Global().WindowColor }
	a.settings.windowColor.setColor = func(argb uint32) {
		if err := services.Preferences.SetWindowColor(argb); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.windowColor.system = wallpaper.SystemWindowColor
	a.settings.windowColor.offered = appwindow.WindowColorOffered
	if appicon.Offered() {
		a.settings.appIcon.choice = func() string { return a.preferences.Global().AppIcon }
		a.settings.appIcon.choose = func(name string) {
			if err := services.Preferences.SetAppIcon(name); err != nil {
				log.Printf("save settings: %v", err)
			}
		}
	}
	a.settings.windowBlurChoice = func() bool {
		return w.OwnBlurSupported() && w.CompositorBlurs()
	}
	a.settings.overlays = func() preferences.Overlays { return a.preferences.Global().Overlays }
	a.settings.setOverlays = func(o preferences.Overlays) {
		if err := services.Preferences.SetOverlays(o); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.chats.overlays = a.overlayPrefs
	a.settings.decoders.stickers.chosen = func() string { return a.preferences.Global().StickerPlayer }
	a.settings.decoders.stickers.choose = func(value string) {
		if err := services.Preferences.SetStickerPlayer(settingrules.DecoderSetting(value)); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.decoders.audio.chosen = func() string { return a.preferences.Global().AudioPlayer }
	a.settings.decoders.audio.choose = func(value string) {
		if err := services.Preferences.SetAudioPlayer(value); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.decoders.video.chosen = func() string { return a.preferences.Global().VideoPlayer }
	a.settings.decoders.video.choose = func(value string) {
		if err := services.Preferences.SetVideoPlayer(value); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.decoders.animations.chosen = func() string { return a.preferences.Global().AnimationPlayer }
	a.settings.decoders.animations.choose = func(value string) {
		if err := services.Preferences.SetAnimationPlayer(value); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.decoders.program.custom = func() string { return a.preferences.Global().FFmpegPath }
	a.settings.decoders.program.save = func(path string) {
		if err := services.Preferences.SetFFmpegPath(path); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	a.settings.players.chosen = func() player.Kind { return a.preferences.Global().Player }
	a.settings.players.paths = func() map[player.Kind]string { return a.preferences.Global().PlayerPaths() }
	for kind, setting := range a.settings.players.programs {
		setting.save = func(path string) {
			if err := services.Preferences.SetPlayerPath(kind, path); err != nil {
				log.Printf("save settings: %v", err)
			}
			a.settings.players.refresh()
		}
	}
	a.settings.browser.custom = func() string { return a.preferences.Global().BrowserPath }
	a.settings.browser.save = func(path string) {
		if err := services.Preferences.SetBrowserPath(path); err != nil {
			log.Printf("save settings: %v", err)
		}
		// Videos play in this browser when there is no player: the choice
		// of the player is looked at again with it.
		miniapp.SetBrowser(path)
		a.settings.players.refresh()
	}
	miniapp.SetBrowser(global.BrowserPath)
	applyFonts(global.Fonts, a.emojiPacks)
	a.settings.players.choose = func(kind player.Kind) {
		if err := services.Preferences.SetPlayer(kind); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	if source, ok := store.(model.SessionsSource); ok {
		a.settings.sessions = newSessionsView(source, w.Invalidate)
		a.settings.sessions.toast = &a.settings.toast
		a.settings.sessions.private = a.private
	}
	a.sidebar.menus = a.menuPrefs
	a.chats.menu.menus = a.menuPrefs
	if a.chats.panel != nil {
		a.chats.panel.recent.menus = a.menuPrefs
	}
	a.settings.menus = newMenuSettings(a.menuPrefs, a.preferences.SetMenus, menuCatalogs, &a.settings.toast)
	a.security = a.settings.security
	if private, ok := store.(secretStore); ok {
		a.secrets = secretPage{store: private, invalidate: w.Invalidate, dirty: true}
	}
	if services.Security != nil {
		a.unsubscribe = append(a.unsubscribe, services.Security.Subscribe(w.Invalidate))
	}
	if source, ok := store.(model.ConversationStore); ok {
		a.themes = newChatThemeController(source, &a.images, w.Invalidate)
		a.themes.look = a.chatMode
		a.themes.loadWallpaper = services.Preferences.LoadWallpaper
		chats := a.settings.chats
		chats.chats = func() preferences.ChatLook { return a.preferences.Global().Chats }
		chats.setChats = services.Preferences.SetChats
		chats.look, chats.setLook = a.settings.lookView.look, a.settings.lookView.setLook
		chats.dark = a.dark
		chats.setDark = func(dark bool) {
			if dark {
				a.setThemeMode(themeDark)
			} else {
				a.setThemeMode(themeLight)
			}
		}
		chats.store = services.Preferences
		chats.wallpapers, _ = store.(model.WallpaperSource)
		chats.media = source
		chats.images = &a.images
		chats.thumbs = newWallpaperThumbs(source, w.Invalidate)
		a.info = newChatInfo(source, &a.images, w.Invalidate)
		a.info.themes = a.themes
		// The account's own profile is the same info, drawn as a page.
		a.profile.attach(newChatInfo(source, &a.images, w.Invalidate))
		a.info.hideWalletBalance = a.private
		a.info.page, a.info.me = a.profile, store.Me
		a.profile.info.hideWalletBalance = a.private
		a.avatars = newAvatarImages(source, w.Invalidate)
		a.cachedAvatars = newCachedAvatars(source, w.Invalidate)
		a.chats.avatar = a.layoutAvatar
		a.chats.previews = &previewMedia{media: chatmedia.NewPreviews(source, w.Invalidate), images: &a.images}
		a.chats.animate = func() bool { return a.window.Motion.AnimationsEnabled() }
		a.chats.activity, _ = source.(model.ActivitySource)
		a.chats.presence, _ = source.(model.PresenceSource)
		a.chats.stories, _ = source.(model.StorySource)
		a.chats.invalidate = w.Invalidate
		a.chats.openStories = func(p model.StoryPeer) { a.viewer.OpenStories(p.ID, p.Open) }
		a.viewer = newMediaViewer(source, &a.images, w.Invalidate)
		a.viewer.shortcuts = a.shortcutPrefs
		a.music = services.Music
		if a.music == nil {
			a.music, a.ownMusic = NewMusic(nil), true
		}
		a.mediaControls = services.MediaControls
		a.music.useMediaControls(a.mediaControls, a.windowLocked)
		a.history = a.newChatPage(source, store, w)
		downloader, _ := source.(model.Downloader)
		a.downloads = newDownloadsPage(downloader, w.Invalidate)
		a.downloads.files = func() *attachmentFiles { return a.attachments }
		a.downloads.media, a.downloads.images = chatmedia.New(source, w.Invalidate), &a.images
		// The Money section, when the store has the account's wallet.
		if wallet, ok := store.(model.WalletSection); ok {
			a.wallet = newWalletPage(wallet, store.Me, func(id int64) (model.Chat, bool) {
				for _, c := range store.Chats() {
					if c.ID == id {
						return c, true
					}
				}
				return model.Chat{}, false
			}, chatmedia.New(source, w.Invalidate), &a.images)
			a.wallet.avatar = a.layoutAvatar
			a.wallet.invalidate = w.Invalidate
			if profiles, ok := source.(model.PeerProfileSource); ok {
				page := &chatPage{source: source, images: &a.images, invalidate: w.Invalidate, linkSite: checkbox.NewCheckboxes([]string{"site"}, nil, nil),
					openSite: a.openTrustedSite, trustSite: a.trustSite, siteBrowser: a.siteBrowser}
				linker, _ := source.(model.UsernameLinker)
				a.wallet.names = func() collectibleHost {
					return collectibleHost{profiles: profiles, store: store, linker: linker, page: page, avatar: a.layoutAvatar, private: a.private,
						openPeer: func(c model.Chat) { a.openLinked(nil, c) }, invalidate: w.Invalidate}
				}
			}
		}
		if market, ok := store.(model.GiftMarket); ok {
			a.market = newGiftMarketPage(source, market, store.Me, &a.images, w.Invalidate)
			a.market.avatar, a.market.chats = a.layoutAvatar, store.Chats
			if sender, ok := store.(model.GiftSender); ok {
				a.market.taker = sender.GiftTaker
				a.market.askTaker = func(ctx context.Context, chat int64) (model.GiftTaker, error) {
					offer, err := sender.GiftOffer(ctx, chat)
					return offer.Taker, err
				}
			}
			if a.walletConfig().Available {
				a.market.openWallet = a.openWallet
			}
			a.market.page.openGiftPeer, a.market.page.avatar = a.openGiftPeer, a.layoutAvatar
			a.market.page.openSite, a.market.page.trustSite, a.market.page.siteBrowser = a.openTrustedSite, a.trustSite, a.siteBrowser
		}
		a.downloadMessages = make(chan downloadMessage, 1)
		a.playlists = make(chan model.Chat, 1)
		a.downloads.openMessage = a.openDownloaded
		a.viewer.play = func(gtx layout.Context, m model.Message, start time.Duration, l localization.Catalog) {
			a.history.playFromViewer(gtx, a.viewer, a.history.media, m, start, l)
		}
		a.configureViewer(a.viewer)
		// A window of the viewer's own draws the chats' avatars plainly:
		// these are of this window's.
		a.viewer.share.avatar = a.layoutAvatar
		if links, ok := source.(model.TelegramLinkSource); ok {
			a.usernames = make(chan usernameResult, 1)
			a.settings.about.openCommunity = func() { a.openUsername(links, community) }
			a.settings.openPremiumBot = func(bot string) {
				a.openUsername(links, bot)
			}
		}
		if senders, ok := source.(model.SenderChatSource); ok {
			a.senders = make(chan senderResult, 1)
			a.history.openSender = func(m model.Message) { a.openSender(senders, m, nil) }
		}
		a.history.openReturning = func(chat model.Chat) {
			if from, ok := a.selectedChat(); ok {
				a.openReturning(chat, from, nil)
			}
		}
		if source, ok := store.(model.CommunitySource); ok {
			a.history.communityOf = source.LinkedCommunity
		}
		a.statusClicked = a.info.openEmojiSet
		if _, ok := store.(model.CommentsStore); ok {
			a.history.openComments = a.openComments
			a.comments = a.newChatPage(source, store, w)
			a.comments.thread = true
		}
		if _, ok := store.(model.ForumSource); ok {
			a.forum = newForumPage()
			a.forum.open = a.openTopic
			a.forum.openAt = a.openTopicAt
			a.forum.emoji = a.layoutCustomEmoji
			a.forum.previews, a.forum.animate, a.forum.activity = a.chats.previews, a.chats.animate, a.chats.activity
			if a.comments == nil {
				a.comments = a.newChatPage(source, store, w)
				a.comments.thread = true
			}
		}
		// One player for the window: what plays goes on in another chat,
		// and in the comments.
		a.history.audio.plainBar.Store(global.MusicAppearance.PlainBar)
		a.tuneAudio(a.history.audio)
		a.history.audio.setOrder(repeatOf(global.MusicRepeat), global.MusicShuffle)
		a.history.audio.saveOrder = func(repeat musicRepeat, shuffle bool) {
			if err := services.Preferences.SetMusicOrder(repeatName(repeat), shuffle); err != nil {
				log.Printf("save music order: %v", err)
			}
		}
		a.history.audio.setTransitions(global.MusicAppearance.Transitions())
		if a.comments != nil {
			a.comments.audio = a.history.audio
			// The avatars in the comments and in a forum's topics open
			// their senders' chats too, which go back to them.
			if senders, ok := source.(model.SenderChatSource); ok {
				a.comments.openSender = func(m model.Message) { a.openSender(senders, m, a.thread) }
			}
		}
		showProfile := func(chat model.Chat) {
			if a.info != nil && a.info.manage != nil {
				// The page of the boosts, over the management that asked for
				// them: the channel under the profile keeps its edits.
				a.info.manage.profile(chat)
			} else if a.info != nil {
				a.info.OpenOver(chat, func() { a.OpenChat(chat.ID) })
			}
		}
		if stats, ok := store.(model.StatsStore); ok {
			a.stats = &channelStats{store: stats, invalidate: w.Invalidate, host: &statsHost{
				previews: previewMedia{media: chatmedia.NewPreviews(source, w.Invalidate), images: &a.images},
				history:  a.history, message: a.OpenMessage,
				story:   func(chat int64, id int) { a.viewer.OpenStory(chat, id) },
				profile: showProfile,
			}}
			a.history.stats = a.stats
		}
		if boosts, ok := store.(model.BoostStore); ok {
			a.boosts = newBoostDialogs(boosts, store, a.layoutAvatar, w.Invalidate)
			a.boosts.boost.subscribe = func(gtx layout.Context) {
				a.openSection(gtx, section{kind: sectionSettings})
				a.settings.show(settingsPremium)
				w.Invalidate()
			}
			a.boosts.page.profile = showProfile
			a.history.boosts = a.boosts
			a.info.askBoosts = a.boosts.ask
			if a.comments != nil {
				// The links of a thread boost too.
				a.comments.boosts = a.boosts
			}
		}
		if sender, ok := store.(model.GiftSender); ok {
			a.gifts = newGiftSend(source, sender, store.Me, &a.images, w.Invalidate)
			a.gifts.openChat = a.openGifted
			a.gifts.page.openSite, a.gifts.page.trustSite, a.gifts.page.siteBrowser = a.openTrustedSite, a.trustSite, a.siteBrowser
			// In the chat that opens, over its message field.
			a.gifts.toast = a.chats.toast.Show
			a.history.sendGift = func() {
				if c, ok := a.selectedChat(); ok {
					a.openGiftSend(c)
				}
			}
		}
		a.configureInfo(a.info, store)
		a.configureInfo(a.profile.info, store)
		a.music.attach(a)
		if services.OpenWindow != nil {
			a.openWindow = services.OpenWindow
			a.history.openMusic = a.openMusicWindow
			if !services.OneWindow {
				a.viewer.popout = a.openViewerWindow
			}
			a.history.openArticle = a.openArticleWindow
			a.history.openSourceWindow = a.openSourceWindow
			if a.comments != nil {
				a.comments.openMusic = a.openMusicWindow
				a.comments.openArticle = a.openArticleWindow
				a.comments.openSourceWindow = a.openSourceWindow
			}
		}
	}
	return a
}

// dressPage gives p, a page of ordinary chats or of a secret one, what is of
// the window and of the settings alone: how it looks, its players, its
// message field. Nothing here is told whose messages it shows.
func (a *App) dressPage(p *chatPage, w *appwindow.Window) {
	p.shortcuts = a.shortcutPrefs
	p.composer.shortcuts = a.shortcutPrefs
	p.composer.clipboardAttachment = w.ClipboardAttachment
	p.composer.menus = a.menuPrefs
	p.stickers.menus = a.menuPrefs
	p.frozen = a.frozen
	p.images = &a.images
	p.classic = func() bool { return a.composerStyle() == preferences.ComposerClassic }
	p.deleteEffect = func() preferences.DeleteEffect { return a.preferences.Global().DeleteEffect }
	p.blur = func() bool { return a.preferences.Global().ComposerBlur && w.Motion.AnimationsEnabled() }
	p.overlays = a.overlayPrefs
	p.player = a.settings.players.chosen
	p.playerPaths = a.settings.players.paths
	p.appearance = a.themes
	p.videoEngine = a.videoEngine
	p.openBoxFiles = func(media *boxMedia, chat int64, current model.Message, items []model.Message, closed func()) *mediaViewer {
		return a.openBoxFiles(p, media, chat, current, items, closed)
	}
	p.speech, p.translate = a.speech, a.translate
	if p.composer != nil {
		p.composer.speech = a.speech
	}
	p.releaseMemory, p.keepMemory = w.ReleaseMemoryLater, w.KeepMemory
	if p.media != nil {
		p.media.SetRelease(w.MemoryReleaser())
	}
	p.setTouch(&a.touch)
	if p.composer != nil {
		p.composer.confirmations = func() (bool, bool) {
			g := a.preferences.Global()
			return g.ConfirmSticker, g.ConfirmGIF
		}
		p.composer.input = func() (bool, bool) {
			g := a.preferences.Global()
			return g.ManualFocus, g.PickerOnClick
		}
		p.composer.control.window = &a.roundLayer
		p.composer.control.video = a.preferences.Global().RoundVideo
		p.composer.control.save = a.saveRecordMode
		p.composer.ffmpeg = func() string { return a.preferences.Global().FFmpegPath }
		p.composer.silentAsVideo = func() bool { return a.preferences.Global().SilentVideoAsVideo }
	}
}

// tuneAudio has v play as the settings say, and keep there what is changed
// while it plays.
func (a *App) tuneAudio(v *audioPlayer) {
	global := a.preferences.Global()
	v.setSpeeds(global.VoiceSpeed, global.MusicSpeed)
	v.saveSpeed = func(speed float64) {
		if err := a.preferences.SetVoiceSpeed(speed); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	v.saveMusicSpeed = func(speed float64) {
		if err := a.preferences.SetMusicSpeed(speed); err != nil {
			log.Printf("save music speed: %v", err)
		}
	}
	v.setVolume(float64(global.AudioVolume)/100, false)
	v.saveVolume = func(volume float64) {
		if err := a.preferences.SetAudioVolume(int(math.Round(volume * 100))); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
}

// newChatPage is a page of a chat's history, set up as every one in this
// window is.
func (a *App) newChatPage(source model.ConversationStore, store model.Store, w *appwindow.Window) *chatPage {
	p := newChatPage(source, w.Invalidate)
	if a.lentOut.following {
		p.composer.lent = a.lentOut
	}
	a.dressPage(p, w)
	// One player for the window: what plays goes on in another chat, and
	// in the comments; the account's, which goes on once it closes.
	p.audio, p.sharedAudio = a.music.player, true
	p.walletPrivate = a.private
	p.prefs, p.account = a.preferences, a.accountID
	p.canPlain = true
	if a.attachments == nil {
		a.attachments = newAttachmentFiles()
	}
	p.files = a.attachments
	if badges, ok := store.(model.PeerBadgesSource); ok {
		p.senderBadges = func(id int64, name string) (before, after layout.Widget) {
			b, ok := badges.PeerBadges(id)
			if !ok {
				return nil, nil
			}
			// A click on the status shows its set over the chat.
			return a.clickedBadges(b, name, senderBadgeSize, false, badgeClicks{openStatus: p.openStatusSet})
		}
	}
	p.openGiftPeer, p.me = a.openGiftPeer, store.Me
	p.menus = a.menuPrefs
	p.removeChat, p.blockUser = a.removal.open, a.askBlock
	p.undo, p.restricted = &a.undo, a.restrictionsGiven
	p.newsMembershipChanged = a.news.lists[model.NewsAdded].reset
	p.chats = a.folderDialogs
	p.forwarding.folders = store.Folders
	p.setPlayer = a.settings.players.choose
	p.audioExternal = func() bool { return !pagevideo.Supported && a.preferences.Global().AudioPlayer == "external" }
	p.avatar = a.layoutAvatar
	p.forwarding.navigate = a.openForwarded
	if a.avatars != nil {
		p.quietAvatars = a.avatars.media.SetQuiet
	}
	// A chat a link, a mention or the audio bar opens goes back to the one
	// it was opened from, as the chat of a group member does.
	p.openChat = func(chat model.Chat, post model.MessageID) {
		a.openFromHere(chatPick{ID: chat.ID, Chat: &chat, Message: post})
		a.window.Invalidate()
	}
	p.openFolder = a.openInviteFolder
	if p == a.history || a.history == nil {
		p.journalVisible = func() bool { return !a.outOfSight && !a.mediaLocked && a.section.showsChats() }
		p.journalPrefs = a.visibility
		p.showJournal = func(id model.MessageID) {
			chat := p.chat
			p.journal.close()
			a.openFromHere(chatPick{ID: chat, Message: id})
		}
	}
	p.editGroupPack = func(emoji bool) {
		c, ok := a.selectedChat()
		if !ok || c.Kind != model.KindGroup || a.info == nil || p.chat != c.ID && !p.topic {
			return
		}
		a.info.Open(c)
		a.info.openManagement()
		if m := a.info.manage; m != nil {
			m.openPack = m.groupStickers
			if emoji {
				m.openPack = m.groupEmoji
			}
		}
	}
	p.newEditsPage = func(source model.ConversationStore) *chatPage { return a.newEditsPage(p, source, store, w) }
	p.newPinnedPage = func() *chatPage { return a.newPinnedPage(p, source, store, w) }
	p.openAudio = func(m model.Message) {
		// What plays among the versions of a message is of that message.
		m = m.Original()
		a.openFromHere(chatPick{ID: m.Key.ChatID, Message: m.Key.MessageID})
		a.window.Invalidate()
	}
	p.openPlaylist = a.openPlaylist
	p.tileViewer = a.viewer
	p.reactNews = func(m model.Message, r model.Reaction) { a.news.toggleReaction(a, m, r) }
	p.searchNewsTag = a.news.searchTag
	p.openPhoto = func(m model.Message) {
		if a.section.kind == sectionNews && p == a.history {
			a.news.reportNewsEvent(a, m, "open_media", "photo")
			a.news.openMedia(a.viewer, m, -1)
			return
		}
		if p.queue != nil || p.templates != nil {
			a.viewer.OpenQueue(p.chat, m, p.viewerItems(), -1)
			return
		}
		a.viewer.Open(p.chat, m, p.viewerItems())
	}
	p.openVideo = func(m model.Message, at time.Duration) {
		if a.section.kind == sectionNews && p == a.history {
			a.news.reportNewsEvent(a, m, "open_media", "video")
			a.news.openMedia(a.viewer, m, at)
			return
		}
		if p.queue != nil || p.templates != nil {
			a.viewer.OpenQueue(p.chat, m, p.viewerItems(), at)
			return
		}
		a.viewer.OpenVideo(p.chat, m, p.viewerItems(), at)
	}
	p.openAlone = func(m model.Message) { a.viewer.OpenAlone(p.chat, m) }
	p.openStory = func(m model.Message) { a.viewer.OpenChatStories(p.chat, m, p.viewerItems()) }
	p.openStoryOf = func(story model.StoryRef) { a.viewer.OpenStory(story.Peer, story.ID) }
	p.openGIF = func(m model.Message) {
		if a.section.kind == sectionNews && p == a.history {
			a.news.reportNewsEvent(a, m, "open_media", "gif")
			a.news.openMedia(a.viewer, m, -1)
			return
		}
		if p.queue != nil || p.templates != nil {
			a.viewer.OpenQueue(p.chat, m, p.viewerItems(), -1)
			return
		}
		a.viewer.OpenGIF(p.chat, m, p.viewerItems())
	}
	p.previewInline = a.viewer.openInline
	p.openRounds = func(m model.Message) {
		var known []model.Message
		if p.chat == m.Key.ChatID {
			known = p.messages
		}
		a.viewer.OpenRounds(m, known)
	}
	formula.SetRelease(w.MemoryReleaser())
	p.openWebApp = a.launchWebApp
	p.startInline = a.startInline
	p.switchInline = a.switchInline
	p.openViaBot = a.openViaBot
	p.inlineOrigin = a.inlineOrigin
	p.openInlineAudio = a.openInlineAudio
	p.openNewsSite = a.openNewsSite
	p.openSite = a.openTrustedSite
	p.trustSite = a.trustSite
	p.siteBrowser = a.siteBrowser
	p.addFilter = func(pattern preferences.FilterPattern) {
		a.changeVisibility(func(v *preferences.Visibility) {
			v.Filters.Patterns = append(slices.Clone(v.Filters.Patterns), pattern)
			v.Filters.Enabled = true
		})
	}
	return p
}

// newEditsPage is the page of the edits of p's messages, which its links, its
// avatars and its media open as p's do.
func (a *App) newEditsPage(p *chatPage, source model.ConversationStore, store model.Store, w *appwindow.Window) *chatPage {
	e := a.newChatPage(source, store, w)
	// The versions of a message are in bubbles, whoever wrote it, as Telegram
	// Desktop's journal of a chat's admins is.
	e.canPlain = false
	if p.openSender != nil {
		e.openSender = func(m model.Message) { p.openSender(m.Original()) }
	}
	e.openMusic, e.openArticle, e.openSourceWindow = p.openMusic, p.openArticle, p.openSourceWindow
	// The next version is no next song.
	e.audioList = func() []model.Message { return nil }
	return e
}

// newPinnedPage is the page of the list of p's pinned messages, which opens
// what p does.
func (a *App) newPinnedPage(p *chatPage, source model.ConversationStore, store model.Store, w *appwindow.Window) *chatPage {
	e := a.newChatPage(source, store, w)
	// Nothing is written here.
	e.composer = nil
	e.openSender, e.openReturning, e.openComments = p.openSender, p.openReturning, p.openComments
	e.openMusic, e.openArticle, e.openSourceWindow = p.openMusic, p.openArticle, p.openSourceWindow
	e.sendGift, e.boosts = p.sendGift, p.boosts
	return e
}

// chatPages are the pages of chats the window has: the chat's, its comments'
// or topic's, and the histories of edits open over them.
func (a *App) chatPages() []*chatPage {
	var out []*chatPage
	for _, p := range []*chatPage{a.history, a.comments, a.secrets.page} {
		if p == nil {
			continue
		}
		for ; p != nil; p = p.pageOver() {
			out = append(out, p)
		}
	}
	return out
}

// editsOver is the page the history of edits is open over where it is seen,
// nil for none.
func (a *App) editsOver() *chatPage {
	p := a.history
	switch {
	case a.thread != nil && (a.thread.news || a.section.showsChats()):
		p = a.comments
	case !a.section.showsChats():
		return nil
	}
	if p == nil || p.top() == p {
		return nil
	}
	for p.pageOver().pageOver() != nil {
		p = p.pageOver()
	}
	return p
}

// messageFilter is the filter the settings ask for, compiled again only
// when they change.
func (a *App) messageFilter() *filters.Filter {
	f := a.visibility().Filters
	if a.filter == nil || !a.filter.Same(f) {
		a.filter = filters.Compile(f)
	}
	return a.filter
}

// Close releases process-wide subscriptions when this window closes.
func (a *App) Close() {
	a.undo.close()
	a.speech.close()
	a.translate.close()
	if a.chats != nil {
		a.chats.selection.reset()
	}
	a.secrets.clear()
	a.closeJournal()
	for i := range a.mediaLeases {
		a.mediaLeases[i].drop()
	}
	if a.settings != nil {
		a.settings.usage.leave()
	}
	a.news.close(a)
	if a.wallet != nil {
		a.wallet.dismissOverlays()
	}
	if a.sharedFolders.stopPoll != nil {
		a.sharedFolders.stopPoll()
	}
	if a.sharedFolders.dialog.stop != nil {
		a.sharedFolders.dialog.stop()
	}
	if a.folderMenu.stop != nil {
		a.folderMenu.stop()
	}
	if a.stopBadges != nil {
		a.stopBadges()
	}
	if a.settings != nil && a.settings.cloudPrivacy != nil {
		a.settings.cloudPrivacy.leave()
	}
	if a.settings != nil && a.settings.shortcuts != nil {
		a.settings.shortcuts.Close()
	}
	a.closeMiniApps()
	// What plays, and the music window, go on without this window when
	// the account's session keeps them; a player of the window's own stops.
	if a.music != nil {
		a.music.detach(a)
		if a.ownMusic {
			a.music.Close()
		}
	}
	a.viewerWindows.closeAll()
	a.articleWindows.closeAll()
	if a.history != nil {
		a.history.composer.keepDraft(a.history.chat)
	}
	if a.avatars != nil {
		a.avatars.media.Close()
	}
	if a.cachedAvatars != nil {
		a.cachedAvatars.media.Close()
	}
	if a.stats != nil {
		a.stats.dismiss()
		a.stats.host.previews.media.Close()
	}
	if a.boosts != nil {
		a.boosts.dismiss()
	}
	if a.gifts != nil {
		a.gifts.dismiss()
		a.gifts.page.media.Close()
	}
	if a.market != nil {
		a.market.leave()
		a.market.page.media.Close()
	}
	if a.chats != nil && a.chats.previews != nil {
		a.chats.previews.media.Close()
	}
	if a.info != nil {
		a.info.Destroy()
	}
	if a.profile != nil && a.profile.info != nil {
		a.profile.info.Destroy()
	}
	if a.themes != nil {
		a.themes.Close()
	}
	if a.settings != nil && a.settings.chats.thumbs != nil {
		a.settings.chats.thumbs.Close()
	}
	if a.boxViewer != nil {
		a.boxViewer.Destroy()
	}
	if a.viewer != nil {
		a.viewer.Destroy()
	}
	if a.history != nil {
		a.history.Close()
	}
	if a.comments != nil {
		a.comments.Close()
	}
	if a.attachments != nil {
		a.attachments.Close()
	}
	a.releaseHistories()
	if a.downloads != nil && a.downloads.media != nil {
		a.downloads.media.Close()
	}
	for _, unsubscribe := range a.unsubscribe {
		unsubscribe()
	}
}

// RequireLogin makes the window show the sign-in of l until it is done, and
// the messenger after that.
func (a *App) RequireLogin(l *login.Login) {
	a.signIn = newLoginPage(l, a.security, a.window.Invalidate)
	a.signIn.corner = &loginCorner{
		mode:        func() themeMode { return themeMode(a.preferences.Global().Theme) },
		setMode:     a.setThemeMode,
		language:    func() string { return a.preferences.Global().Language },
		setLanguage: a.setLanguage,
		proxy:       newProxyDialog(a.proxies),
		leave:       a.leaveSignIn,
	}
	if a.importTData != nil {
		a.signIn.corner.tdata = newTDataImport(a.importTData, a.window.Invalidate)
	}
}

// signingIn reports whether the sign-in window is what to show.
func (a *App) signingIn() bool {
	if a.signIn != nil && a.signIn.done() {
		a.signIn = nil
	}
	return a.signIn != nil
}

func (a *App) setThemeMode(mode themeMode) {
	if err := a.preferences.SetTheme(preferences.Theme(mode)); err != nil {
		log.Printf("save settings: %v", err)
	}
}

func (a *App) setLanguage(language string) {
	if err := a.preferences.SetLanguage(language); err != nil {
		log.Printf("save settings: %v", err)
	}
}

// catalog is the language's texts, with Telegram's pack for it when one
// is loaded; the store loads it.
func (a *App) catalog() localization.Catalog {
	language := a.preferences.Global().Language
	if source, ok := a.store.(interface{ RequestLanguagePack(string) }); ok {
		source.RequestLanguagePack(language)
	}
	return localization.For(language)
}

// Locale lets appwindow expose the selected language to Gio's text shaper and
// accessibility semantics on the very next frame.
func (a *App) Locale() system.Locale { return WindowLocale(a.catalog()) }

// WindowLocale is the locale of a window in the language: its code and
// the direction its text runs in.
func WindowLocale(l localization.Catalog) system.Locale {
	direction := system.LTR
	if l.RTL() {
		direction = system.RTL
	}
	return system.Locale{Language: string(l.Language()), Direction: direction}
}

// private reports whether visual privacy mode is on.
func (a *App) private() bool { return a.preferences.Global().VisualPrivacy }

func (a *App) chatArchiveEnabled() bool { return a.visibility().ChatArchive }

func (a *App) composerStyle() preferences.ComposerStyle { return a.preferences.Global().Composer }

func (a *App) themeMode() themeMode { return themeMode(a.preferences.Global().Theme) }

// dark reports whether the dark theme is in use: picked by the user, or
// followed from the system in auto mode.
func (a *App) dark() bool {
	switch a.themeMode() {
	case themeDark:
		return true
	case themeLight:
		return false
	}
	return a.window.Appearance.Scheme() == appearance.Dark
}

// Theme implements appwindow.Content.
func (a *App) Theme(gtx layout.Context) *token.Theme {
	a.takeThemesBack()
	// Themes keep the fonts they were made with.
	if v := defaults.FontsVersion(); v != a.themeFonts {
		a.themeFonts, a.darkTheme, a.lightTheme = v, nil, nil
	}
	if colors := (appColors{a.accent(), a.preferences.Global().NeutralSurfaces}); colors != a.themeColors {
		a.themeColors, a.darkTheme, a.lightTheme = colors, nil, nil
	}
	dark := a.dark()
	current, other := &a.lightTheme, a.darkTheme
	if dark {
		current, other = &a.darkTheme, a.lightTheme
	}
	if *current == nil {
		*current = defaults.NewTheme(gtx, a.themeColors.scheme(dark))
		if other != nil {
			// The fonts are the same: loaded for each theme, they were in
			// memory twice once the theme had changed.
			(*current).TextShaper = other.TextShaper
		}
	}
	theme := *current
	a.syncPageWindows(dark)
	a.window.SetFrameDark(dark)
	a.window.SetFrameColor(a.edgeColor(theme.Scheme))
	a.window.SetTheme(hostTheme(a.themeMode()))
	return theme
}

// edgeColor is the color at the window's edges: the surface, or what the
// screens that take the whole window over (sign-in, both locks) are filled
// with.
func (a *App) edgeColor(sc *token.Scheme) color.NRGBA {
	if a.dataLocked() || a.windowLocked != nil && a.windowLocked.Load() || a.signingIn() || a.lentOut.Shown() {
		return sc.SurfaceContainerLow.AsNRGBA()
	}
	return sc.Surface.Color.AsNRGBA()
}

// dataLocked reports whether the local data waits for the master password.
func (a *App) dataLocked() bool {
	if a.security == nil || a.security.manager == nil {
		return false
	}
	state := a.security.manager.State()
	return state.Enabled && !state.Unlocked
}

// accent returns the system's accent color when the application's colors
// follow it, else transparent.
func (a *App) accent() color.NRGBA {
	prefs := a.preferences.Global()
	if !prefs.SystemAccent {
		return color.NRGBA{}
	}
	// Windows 7 without Aero has the color of the windows the settings
	// chose, as the glass does.
	if c := prefs.WindowColor; c != 0 && appwindow.WindowColorOffered() {
		return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
	}
	c, _ := a.window.Appearance.Accent()
	return c
}

// defaultAppAccent is the seed for the messenger's light and dark schemes.
var defaultAppAccent = color.NRGBA{R: 61, G: 174, B: 233, A: 255}

// appColors holds the optional system accent and neutral surfaces preference.
type appColors struct {
	accent  color.NRGBA
	neutral bool
}

// scheme derives the palette from the active accent for the selected theme.
func (c appColors) scheme(dark bool) *token.Scheme {
	seed := c.accent
	if seed.A == 0 {
		seed = defaultAppAccent
	}
	if c.neutral {
		return schemes.SchemeFromSeedNeutral(seed, dark)
	}
	return schemes.SchemeFromSeed(seed, dark)
}

// hostTheme is the theme the host draws its own windows in, the panic's.
func hostTheme(mode themeMode) appwindow.Theme {
	switch mode {
	case themeLight:
		return appwindow.ThemeLight
	case themeDark:
		return appwindow.ThemeDark
	}
	return appwindow.ThemeAuto
}

// Update implements appwindow.Content.
func (a *App) Update(gtx layout.Context) {
	if a.windowLocked != nil && a.windowLocked.Load() {
		a.secrets.clear()
	}
	if a.quitShortcut(gtx) {
		return
	}
	a.updateWindowEffects()
	if locked := a.windowLocked != nil && a.windowLocked.Load(); locked != a.mediaLocked {
		// The media controls show nothing of a locked account.
		a.mediaLocked = locked
		a.mediaControls.poke()
	}
	if a.windowLocked != nil && a.windowLocked.Load() &&
		(a.security == nil || a.security.manager == nil || !a.security.manager.Enabled()) {
		a.windowLocked.Store(false)
		a.lastInput = gtx.Now
		a.restoreAccountTitle()
	}
	if a.security != nil && a.security.manager != nil {
		state := a.security.manager.State()
		if state.Enabled && !state.Unlocked {
			// First-use migration temporarily shows the encryption progress
			// screen. Return to the confirmation once the form finishes.
			if !(state.Encrypting && a.secrets.screen == "setup" && a.secrets.setup.running) {
				a.secrets.clear()
			}
			if a.wallet != nil {
				a.wallet.dismissOverlays()
			}
			a.security.UpdateUnlock(gtx)
			if !a.security.manager.State().Unlocked {
				return
			}
		}
	}
	if a.updateVisualLock(gtx) {
		a.secrets.clear()
		if a.wallet != nil {
			a.wallet.dismissOverlays()
		}
		return
	}
	if a.signingIn() {
		a.signIn.Update(gtx, a.catalog())
		return
	}
	if a.lentOut.Shown() {
		a.lentOut.Update(gtx)
		return
	}
	a.lentOut.updateBar(gtx)
	// What follows reads the account's cache, as Layout does: nothing of it
	// while the cache is compacted.
	if a.compacting() {
		return
	}
	if a.panel.modal.Shown() {
		// It is over all else, and takes the keys: of the shortcuts too, which
		// close it.
		a.panel.update(gtx, a)
		a.shortcutEvents(gtx)
	}
	if a.secrets.prompting() && a.openChat.Load() != nil {
		// What asks to be opened, a notification clicked say, comes before
		// the prompt over the window.
		a.secrets.leave()
	}
	if a.secrets.update(a, gtx) {
		return
	}
	if v := a.secrets.viewer; v != nil && v.blocksInput() {
		return
	}
	if d := a.inline.dialog; d != nil {
		d.picker.modal.Update(gtx, d.picker.busy)
		gtx = gtx.Disabled()
	}
	if a.dialogOver() {
		gtx = gtx.Disabled()
	}
	a.sessionEnded.Update(gtx, a.store)
	a.connectionFailed.Update(gtx, a.store)
	a.settings.emojiView.drain()
	if a.emojiOffer != nil {
		a.emojiOffer.Update(gtx, a.settings.emojiView, a.chats.toast.Show, a.catalog(), a.window.Invalidate)
	}
	if a.registrationOffer != nil {
		a.registrationOffer.Update(gtx, a.chats.toast.Show, a.catalog(), a.window.Invalidate)
	}
	if a.storageOffer != nil {
		a.storageOffer.Update(gtx, a.chats.toast.Show, a.catalog(), a.window.Invalidate)
	}
	if a.notifyOffer != nil {
		busy := a.emojiOffer != nil && a.emojiOffer.modal.Shown() ||
			a.registrationOffer != nil && a.registrationOffer.modal.Shown() ||
			a.storageOffer != nil && a.storageOffer.modal.Shown()
		a.notifyOffer.Update(gtx, a.settings.notifyView, busy)
	}
	tellSendFailure(a.store, a.chats.toast.Show, a.catalog())
	a.takeMusicAction(gtx)
	a.watchWalletDappRequests(gtx)
	a.frozen.Update(gtx)
	a.updateDiskFull(gtx)
	if id := a.requestedFolder.Swap(0); id != 0 {
		a.openSection(gtx, folderSection(id, false))
	}
	if pick := a.openChat.Swap(nil); pick != nil {
		a.open(*pick)
	}
	a.followGroup()
	select {
	case r := <-a.usernames:
		a.takeUsername(r)
	default:
	}
	select {
	case r := <-a.senders:
		a.takeSender(r)
	default:
	}
	a.takeGiftPeer()
	select {
	case r := <-a.downloadMessages:
		a.takeDownloadMessage(r)
	default:
	}
	select {
	case chat := <-a.playlists:
		if a.info != nil {
			a.openPlaylistOf(chat)
		}
	default:
	}
	a.updateReturn(gtx)
	if a.secrets.inChat() {
		a.shownChat.Store(a.secrets.chat.ID)
	} else {
		a.shownChat.Store(a.selected)
	}
	a.shortcutEvents(gtx)
	folders := a.store.Folders()
	if t := a.chats.tags; t != nil {
		if err := t.prune(); err != nil {
			log.Printf("folder tag colors: %v", err)
		}
	}
	a.sharedFolders.watch(gtx, a, folders)
	if !a.sharedFolders.dialog.modal.Shown() {
		a.folderMenu.update(gtx, a, folders)
	}
	if chat := a.newFolderFor; chat != 0 {
		a.newFolderFor = 0
		a.createFolderWith(gtx, chat)
	}
	if a.section.kind == sectionArchive && !a.chatArchiveEnabled() {
		a.openSection(gtx, section{kind: sectionAll})
	} else if a.section.folder != 0 && !slices.ContainsFunc(folders, func(f model.Folder) bool { return f.ID == a.section.folder }) {
		if a.section.kind == sectionArchive {
			a.openSection(gtx, section{kind: sectionArchive})
		} else {
			a.section = section{kind: sectionAll}
		}
	}
	if a.beforeSearch.kind == sectionArchive && !a.chatArchiveEnabled() {
		a.beforeSearch = section{kind: sectionAll}
	}
	a.overlay.Update(gtx)
	a.overlayUpdated = true
	if a.compact {
		if a.menu.Clicked(gtx) {
			a.drawer.open(a.overlay, a.layoutDrawer)
		}
		if id, ok := a.folderBar.Update(gtx, folders); ok {
			a.openNavigation(gtx, folderSection(id, false))
		}
	} else {
		a.drawer.close()
		ev := a.sidebar.Update(gtx, folders)
		if ev.toggleTheme {
			a.toggleTheme()
		}
		if ev.toggleGhost {
			a.toggleGhost()
		}
		if ev.section != nil {
			a.openNavigation(gtx, *ev.section)
		}
	}
	// The profile can arrive after the Saved Messages button was pressed.
	if a.section.kind == sectionSaved && a.selected == 0 {
		a.selected = a.savedChat()
	}
	if a.section.showsChats() {
		if sec, ok := a.chats.archiveDestination(gtx, a.section); ok {
			a.openSection(gtx, sec)
		}
		if pick, ok := a.chats.Update(gtx, a.section, a.catalog()); ok {
			if pick.Community {
				a.openCommunity(pick.ID)
			} else {
				if a.chats.holdsKeyboard(gtx) {
					// The chat's message field takes the keyboard.
					gtx.Execute(key.FocusCmd{})
				}
				a.open(pick)
			}
		}
	}
	a.news.interests.poll(a)
	a.news.pollSettings(a)
	if a.section.kind == sectionNews {
		if a.newsAvailable() {
			a.news.update(gtx, a)
		} else {
			a.news.close(a)
			a.news = newsPage{}
			a.openSection(gtx, section{kind: sectionAll})
		}
	}
	if a.section.kind == sectionProfile {
		a.profile.Update(gtx, a.store.Me(), a.window.Invalidate)
	} else if a.profile != nil {
		a.profile.close()
	}
	if a.section.kind == sectionSettings {
		global := a.preferences.Global()
		a.settings.Update(gtx, themeMode(global.Theme), global.Language)
	}
	if a.section.kind == sectionJournal {
		if !a.visibility().Journal.Sidebar {
			a.openSection(gtx, section{kind: sectionAll})
		} else if a.journal != nil {
			a.journal.update(gtx, a)
		}
	}
	if a.section.kind != sectionJournal && a.journal != nil {
		a.closeJournal()
	}
	if a.section.kind == sectionDownloads && a.downloads != nil {
		a.downloads.Update(gtx, a.catalog())
	}
	if a.market != nil && a.section.kind == sectionMarket {
		a.market.Update(gtx, a.catalog())
	}
	if a.wallet != nil {
		if a.section.kind == sectionMoney {
			a.wallet.Update(gtx, a.catalog(), a.private())
		} else {
			a.wallet.dismissOverlays()
		}
	}
}

// chatMode is the look the settings give every chat in the theme of dark.
func (a *App) chatMode(dark bool) preferences.ChatMode {
	c := a.preferences.Global().Chats
	if dark {
		return c.Night
	}
	return c.Day
}

// toggleTheme switches to the other theme for good.
func (a *App) toggleTheme() {
	if a.dark() {
		a.setThemeMode(themeLight)
	} else {
		a.setThemeMode(themeDark)
	}
}

// toggleGhost turns Ghost Mode on or off, as its switch in the settings, and
// says so: the menu it was chosen in closes, and nothing else shows it.
func (a *App) toggleGhost() {
	on := !a.visibility().Ghost.On
	a.changeVisibility(func(v *preferences.Visibility) { v.Ghost.On = on })
	text := "ghost.turned_off"
	if on {
		text = "ghost.turned_on"
	}
	a.toast.Show(a.catalog().T(text))
}

// withWalletEntry drops the Wallet row when the account is not offered one.
func (a *App) withWalletEntry(entries []drawerEntry) []drawerEntry {
	if a.walletConfig().Available {
		return entries
	}
	return slices.DeleteFunc(entries, func(e drawerEntry) bool { return e.key.section.kind == sectionMoney })
}

// walletConfig reports whether Telegram Wallet is available for the account.
func (a *App) walletConfig() model.WalletConfig {
	if w, ok := a.store.(model.WalletSource); ok {
		return w.Wallet()
	}
	return model.WalletConfig{}
}

// openWallet opens the Money section of the account's wallet, or the Wallet
// Mini App where the store has no wallet of its own.
func (a *App) openWallet(gtx layout.Context) {
	cfg := a.walletConfig()
	if !cfg.Available {
		return
	}
	if a.wallet != nil {
		a.wallet.source.WalletRefresh()
		a.openSection(gtx, section{kind: sectionMoney})
		return
	}
	a.launchWebApp(gtx, nil, model.WebViewRequest{
		Kind:        model.WebViewMain,
		BotUsername: cfg.BotUsername,
	}, a.catalog().T("nav.wallet"))
}

// layoutDrawer is the content of the drawer overlay item.
func (a *App) layoutDrawer(gtx layout.Context) layout.Dimensions {
	slots := a.navigationSlots()
	entries := navigationEntries(slots, a.store.Folders(), a.secrets.counted(a.folderDialogs()), a.section.kind == sectionArchive, a.catalog())
	entries = a.withWalletEntry(entries)
	if key, ok := a.drawer.Update(gtx, entries); ok {
		if key.theme {
			a.toggleTheme()
		} else if key.ghost {
			a.toggleGhost()
		} else {
			a.openNavigation(gtx, key.section)
		}
		a.drawer.close()
	}
	return a.drawer.Layout(gtx, entries, a.section, a.store.Me(), a.layoutAvatar, a.private())
}

func (a *App) navigationSlots() []drawerEntry {
	slots := navigationSlots(a.dark(), a.visibility().Ghost.On, a.catalog())
	if !a.visibility().Journal.Sidebar {
		slots = slices.DeleteFunc(slots, func(e drawerEntry) bool { return e.key.section.kind == sectionJournal })
	}
	if a.market == nil || !a.market.store.GiftMarketTerms().Available {
		slots = slices.DeleteFunc(slots, func(e drawerEntry) bool { return e.key.section.kind == sectionMarket })
	}
	if !a.newsAvailable() {
		slots = slices.DeleteFunc(slots, func(e drawerEntry) bool { return e.key.section.kind == sectionNews })
	} else if source, ok := a.store.(model.NewsSource); ok {
		if unread := source.NewsUnread(); unread > 0 {
			for i := range slots {
				if slots[i].key.section.kind == sectionNews {
					slots[i].unread = unread
				}
			}
		}
	}
	return arrangeMenu(a.menuPrefs, menuSidebar, slots, navigationID)
}

// openNavigation keeps the current chat scope when picking a folder.
func (a *App) openNavigation(gtx layout.Context, sec section) {
	if sec.kind == sectionMoney {
		a.openWallet(gtx)
		return
	}
	if sec.kind == sectionAll || sec.kind == sectionFolder {
		sec = folderSection(sec.folder, a.section.kind == sectionArchive)
	}
	a.openSection(gtx, sec)
}

func (a *App) openSection(gtx layout.Context, sec section) {
	if a.secrets.inChat() && sec.kind != sectionAll {
		a.secrets.leave()
	}
	if !sec.showsChats() {
		a.cancelRecordings()
	}
	if sec.kind == sectionArchive && !a.chatArchiveEnabled() {
		return
	}
	if a.chats != nil {
		a.chats.menu.close()
		if a.section != sec {
			a.chats.selection.reset()
		}
	}
	if a.section.kind == sectionSettings && a.settings != nil && a.settings.section == settingsFolders && a.settings.folders != nil && a.settings.folders.draft {
		a.settings.folders.leaveDraft(gtx, a.catalog(), func(current layout.Context) { a.openSection(current, sec) })
		return
	}
	if a.section.kind == sectionSettings && sec.kind != sectionSearch && a.settings != nil {
		a.settings.usage.leave()
	}
	if a.section.kind == sectionSettings && sec.kind != sectionSearch && a.settings.cloudPrivacy != nil {
		a.settings.cloudPrivacy.leave()
	}
	if a.settings != nil && a.settings.shortcuts != nil {
		a.settings.shortcuts.Close()
		a.settings.shortcuts.signature = ""
	}
	if sec.kind == sectionSearch {
		if a.section.kind == sectionSearch {
			if a.oneColumn && a.chatOpen() {
				// The search is under the chat it found.
				a.leaveChat()
				a.chats.search.Focus(gtx)
				return
			}
			a.closeSearch()
			return
		}
		a.beforeSearch = a.section
	}
	if a.oneColumn && sec.showsChats() && sec.kind != sectionSaved {
		// The list asked for is under the chat.
		a.leaveChat()
	}
	if a.chats != nil && sec != a.section && (sec.kind == sectionArchive || a.section.kind == sectionArchive) {
		a.chats.list.Position = layout.Position{}
	}
	if sec.kind != sectionMoney && a.wallet != nil {
		a.wallet.dismissOverlays()
	}
	if a.section.kind == sectionMarket && sec.kind != sectionMarket {
		a.market.leave()
	}
	if a.section.kind == sectionNews && sec.kind != sectionNews {
		a.news.preview = holdPreview{}
		a.news.menuOpen = false
		a.news.actionPost = nil
		a.news.actionMenu = contextMenu{}
		a.news.menu = contextMenu{}
	}
	a.section = sec
	switch sec.kind {
	case sectionSaved:
		a.selected = a.savedChat()
	case sectionSearch:
		a.chats.search.Focus(gtx)
	case sectionSettings:
		a.settings.open()
	case sectionProfile:
		a.profile.open(a.store.Me())
	case sectionDownloads:
		if a.downloads != nil {
			a.downloads.open()
		}
	case sectionMarket:
		if a.market != nil {
			a.market.open()
		}
	}
}

// closeSearch leaves search for the section it was opened from, as it was
// left: the open chat and the settings page stay as they are.
func (a *App) closeSearch() {
	a.chats.search.SetText("")
	a.section = a.beforeSearch
}

// savedChat returns the account's own chat even before it has a dialog row.
func (a *App) savedChat() int64 { return savedChatOf(a.store) }

func (a *App) folderDialogs() []model.Chat { return model.DialogsOf(a.store) }

func (a *App) selectedChat() (model.Chat, bool) {
	for _, c := range a.folderDialogs() {
		if c.ID == a.selected {
			c.Title = a.catalog().ChatTitle(c)
			return c, true
		}
	}
	if me := a.store.Me(); me.ID != 0 && a.selected == me.ID {
		return model.Chat{ID: me.ID, Kind: model.KindSaved, Title: a.catalog().T("nav.saved")}, true
	}
	if a.selected != 0 && a.found.ID == a.selected {
		// A chat picked from the search is kept as it was found; what the
		// store has heard of its marks since is newer.
		if source, ok := a.store.(model.PeerBadgesSource); ok {
			if badges, ok := source.PeerBadges(a.found.ID); ok {
				a.found.Badges = badges
			}
		}
		return a.found, true
	}
	return model.Chat{}, false
}

// open opens the chat picked in the chat list, at the message picked when a
// search found one.
func (a *App) cancelRecordings() {
	for _, p := range a.chatPages() {
		if p.composer != nil {
			p.composer.cancelRecording()
		}
	}
}

func (a *App) open(pick chatPick) {
	if model.IsSecretDialog(pick.ID) {
		// Notification clicks can arrive before the first local snapshot.
		for _, d := range a.secrets.dialogs {
			if d.ID == pick.ID {
				a.secrets.open(d.Chat, d.state, "chat")
				return
			}
		}
		if a.secrets.enabled && (a.secrets.results != nil || !a.secrets.provisioned) {
			a.openChat.CompareAndSwap(nil, &pick)
		}
		return
	}
	if a.secrets.inChat() {
		a.secrets.leave()
	}
	if a.history != nil {
		// Over the same chat too: its message is what is asked for.
		a.history.closeEdits()
	}
	if a.selected != pick.ID {
		a.cancelRecordings()
	}
	if pick.End {
		if a.thread != nil && !a.thread.news {
			a.closeComments()
		}
		if a.info != nil {
			a.info.Close()
		}
		if a.history != nil {
			a.history.openEnd = pick.ID
		}
	}
	if !a.section.showsChats() {
		a.section = section{kind: sectionAll}
	}
	a.selected = pick.ID
	if pick.Chat != nil {
		a.found = *pick.Chat
	} else if c, ok := chatByID(a.folderDialogs(), pick.ID); ok && c.Kind == model.KindCommunity {
		// Shown apart, a community has no row: its page stays open.
		c.Collapsed = false
		a.found = c
	}
	if a.section.kind == sectionSaved && pick.ID != a.savedChat() {
		a.section = section{kind: sectionAll}
	}
	if pick.Message != 0 && a.history != nil {
		a.history.openAt(pick.ID, pick.Message)
		a.history.tint.expandTranscript = pick.Transcript
	}
}

func (a *App) openInviteFolder(id int64) {
	a.requestedFolder.Store(id)
	a.window.Invalidate()
}

// openForwarded may be called from another window's goroutine.
func (a *App) openForwarded(chat model.Chat) {
	a.openChat.Store(&chatPick{ID: chat.ID, Chat: &chat, End: true})
	a.window.PerformLater(system.ActionRaise)
	a.window.Invalidate()
}

// openGiftSend opens the dialog that sends a gift to chat.
func (a *App) openGiftSend(chat model.Chat) {
	if a.gifts == nil || a.gifts.shown() {
		return
	}
	if t := a.gifts.store.GiftTaker(chat.ID); t.Known && (!t.Offered || t.TakesNothing()) {
		key := "gift_send.refused"
		if chat.Kind == model.KindChannel {
			key = "gift_send.refused_channel"
		}
		a.chats.toast.Show(a.catalog().T(key))
		return
	}
	a.gifts.open(chat)
	a.window.Invalidate()
}

// openGifted opens chat at its end, where the gift sent to it is.
func (a *App) openGifted(chat model.Chat) {
	a.openChat.Store(&chatPick{ID: chat.ID, Chat: &chat, End: true})
	a.window.Invalidate()
}

// The private viewer follows the same input and animation passes as the
// ordinary one. Look it up again after layout, which can expire its photo.
func (a *App) chatViewers() [2]*mediaViewer {
	viewers := [2]*mediaViewer{a.viewer}
	if a.secrets.inChat() {
		viewers[1] = a.secrets.viewer
	}
	return viewers
}

// Layout implements appwindow.Content.
func (a *App) Layout(gtx layout.Context) {
	if src, ok := a.store.(model.MediaActivitySource); ok {
		defer a.trackMedia(src.MediaActivity())
	}
	pages := [...]*chatPage{a.history, a.comments}
	for _, p := range pages {
		if p != nil && p.composer != nil {
			p.composer.control.visible = false
		}
	}
	transparent, _ := a.window.Translucency()
	a.layoutAwayApp(&gtx)
	a.layoutWindow(gtx, transparent)
	// A hidden history no longer gets frames to check its chat and permissions.
	for _, p := range pages {
		if p != nil && p.composer != nil && !p.composer.control.visible {
			p.composer.cancelRecording()
		}
	}
	a.panics = 0
}

// layoutWindow paints the main window using the transparency granted by the backend.
func (a *App) layoutWindow(gtx layout.Context, transparent bool) {
	if info := app.GPUInfo(); info != a.gpuInfo {
		a.gpuInfo = info
		rememberVulkan(a.preferences, info, app.VulkanDriver(), app.VulkanDevices, app.ResetGPUs)
	}
	// A window that tried Vulkan again, chosen in the settings, may fail
	// with the GPU drawing with OpenGL as before.
	if failed := app.CurrentGraphics().VulkanFailed; failed != a.vulkanFailed {
		a.vulkanFailed = failed
		rememberVulkanFailed(a.preferences, failed)
	}
	if !a.softwareChecked && app.SoftwareRendered() {
		a.softwareChecked = true
		// The rasterizer takes much of the CPU the decoders of stickers and
		// sound need: their operations are allowed longer.
		sandbox.SetSoftwareRendered(true)
		if err := a.preferences.DefaultMotionOff(); err != nil {
			log.Printf("save settings: %v", err)
		}
		if err := a.preferences.DefaultVideoExternal(); err != nil {
			log.Printf("save settings: %v", err)
		}
		// Its graphics card, if it shows one, decodes no video: the GIFs
		// are not tried on it.
		if err := a.preferences.DefaultGIFsSoftware(); err != nil {
			log.Printf("save settings: %v", err)
		}
	}
	if a.window.OwnBlur() && a.preferences.Global().WindowTransparency > 0 {
		// The window blurs by itself: the blurred wallpaper is under the
		// surfaces, as the desktop is under those of a transparent window.
		transparent = a.window.LayoutDesktop(gtx, scheme(gtx).Surface.Color.AsNRGBA(), float32(a.preferences.Global().WindowTransparency)/100)
	}
	withWindowSurfaceOpacity(gtx, a.preferences.Global().WindowTransparency, transparent)
	withLook(gtx, a.keptLook(gtx))
	withCalm(gtx, a.visibility().Calm)
	withFrameNumber(gtx, &a.frame)
	withShadowIntensity(gtx, a.preferences.Global().Overlays.Shadow)
	if trace := diagnostics.From(gtx.Values); trace != nil && trace.Recorder.Due(trace.Window, "cache-gauges", time.Second) {
		defer func() {
			r := trace.Recorder
			r.Gauge(trace.Window, "image-textures", len(a.images.entries), 0)
			if a.history != nil {
				count, bytes := a.history.media.Stats()
				r.Gauge(trace.Window, "media.frames", count, bytes)
				r.Gauge(trace.Window, "history.row-state", len(a.history.rows), 0)
			}
			if a.avatars != nil {
				count, bytes := a.avatars.media.Stats()
				r.Gauge(trace.Window, "avatar.frames", count, bytes)
			}
			if a.viewer != nil {
				count, bytes := a.viewer.full.Stats()
				r.Gauge(trace.Window, "viewer.frames", count, bytes)
				count, bytes = a.viewer.thumbs.Stats()
				r.Gauge(trace.Window, "viewer.thumbnails", count, bytes)
			}
		}()
	}
	decoderPrefs := a.preferences.Global()
	paused := decoderPrefs.PauseInactive && !a.focused
	withEffects(gtx, &a.effects, paused)
	configureSystemDecoding(decoderPrefs)
	configureMedia := func(m *chatmedia.Manager) {
		m.ConfigureDecoders(stickersInSandbox(decoderPrefs.StickerPlayer), decoderPrefs.AnimationPlayer == "wasm", decoderPrefs.FFmpegPath)
		m.SetHardware(hardwareVideoFor(decoderPrefs.Graphics))
		m.SetPaused(paused)
	}
	if a.info != nil {
		configureMedia(a.info.renderer.media)
	}
	if a.profile != nil && a.profile.info != nil {
		configureMedia(a.profile.info.renderer.media)
	}
	a.images.BeginFrame()
	defer a.images.EndFrame()
	if a.avatars != nil {
		configureMedia(a.avatars.media)
		defer mediaFrame(gtx, a.avatars.media)()
	}
	if a.cachedAvatars != nil {
		defer mediaFrame(gtx, a.cachedAvatars.media)()
	}
	if a.chats != nil && a.chats.previews != nil {
		configureMedia(a.chats.previews.media)
		defer mediaFrame(gtx, a.chats.previews.media)()
	}
	if a.history != nil {
		if gtx.Values != nil {
			gtx.Values[folderMediaKey] = a.history
		}
		configureMedia(a.history.media)
		defer mediaFrame(gtx, a.history.media)()
	}
	if a.comments != nil {
		configureMedia(a.comments.media)
		defer mediaFrame(gtx, a.comments.media)()
	}
	for _, p := range a.chatPages() {
		if p.secret != nil {
			configureMedia(p.media)
		}
		if p.overChat != nil {
			configureMedia(p.media)
			defer mediaFrame(gtx, p.media)()
		}
		if preview := p.forwarding.preview.page; preview != nil {
			configureMedia(preview.media) // its frame is the dialog's
		}
	}
	if a.gifts.shown() {
		configureMedia(a.gifts.page.media)
		defer mediaFrame(gtx, a.gifts.page.media)()
	}
	if a.market != nil && a.section.kind == sectionMarket {
		configureMedia(a.market.page.media)
		defer mediaFrame(gtx, a.market.page.media)()
	}
	if a.section.kind != sectionNews && a.thread != nil && a.thread.news {
		if a.news.panelOpen {
			a.comments.save(true)
			a.news.savedDiscussion = a.thread
		}
		a.closeComments()
	}
	// A site the news feed hosts beside itself is shown only there: away
	// from the feed it is hidden until the feed is back.
	if a.section.kind != sectionNews {
		a.news.hideSite()
		a.news.slide.forget()
	}
	// The comments belong to the channel they were opened over.
	if a.thread != nil && !a.thread.news && a.thread.from != a.selected {
		a.closeComments()
	}

	// Each main surface paints its own background; an opaque root would
	// hide the desktop behind every translucent surface.
	opaqueBackground := func() { fillRect(gtx, scheme(gtx).Background.Color, gtx.Constraints.Max) }
	if !transparent || a.preferences.Global().WindowTransparency == 0 {
		opaqueBackground()
	}
	if a.dataLocked() {
		a.slide.forget()
		a.news.slide.forget()
		opaqueBackground()
		a.security.UnlockLayout(gtx, a.catalog())
		return
	}
	if a.windowLocked != nil && a.windowLocked.Load() {
		a.slide.forget()
		a.news.slide.forget()
		opaqueBackground()
		a.visualLock.Layout(gtx, a.catalog())
		return
	}
	if a.signingIn() {
		opaqueBackground()
		a.signIn.Layout(gtx, a.catalog(), a.private())
		return
	}
	if a.lentOut.Shown() {
		opaqueBackground()
		a.lentOut.Layout(gtx, a.catalog())
		return
	}
	// Before anything that reads the account's cache: while it is
	// compacted, the first read would hang the window.
	if a.compacting() {
		opaqueBackground()
		a.compaction.Layout(gtx, a.catalog())
		return
	}
	if a.secrets.screen != "" && !a.secrets.inChat() {
		a.news.hideSite()
		a.slide.forget()
		a.drop = fileDrop{}
		pagevideo.Cover(gtx, true)
		a.window.SetCaptureExcluded(a.preferences.Global().StreamerMode)
		a.secrets.layout(gtx, a.catalog())
		return
	}
	a.tellGhost()
	a.autoRead.update(gtx, a)
	if a.thread != nil {
		a.updateMiniApps(gtx, a.comments, a.catalog())
	} else {
		a.updateMiniApps(gtx, a.history, a.catalog())
	}
	a.updateInlineActions()
	inlineGtx := gtx
	if a.inline.dialog != nil || a.dialogOver() {
		gtx = gtx.Disabled()
	}
	a.window.SetCaptureExcluded(a.preferences.Global().StreamerMode)
	// Leaving can remove the selected dialog before its history is laid out.
	// Drain the completed operation even when the right pane is now empty.
	a.history.updateMembership(a.selected, a.catalog())
	a.undo.update(inlineGtx)
	a.updateChatDialogs(gtx)
	a.chats.selection.drain(&a.chats.toast, a.catalog())
	a.history.filter = a.messageFilter()
	if a.comments != nil {
		a.comments.filter = a.history.filter
	}
	if a.history.communityBadge.Clicked(gtx) && a.history.communityOf != nil {
		if c, ok := a.selectedChat(); ok {
			if id := a.history.communityOf(c.ID); id != 0 {
				a.openCommunity(id)
			}
		}
	}
	animate := a.window.Motion.AnimationsEnabled()
	trackTiles := animate && wdk.AnimationAllowed(gtx, wdk.AnimationViewerAttachment)
	if trackTiles {
		for _, v := range a.chatViewers() {
			if v != nil {
				v.openPointer.update(gtx)
			}
		}
	}
	if a.viewer != nil && a.history.headAvatar.Clicked(gtx) {
		if c, ok := a.selectedChat(); ok {
			if openHeadAvatar(a.viewer, a.history, c) {
				a.animateAvatarOpening(gtx, &a.history.headAvatar, c, animate)
			}
		}
	}
	if a.viewer != nil && a.forum != nil && a.forum.avatar.Clicked(gtx) {
		if c, ok := a.selectedChat(); ok && a.viewer.OpenProfile(c.ID) {
			a.animateAvatarOpening(gtx, &a.forum.avatar, c, animate)
		}
	}
	if a.recentFor != 0 {
		if a.selected != a.recentFor {
			a.recentFor = 0
		} else if a.history.chat == a.recentFor {
			a.recentFor = 0
			a.history.openJournal()
		}
	}
	if a.info != nil && (a.history.header.Clicked(gtx) || a.history.takeInfoAsked() || a.forum != nil && a.forum.header.Clicked(gtx)) {
		if c, ok := a.selectedChat(); ok {
			a.info.Open(c)
			if a.history.manageShown {
				a.info.openManagement()
			} else if a.history.themeShown {
				a.info.OpenTheme()
			}
		}
		a.history.themeShown, a.history.manageShown = false, false
	}
	overlayGtx := gtx
	for _, v := range a.chatViewers() {
		if v != nil {
			v.updateOpening(gtx, animate)
			v.updateClosingInput(gtx)
		}
	}
	privateViewer := a.secrets.viewer != nil && a.secrets.viewer.open
	if privateViewer || a.info != nil && a.info.visible {
		gtx = gtx.Disabled()
	}
	// What takes all of the window lies on a shade over the rest: the videos
	// the page plays stand still there.
	shaded := privateViewer || a.viewer != nil && a.viewer.open || a.boxViewer != nil || a.history.top().holdsPreview() || a.comments.top().holdsPreview()
	pagevideo.Cover(overlayGtx, shaded || a.info != nil && a.info.visible)
	// The window's toast, when toasts blur, blurs all that is drawn under
	// it: recorded while it is drawn, as a chat's rows are for its overlays.
	overlays := a.overlayPrefs()
	var under op.MacroOp
	if overlays.toasts {
		under = op.Record(gtx.Ops)
	}
	// The chat list's menu, drawn over the window, blurs all of it.
	var underMenu op.MacroOp
	if overlays.menus {
		underMenu = op.Record(gtx.Ops)
	}
	size := gtx.Constraints.Max
	folders := a.store.Folders()
	chats := a.folderDialogs()
	sc := scheme(gtx)

	sidebarPx := gtx.Dp(sidebarWidth)
	column := func(x, y, width, height int, w layout.Widget) {
		cgtx := gtx
		cgtx.Constraints = layout.Exact(image.Pt(max(width, 0), max(height, 0)))
		offset(cgtx, image.Pt(x, y), w)
	}
	toDp := func(px int) unit.Dp { return unit.Dp(float32(px) / gtx.Metric.PxPerDp) }

	// The sidebar needs room for itself, the list and the page across,
	// and for all its buttons down.
	a.compact = toDp(size.X) < sidebarWidth+listMinWidth+pageMinWidth
	a.oneColumn = fitsOneColumn(toDp(size.X))
	x := 0
	if !a.compact {
		slots := a.navigationSlots()
		entries := navigationEntries(slots, folders, a.secrets.counted(chats), a.section.kind == sectionArchive, a.catalog())
		shown, overflow := splitSidebarEntries(a.withWalletEntry(entries))
		a.compact = toDp(size.Y) < sidebarNeededHeight(len(shown), len(overflow) > 0)
		if !a.compact {
			column(0, 0, sidebarPx, size.Y, func(gtx layout.Context) layout.Dimensions {
				return a.sidebar.Layout(gtx, a.section, shown, overflow, a.catalog())
			})
			x = sidebarPx
		}
	}
	if a.compact {
		a.sidebar.shown, a.sidebar.overflow = nil, nil
	}

	var listAt image.Point
	newsIndex := a.section.kind == sectionNews && !a.oneColumn && size.X-x >= gtx.Dp(listNarrowWidth+pageMinWidth)+gtx.Dp(1)+gtx.Dp(newsColumnGap)
	a.news.indexShown = newsIndex
	hasList := a.section.showsChats() || newsIndex
	// In one column the list and the chat take turns.
	listShown := hasList && !(a.oneColumn && a.chatOpen())
	if !listShown || newsIndex {
		a.chats.selection.reset()
	}
	pageShown := !(a.oneColumn && hasList && listShown)
	diskTold := false
	if hasList && !listShown && a.chats.menu.open {
		a.chats.menu.close()
	}
	if listShown {
		available := toDp(size.X - x)
		if newsIndex {
			available -= newsColumnGap
		}
		width, narrow := listWidth(a.listRequest, available)
		listPx := gtx.Dp(width)
		top := 0
		if a.oneColumn {
			listPx, narrow = size.X, false
			// The bar of what plays, which the page draws otherwise.
			if a.history != nil {
				top = a.history.audioBarSize(gtx)
			}
		} else if edge, ok := a.splitter.Update(gtx, x+listPx); ok {
			a.listRequest = toDp(edge - x)
			width, narrow = listWidth(a.listRequest, available)
			listPx = gtx.Dp(width)
		}
		if a.compact {
			bar := gtx.Dp(compactBarHeight)
			column(x, top, listPx, bar, func(gtx layout.Context) layout.Dimensions {
				return a.layoutCompactBar(gtx, folders, chats, narrow || newsIndex)
			})
			top += bar
		}
		if !newsIndex && a.frozen.Told() && !narrow {
			bar := gtx.Dp(56)
			column(x, top, listPx, bar, func(gtx layout.Context) layout.Dimensions {
				return a.frozen.layoutBar(gtx, a.catalog())
			})
			top += bar
		}
		if !newsIndex && !narrow && a.lentOut.following {
			bar := gtx.Dp(lentBarHeight)
			column(x, top, listPx, bar, func(gtx layout.Context) layout.Dimensions {
				return a.lentOut.layoutBar(gtx, a.catalog())
			})
			top += bar
		}
		if !newsIndex && !narrow && a.diskFull() {
			bar := gtx.Dp(diskFullBarHeight)
			column(x, top, listPx, bar, func(gtx layout.Context) layout.Dimensions {
				return a.disk.Layout(gtx, a.catalog())
			})
			top += bar
			diskTold = true
		}
		if a.section.folder != 0 && a.sharedFolders.watching.ID == a.section.folder && len(a.sharedFolders.offer) > 0 {
			h := min(gtx.Dp(48), max(0, size.Y-top))
			column(x, top, listPx, h, func(gtx layout.Context) layout.Dimensions {
				return a.sharedFolders.bannerLayout(gtx, narrow, a.catalog())
			})
			top += h
		}
		listAt = image.Pt(x, top)
		column(x, top, listPx, size.Y-top, func(gtx layout.Context) layout.Dimensions {
			if newsIndex {
				return a.news.layoutIndex(gtx, a, narrow)
			}
			a.chats.secrets = &a.secrets
			return a.chats.Layout(gtx, a.section, folders, chats, a.selected, narrow, a.catalog())
		})
		x += listPx
		if !a.oneColumn {
			column(x, 0, gtx.Dp(1), size.Y, func(gtx layout.Context) layout.Dimensions {
				fillRect(gtx, sc.OutlineVariant, gtx.Constraints.Max)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
			x += gtx.Dp(1)
		}
	}
	a.tellDiskFull(diskTold)

	splitterX := x
	if newsIndex {
		gap := gtx.Dp(newsColumnGap)
		column(x, 0, gap, size.Y, func(gtx layout.Context) layout.Dimensions {
			fillRect(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
		x += gap
	}

	// Before the page, which shows the chat list's toast in this frame.
	a.relayListToast()
	undoPage := a.toastPage()
	if !pageShown {
		undoPage = nil
	}
	a.toast.raise = 0
	if undoPage != nil {
		// The page's toasts show over the one that undoes.
		undoPage.toast.raise = a.undo.height()
	} else {
		a.toast.raise = a.undo.height()
	}
	pageTop := 0
	if a.compact && !hasList {
		// Without the chat list, the menu button gets a bar over the page.
		pageTop = gtx.Dp(compactBarHeight)
		column(x, 0, size.X-x, pageTop, func(gtx layout.Context) layout.Dimensions {
			fillWindowSurface(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max)
			a.layoutMenuButton(gtx)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
	}
	// The page is where files dragged over the window are dropped, when it
	// is a chat that takes them.
	a.drop.page, a.drop.area, a.drop.metric = nil, image.Rect(x, pageTop, size.X, size.Y), gtx.Metric
	// The page begins below the audio bar when one plays, as withAudioBar
	// lays it out: what the news feed places over the page, its site
	// panel, is in the window's own coordinates.
	audio := 0
	if a.history != nil {
		audio = a.history.audioBarSize(gtx)
	}
	a.pageOrigin = image.Pt(x, pageTop+audio)
	a.roundLayer = recordingLayer{}
	if pageShown {
		column(x, pageTop, size.X-x, size.Y-pageTop, a.layoutPage)
	} else {
		a.slide.forget()
	}
	if !pageShown && audio > 0 {
		// Over the list, which its volume and tooltips reach over.
		column(0, 0, size.X, size.Y, func(gtx layout.Context) layout.Dimensions {
			a.history.layoutAudioBar(gtx, a.catalog(), true)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
	}

	// The splitter goes last so that it takes the pointer over the columns.
	if hasList && !a.oneColumn {
		a.splitter.Layout(gtx, splitterX, size.Y)
	}
	var menuBackdrop *blurBackdrop
	if overlays.menus {
		call := underMenu.Stop()
		call.Add(gtx.Ops)
		menuBackdrop = newBackdrop(call, overlays.opacity)
	}
	if a.section.showsChats() && listShown {
		a.chats.layoutMenu(gtx, listAt, menuBackdrop, a.catalog())
	}
	a.sidebar.layoutMore(gtx, a.section, menuBackdrop)
	a.folderMenu.layout(gtx, menuBackdrop, a.catalog())
	a.sharedFolders.layout(gtx, a, a.catalog())
	a.drop.layout(gtx, a.catalog())
	a.roundLayer.draw(gtx)
	if !a.overlayUpdated {
		// A window locked or signing in returns from Update before the
		// overlay's: it has to be updated once before it is drawn.
		a.overlay.Update(gtx)
		a.overlayUpdated = true
	}
	a.overlay.Layout(gtx)
	pagevideo.Cover(overlayGtx, shaded)
	if a.info != nil {
		// The wallet card view blurs the window behind the info, as the
		// menus do: the page's recording, to which the info adds its own.
		a.info.pageBackdrop = menuBackdrop
		infoGtx := overlayGtx
		if a.viewer != nil && a.viewer.blocksInput() {
			// Escape belongs to the viewer over the info dialog.
			infoGtx = infoGtx.Disabled()
		}
		a.info.Layout(infoGtx, a.catalog(), animate)
	}
	pagevideo.Cover(overlayGtx, false)
	asked, viewerGtx := a.playerAskedOver(), overlayGtx
	if asked != nil {
		viewerGtx = viewerGtx.Disabled()
	}
	for _, v := range a.chatViewers() {
		if v == nil {
			continue
		}
		if trackTiles {
			trackViewerRelease(overlayGtx, &v.openPointer, size)
		}
		v.Layout(viewerGtx, a.catalog(), animate)
		if v == a.secrets.viewer && v.open {
			a.secrets.viewerTimer(viewerGtx, animate)
		}
	}
	a.layoutBoxViewer(viewerGtx)
	if asked != nil {
		a.layoutPlayerChoice(overlayGtx, asked)
	}
	// An emoji, a sticker or a GIF held, over everything, taking nothing.
	for _, p := range a.chatPages() {
		p.layoutHoldPreview(overlayGtx)
	}
	if a.chats.panel != nil {
		a.chats.panel.recent.layoutConfirm(overlayGtx, a.catalog())
	}
	if a.section.kind == sectionNews {
		if a.history.link != "" {
			a.history.linkDialog(overlayGtx, a.catalog())
		}
		a.history.tgLinkDialog(overlayGtx, a.catalog())
		if a.history.playerChoice.viewer == nil {
			a.history.playerDialog(overlayGtx, a.catalog())
		}
		a.history.stickers.layout(overlayGtx, a.history, a.catalog())
		a.history.forwardDialog(overlayGtx, a.catalog())
		a.news.interests.layout(overlayGtx, a)
		a.news.layoutSettings(overlayGtx, a)
		a.news.layoutPreview(overlayGtx, a)
	}
	a.removal.layout(overlayGtx, a.catalog())
	a.chats.selection.layoutConfirm(overlayGtx, &a.chats.menu, a.catalog())
	a.secretRemoval.layout(overlayGtx, a.catalog())
	if a.blocking != nil {
		a.blocking.layout(overlayGtx, a.catalog())
	}
	a.settings.sessions.layoutDialog(overlayGtx, a.catalog())
	a.settings.chats.layoutDialog(overlayGtx, a.catalog())
	a.settings.translation.layoutDialog(overlayGtx, a.catalog())
	a.settings.deviceTranslation.layoutDialog(overlayGtx, a.catalog())
	a.translate.get.layout(overlayGtx, a.catalog())
	a.frozen.Layout(overlayGtx, a.catalog())
	a.sessionEnded.Layout(overlayGtx, a.catalog())
	a.connectionFailed.Layout(overlayGtx, a.catalog())
	if a.emojiOffer != nil {
		a.emojiOffer.Layout(overlayGtx, a.settings.emojiView, a.catalog())
	}
	if a.registrationOffer != nil {
		a.registrationOffer.Layout(overlayGtx, a.catalog())
	}
	if a.storageOffer != nil {
		a.storageOffer.Layout(overlayGtx, a.catalog())
	}
	if a.notifyOffer != nil {
		a.notifyOffer.Layout(overlayGtx, a.settings.notifyView, a.catalog())
	}
	a.gifts.layout(inlineGtx, a.catalog(), animate)
	a.market.layoutDialogs(inlineGtx, a.catalog(), animate)
	a.stats.layout(inlineGtx, a.catalog())
	a.boosts.layout(inlineGtx, a.catalog())
	if d := a.inline.dialog; d != nil {
		d.layout(inlineGtx, a, a.catalog())
	}
	a.panel.layout(inlineGtx, a, a.catalog())
	a.toast.bd = nil
	if overlays.toasts {
		call := under.Stop()
		call.Add(overlayGtx.Ops)
		a.toast.bd = newBackdrop(call, overlays.opacity)
	}
	a.toast.Layout(overlayGtx, image.Rectangle{Max: size})
	undoArea := image.Rectangle{Max: size}
	if undoPage != nil {
		undoArea = image.Rect(a.pageOrigin.X, pageTop, size.X, size.Y-undoPage.toastLift)
	}
	a.undo.layout(inlineGtx, undoArea, a.toast.bd)
	a.undo.shortcut(inlineGtx)
	a.updateBackKey(gtx)
}

// relayListToast moves what the chat list tells, and what tells through
// it, to the toast of the chat open, its comments' when they are, and to
// the window's when none is: at the bottom of the list, a long error had
// little room.
func (a *App) relayListToast() {
	text := a.chats.toast.Text()
	if text == "" {
		return
	}
	a.chats.toast.Hide()
	if t := a.pageToast(); t != nil {
		t.Show(text)
		return
	}
	a.toast.Show(text)
}

// pageToast is the toast of the chat page layoutPage draws, nil when it
// draws none.
func (a *App) pageToast() *toast {
	if p := a.toastPage(); p != nil {
		return &p.toast
	}
	return nil
}

// toastPage is the chat page layoutPage draws, nil when it draws none.
func (a *App) toastPage() *chatPage {
	if !a.section.showsChats() {
		return nil
	}
	if a.thread != nil && a.comments != nil {
		return a.comments.top()
	}
	if c, chat := a.selectedChat(); chat && !a.listPage(c) && a.history != nil {
		return a.history.top()
	}
	return nil
}

// layoutPage draws the page right of the chat list: a chat's, its
// comments, or a section's.
func (a *App) layoutPage(gtx layout.Context) layout.Dimensions {
	if a.secrets.inChat() {
		// A slide keeps the last page's drawing commands for replay.
		a.slide.forget()
		return a.secrets.layoutConversation(a, gtx, a.catalog(), a.window.Motion.AnimationsEnabled())
	}
	return a.slide.layout(gtx, a.pageOpen)
}

// pageOpen draws the page layoutPage slides, and tells which it is.
func (a *App) pageOpen(gtx layout.Context) pagePath {
	l := a.catalog()
	if a.section.showsChats() && a.thread != nil && !a.thread.news && a.thread.back.Clicked(gtx) {
		// Taken before the page is chosen: the channel is drawn in this
		// frame, not after an empty one.
		a.closeComments()
	}
	// Close before choosing the page: a forum returns directly to its
	// topic list without opening the unfiltered group history for a frame.
	if a.section.showsChats() && a.history != nil {
		if v := &a.history.welcome; v.open() && clickedAway(gtx, v.back) {
			v.close()
		}
	}
	c, chat := a.selectedChat()
	// Taken before the page is drawn: a click in it opens another, which
	// the next frame draws. The lists of chats all show the same pages.
	path := pagePath{section: a.section.kind}
	if a.section.showsChats() {
		path = pagePath{chat: a.selected, thread: a.thread}
	}
	// A chat's page and its comments draw the bar of what plays
	// themselves; the others get it here.
	switch {
	case a.section.showsChats() && a.thread != nil && !a.thread.news:
		if a.comments.takesFiles() {
			a.drop.page = a.comments
		}
		a.layoutComments(gtx, l)
		path.over = a.comments.over
		return path
	case a.section.showsChats() && chat && !a.listPage(c):
		if page := a.history.top(); page.takesFiles() {
			a.drop.page = page
		}
		layoutChatPage(gtx, c, l, a.viewerAvatar(&a.history.headAvatar), a.badges, a.returnButton(), func(gtx layout.Context) layout.Dimensions {
			if a.history != nil {
				return a.history.Layout(gtx, c, l, a.window.Motion.AnimationsEnabled())
			}
			return layoutEmptyPage(gtx, l)
		}, a.history)
		if a.history != nil {
			path.over = a.history.over
		}
		return path
	}
	a.withAudioBar(gtx, l, func(gtx layout.Context) layout.Dimensions {
		switch {
		case a.section.kind == sectionProfile:
			return a.profile.Layout(gtx, a.store.Me(), l, a.private(), a.window.Motion.AnimationsEnabled())
		case a.section.kind == sectionSettings:
			return a.settings.Layout(gtx, a.themeMode(), a.window.Appearance.Scheme(), a.dark(), l)
		case a.section.kind == sectionNews:
			return a.news.layout(gtx, a)
		case a.section.kind == sectionJournal:
			if a.journal == nil {
				a.openJournal()
			}
			if a.journal != nil {
				return a.journal.layout(gtx, a.layoutAvatar, l)
			}
			return layoutEmptyPage(gtx, l)
		case a.section.kind == sectionDownloads && a.downloads != nil:
			return a.downloads.Layout(gtx, l, a.window.Motion.AnimationsEnabled())
		case a.section.kind == sectionMarket && a.market != nil:
			return a.market.Layout(gtx, l, a.private(), a.window.Motion.AnimationsEnabled() && !a.market.dialogShown())
		case a.section.kind == sectionMoney && a.wallet != nil:
			return a.wallet.Layout(gtx, l, a.private())
		case chat && c.Kind == model.KindCommunity:
			return a.layoutCommunity(gtx, c, l)
		case chat:
			return a.layoutForum(gtx, c, l)
		}
		return layoutEmptyPage(gtx, l)
	})
	return path
}

// listPage reports whether c opens as a list in place of a history: a
// forum's topics, a community's chats.
func (a *App) listPage(c model.Chat) bool {
	return c.Forum && a.forum != nil && (a.history == nil || !a.history.welcome.open()) || c.Kind == model.KindCommunity
}

// withAudioBar draws the bar of what plays over a page that is not a chat's,
// which has its own, and the page under it.
func (a *App) withAudioBar(gtx layout.Context, l localization.Catalog, page layout.Widget) layout.Dimensions {
	h := 0
	if a.history != nil {
		h = a.history.audioBarSize(gtx)
	}
	if h == 0 {
		return page(gtx)
	}
	size := gtx.Constraints.Max
	body := gtx
	body.Constraints = layout.Exact(image.Pt(size.X, max(0, size.Y-h)))
	offset(body, image.Pt(0, h), page)
	a.history.layoutAudioBar(gtx, l, true)
	return layout.Dimensions{Size: size}
}

const compactBarHeight = unit.Dp(52)

// layoutMenuButton draws the menu button of a compact bar centered over the
// column of avatars, so that it stays in place when the chat list collapses,
// and returns where its right edge is.
func (a *App) layoutMenuButton(gtx layout.Context) int {
	size := gtx.Constraints.Max
	btnGtx := gtx
	btnGtx.Constraints = layout.Constraints{Max: size}
	macro := op.Record(gtx.Ops)
	dims := a.menu.LayoutIconOnly(btnGtx, a.catalog().T("nav.menu"), iconMenu)
	call := macro.Stop()
	center := gtx.Dp(chatAvatarInset) + gtx.Dp(chatAvatarSize)/2
	origin := image.Pt(center-dims.Size.X/2, (size.Y-dims.Size.Y)/2)
	offset(gtx, origin, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
	return origin.X + dims.Size.X
}

// layoutCompactBar draws the bar over the chat list when the sidebar is
// hidden: the menu button and, if there is room, the folders.
func (a *App) layoutCompactBar(gtx layout.Context, folders []model.Folder, chats []model.Chat, narrow bool) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	fillWindowSurface(gtx, sc.Surface.Color, size)
	menuWidth := a.layoutMenuButton(gtx) + gtx.Dp(4)
	if narrow {
		return layout.Dimensions{Size: size}
	}
	barGtx := gtx
	barGtx.Constraints = layout.Exact(image.Pt(max(size.X-menuWidth, 0), size.Y))
	offset(barGtx, image.Pt(menuWidth, 0), func(gtx layout.Context) layout.Dimensions {
		return a.folderBar.Layout(gtx, a.section, folders, a.secrets.counted(chats), a.catalog())
	})
	return layout.Dimensions{Size: size}
}

// SetNativeView is told of the window's native window and the height of its
// own frame over the content, for what the news feed hosts over its page:
// a web view, placed in the client area of the window. The view is the zero
// handle where the platform has none to give, or once the window is gone.
func (a *App) SetNativeView(view uintptr, caption int) {
	a.nativeView, a.nativeCaption = view, caption
	miniapp.SetHostView(view)
	if view == 0 {
		// The window is gone: its hosted web view cannot stay in it.
		a.news.closeSite()
	}
}

// SetSuspended is called on the UI goroutine. A hidden window stops its
// decoder workers and drops every decoded picture, so that the process can
// give the memory back while it keeps receiving updates; the pictures on
// screen are decoded again from the media cache when the window is shown.
func (a *App) SetSuspended(hidden bool) {
	if !hidden {
		return
	}
	// X11 and Wayland can report a minimized window as suspended while its
	// mode still says Windowed. Lock on either hidden-window signal.
	a.SetMinimized(true)
	a.cancelRecordings()
	if a.history != nil {
		a.history.save(true)
		// Hidden, the window may be closed for good: the field's text is
		// the chat's draft on the other devices meanwhile.
		a.history.composer.keepDraft(a.history.chat)
		a.history.media.Release()
	}
	if a.comments != nil {
		a.comments.media.Release()
	}
	if v := a.secrets.viewer; v != nil {
		v.Release()
	}
	for _, p := range a.chatPages() {
		if p.overChat != nil || p.secret != nil {
			p.media.Release()
		}
		if preview := p.forwarding.preview.page; preview != nil {
			preview.media.Release()
		}
	}
	if a.boxViewer != nil {
		a.boxViewer.Release()
	}
	if a.viewer != nil {
		a.viewer.Release()
	}
	if a.info != nil {
		a.info.Release()
	}
	if a.profile != nil && a.profile.info != nil {
		a.profile.info.Release()
	}
	if a.themes != nil {
		a.themes.Release()
	}
	if a.settings != nil && a.settings.chats.thumbs != nil {
		a.settings.chats.thumbs.Release()
	}
	if a.avatars != nil {
		a.avatars.media.Release()
	}
	if a.cachedAvatars != nil {
		a.cachedAvatars.media.Release()
	}
	if a.chats != nil && a.chats.previews != nil {
		a.chats.previews.media.Release()
	}
	if a.downloads != nil && a.downloads.media != nil {
		a.downloads.media.Release()
	}
	if a.wallet != nil && a.wallet.media != nil {
		a.wallet.media.Release()
	}
	if a.gifts != nil {
		a.gifts.page.media.Release()
	}
	if a.market != nil {
		a.market.page.media.Release()
	}
	if a.stats != nil {
		a.stats.host.previews.media.Release()
	}
	a.slide.forget()
	a.news.slide.forget()
	a.images.Release()
	a.effects = effects{}
	a.putThemesAway()
	a.releaseHistories()
}

// themesAwayFor is how long a hidden window keeps its themes: a little less
// than it takes appwindow to give the memory back, so that they go with the
// rest.
const themesAwayFor = 4 * time.Second

// awayThemes are the themes of a hidden window, to show it with again.
type awayThemes struct{ light, dark *token.Theme }

// putThemesAway lets go of the themes, unless the window is shown again
// soon. They hold the fonts loaded for the text drawn, their glyphs and the
// lines laid out: tens of MB, which a frame makes anew in about 100 ms.
func (a *App) putThemesAway() {
	if a.lightTheme == nil && a.darkTheme == nil {
		return
	}
	away := &awayThemes{}
	// The fields keep the shaper they were drawn with: they are left an
	// empty one.
	shapers := map[*text.Shaper]*text.Shaper{}
	detached := func(theme *token.Theme) *token.Theme {
		if theme == nil {
			return nil
		}
		if shapers[theme.TextShaper] == nil {
			shapers[theme.TextShaper] = theme.TextShaper.Detach()
		}
		moved := *theme
		moved.TextShaper = shapers[theme.TextShaper]
		return &moved
	}
	away.light, away.dark = detached(a.lightTheme), detached(a.darkTheme)
	a.lightTheme, a.darkTheme = nil, nil
	a.away.Store(away)
	time.AfterFunc(themesAwayFor, func() { a.away.CompareAndSwap(away, nil) })
}

// takeThemesBack takes the themes put away, if they are still there.
func (a *App) takeThemesBack() {
	if away := a.away.Swap(nil); away != nil {
		a.lightTheme, a.darkTheme = away.light, away.dark
	}
}

// releaseHistories has the store let go of the chats not on screen.
func (a *App) releaseHistories() {
	if s, ok := a.store.(model.HistoryReleaser); ok {
		s.ReleaseHistories()
	}
}

// mediaFrame begins the frame of m on the frame's clock and returns what
// ends it: animations change on the ticks of one clock, and the window draws
// again when the next picture of any of them is due, once for them all.
func mediaFrame(gtx layout.Context, m *chatmedia.Manager) func() {
	m.BeginFrameAt(gtx.Now)
	return func() {
		m.EndFrame()
		if next := m.NextFrame(); !next.IsZero() {
			gtx.Execute(op.InvalidateCmd{At: next})
		}
	}
}

// OpenChat opens chat in the window, as a click in the chat list would; it
// may be called from any goroutine.
func (a *App) OpenChat(chat int64) {
	a.openChat.Store(&chatPick{ID: chat})
	a.window.Invalidate()
}

// OpenMessage opens chat at message, as a click on a quote of it would;
// it may be called from any goroutine.
func (a *App) OpenMessage(chat int64, message model.MessageID) {
	a.openChat.Store(&chatPick{ID: chat, Message: message})
	a.window.Invalidate()
}

// Showing is the chat open in the window and whether the window has the
// focus; it may be called from any goroutine.
func (a *App) Showing() (chat int64, focused bool) {
	return a.shownChat.Load(), a.shownFocus.Load()
}

// SetFocused is called on the UI goroutine when the window gains or loses
// the focus: the account shows online while it has it, if Ghost allows, and
// its animations play, if the settings pause them in an inactive window.
func (a *App) SetFocused(focused bool) {
	if !focused {
		for _, p := range a.chatPages() {
			if p.composer != nil {
				p.composer.control.cancelHold()
			}
		}
	}
	if !focused && a.wallet != nil {
		a.wallet.dismissMoney()
	}
	if focused && !a.focused && a.section.kind == sectionSettings && a.settings != nil {
		if a.settings.section == settingsVisibility && a.settings.archiveMute != nil {
			a.settings.archiveMute.reload = true
		}
		if a.settings.section == settingsPrivacy && a.settings.cloudPrivacy != nil {
			a.settings.cloudPrivacy.nextGlobal = time.Time{}
		}
	}
	a.focused = focused
	a.shownFocus.Store(focused)
	if focused {
		a.autoRead.retry()
		a.gifts.returned()
		a.market.returned()
	}
	a.tellGhost()
	// A frame drawn now pauses the animations, or plays them again.
	a.window.Invalidate()
}

// accountID is the account of the window; "" for none yet.
func (a *App) accountID() string {
	if a.currentAccount == nil {
		return ""
	}
	return a.currentAccount()
}

// visibility is the Visibility section as the window's account has it.
func (a *App) visibility() preferences.Visibility {
	return a.preferences.VisibilityOf(a.accountID())
}

// localParts is the Local Premium of account id.
func (a *App) localParts(id string) model.LocalPremium {
	return model.LocalPremium(a.preferences.LocalPremiumOf(id))
}

// changeVisibility changes the section as the window's account has it.
func (a *App) changeVisibility(update func(*preferences.Visibility)) {
	if err := a.preferences.ChangeVisibility(a.accountID(), update); err != nil {
		log.Printf("save settings: %v", err)
	}
	a.visibilityChanged()
}

// visibilityChanged has what the section says told to whoever acts on it.
func (a *App) visibilityChanged() {
	a.tellGhost()
	if a.peerBadges != nil {
		a.peerBadges.Wake()
	}
	a.window.Invalidate()
}

// tellGhost gives the store what Ghost allows, and whether the window is
// active.
func (a *App) tellGhost() {
	id := a.accountID()
	if id != "" && id != a.storageTold {
		// Before Local Premium: it starts looking for a channel.
		if storeprefs.RememberStorage(a.store, a.preferences, id) {
			a.storageTold = id
		}
	}
	storeprefs.Tell(a.store, a.preferences, id)
	if g, ok := a.store.(model.GhostStore); ok {
		g.SetOnline(a.focused)
	}
}

// SetMinimized is called for an explicit minimize or a suspended window.
func (a *App) SetMinimized(minimized bool) {
	if minimized && a.wallet != nil {
		a.wallet.dismissOverlays()
	}
	// The window is told of one time out of sight more than once: as
	// minimized and as suspended, and with each change of it meanwhile.
	if minimized && !a.outOfSight {
		a.LockHidden()
		a.secrets.hideEffects()
	}
	a.outOfSight = minimized
}

// LockHidden locks the window as it goes out of sight, if the settings ask
// for it, and reports whether it is locked. A browser's page calls it for a
// tab left: the window is not minimized then, and what it plays goes on. The
// system's dialog for files does not lock it.
func (a *App) LockHidden() bool {
	if a.windowLocked == nil || a.security == nil || a.security.manager == nil ||
		!a.security.manager.State().Unlocked || !a.security.manager.Enabled() || a.signingIn() {
		return false
	}
	if a.windowLocked.Load() {
		return true
	}
	if !a.preferences.Global().LockOnMinimize || underSystemDialog() {
		return false
	}
	a.windowLocked.Store(true)
	// Out of sight there may be no frame to do it in.
	a.secrets.clear()
	a.window.SetTitle(a.catalog().T("app.title"))
	a.music.CloseWindow()
	a.viewerWindows.closeAll()
	a.articleWindows.closeAll()
	a.window.Invalidate()
	return true
}

// updateVisualLock returns true only while the lock screen still owns this
// frame. After a successful password check, normal Update must run before
// normal Layout, including Overlay.Update.
func (a *App) updateVisualLock(gtx layout.Context) bool {
	if !a.checkWindowLock(gtx) {
		return false
	}
	a.window.SetTitle(a.catalog().T("app.title"))
	a.visualLock.Update(gtx, a.windowLocked)
	if a.windowLocked.Load() {
		return true
	}
	a.lastInput = gtx.Now
	a.restoreAccountTitle()
	return false
}

// checkWindowLock uses input timestamps from Gio's event loop. It only
// changes what this window draws; the account store and network keep running.
func (a *App) checkWindowLock(gtx layout.Context) bool {
	if a.windowLocked == nil || a.security == nil || a.security.manager == nil ||
		!a.security.manager.State().Unlocked || !a.security.manager.Enabled() || a.signingIn() {
		return false
	}
	if a.windowLocked.Load() {
		return true
	}
	if at := a.window.LastInput(); at.After(a.lastInput) {
		a.lastInput = at
	}
	if a.lastInput.IsZero() {
		a.lastInput = gtx.Now
	}
	minutes := a.preferences.Global().AutoLockMinutes
	if minutes > 0 {
		deadline := a.lastInput.Add(time.Duration(minutes) * time.Minute)
		if !gtx.Now.Before(deadline) {
			a.windowLocked.Store(true)
			a.window.SetTitle(a.catalog().T("app.title"))
			a.music.CloseWindow()
			a.viewerWindows.closeAll()
			a.articleWindows.closeAll()
			return true
		}
		gtx.Execute(op.InvalidateCmd{At: deadline})
	}
	return false
}

// LockDue reports whether the window has not been used for as long as it
// takes to lock, from any goroutine. A window locks as it draws, and a hidden
// one, as a browser's tab in the background, does not draw: what is told of
// its messages meanwhile must tell no more than of a locked one.
func (a *App) LockDue(now time.Time) bool {
	if a.security == nil || a.security.manager == nil || !a.security.manager.Enabled() {
		return false
	}
	minutes, last := a.preferences.Global().AutoLockMinutes, a.window.LastInput()
	return minutes > 0 && !last.IsZero() && now.Sub(last) >= time.Duration(minutes)*time.Minute
}

func (a *App) restoreAccountTitle() {
	title := a.catalog().T("app.title")
	if name := a.store.Me().Name(); name != "" {
		title += " — " + name
	}
	a.window.SetTitle(title)
}

// overlayPrefs is how the overlays are drawn now: the menus and toasts blur
// if the preferences say so and animations are on, and blurring overlays let
// as much show through as the preferences give.
func (a *App) overlayPrefs() overlayPrefs {
	o := a.preferences.Global().Overlays
	animations := a.window.Motion.AnimationsEnabled()
	return overlayPrefs{menus: o.MenusBlur && animations, toasts: o.ToastsBlur && animations, opacity: o.Opacity()}
}

// usernameResult is the chat of a username, or why there is none.
type usernameResult struct {
	name string
	chat model.Chat
	err  error
}

// openUsername opens the chat of a public username in the client, as a
// t.me link to it does, from where no chat's page takes the link: the
// settings' About section opens KomaruGram's community so.
func (a *App) openUsername(links model.TelegramLinkSource, name string) {
	results, invalidate := a.usernames, a.window.Invalidate
	go func() {
		defer crash.Recover("username", func(e *crash.Panic) { results <- usernameResult{name: name, err: e}; invalidate() })
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		chat, err := links.ResolveUsername(ctx, name)
		results <- usernameResult{name: name, chat: chat, err: err}
		invalidate()
	}()
}

// takeUsername opens the chat that came, or tells the About section why
// it did not.
func (a *App) takeUsername(r usernameResult) {
	l := a.catalog()
	switch {
	case errors.Is(r.err, model.ErrLinkNotFound):
		a.settings.about.communityProblem = l.Format("links.username_not_found", map[string]string{"user": "@" + r.name})
	case r.err != nil:
		a.settings.about.communityProblem = fmt.Sprintf(l.T("about.community_failed"), mediaErrorText(r.err))
	default:
		a.open(chatPick{ID: r.chat.ID, Chat: &r.chat})
	}
}

// dialogOver tells whether a dialog drawn over the whole window, with input of
// its own, is shown.
func (a *App) dialogOver() bool {
	return a.gifts.shown() || a.market.dialogShown() || a.stats.shown() || a.boosts.shown() || a.panel.modal.Shown()
}

func (a *App) menuPrefs() preferences.Menus { return a.preferences.Global().Menus }

// configureInfo wires p, the info of a profile, to the window: the
// dialog of a chat's, or the page of the account's own.
func (a *App) configureInfo(p *chatInfo, store model.Store) {
	if a.secrets.store != nil && p == a.info {
		p.secretView = &a.secrets
		p.offerSecret = func(c model.Chat) bool {
			ok, _, _ := a.secrets.store.SecretStatus()
			return ok && c.Kind == model.KindUser && c.ID > 0 && c.ID != store.Me().ID && c.Title != "" && !a.secrets.inChat()
		}
		p.startSecret = func(c model.Chat) {
			a.secrets.open(model.Chat{Kind: model.KindSecret, SecretPeer: c.ID, Title: c.Title}, secretchat.Chat{}, "start")
		}
	}
	p.manageDelete = func(c model.Chat) {
		if a.removal.store != nil && !a.removal.busy {
			a.removal.open(c, false)
			a.removal.deleteChannel = true
		}
	}
	p.manageWelcome = func(c model.Chat, read welcomeRead) {
		if a.selected != c.ID || a.thread != nil {
			a.openFromHere(chatPick{ID: c.ID, Chat: &c})
		}
		a.history.openWelcome(c, read)
	}
	p.manageOpen = func(c model.Chat, recent bool) {
		if a.selected != c.ID {
			a.openFromHere(chatPick{ID: c.ID, Chat: &c})
		}
		if recent {
			a.recentFor = c.ID
			a.window.Invalidate()
		}
	}
	p.drawAvatar = a.viewerAvatar(&p.avatar)
	// A user's channel in their info opens with a way back, as a
	// channel's discussion does.
	p.openChannel = a.history.openReturning
	// What a click on a mark in the info tells shows under the dialog,
	// not in the chat behind it.
	p.badges = a.badgesTelling(func(text string) { p.modal.Toast(text) })
	p.renderer.stickers.menus = a.menuPrefs
	p.avatarSprite = a.avatarSprite
	// The audio of the info's sections plays in the same player as the
	// chat's, told in the chat's bar.
	p.renderer.audio, p.renderer.sharedAudio = a.history.audio, true
	// The files of the sections are selected, forwarded and deleted as
	// the chat's messages are, and a file goes to its message.
	p.renderer.chats = store.Chats
	p.renderer.forwarding.navigate = func(chat model.Chat) {
		p.modal.Close()
		a.openForwarded(chat)
	}
	p.renderer.avatar = a.layoutAvatar
	p.renderer.tileViewer = a.viewer
	p.renderer.openGiftPeer = a.openGiftPeer
	p.openLinked = a.openLinked
	p.renderer.menus = a.menuPrefs
	p.renderer.frozen = a.frozen
	p.renderer.undo, p.renderer.restricted = &a.undo, a.restrictionsGiven
	p.renderer.files = a.attachments
	// A link to a site this client opens in the browser its Mini Apps run
	// in, as a collectible username's page on Fragment, opens there too.
	p.renderer.openSite = a.openTrustedSite
	p.renderer.trustSite = a.trustSite
	p.renderer.siteBrowser = a.siteBrowser
	p.selectionMode = func() string { return a.preferences.Global().SharedSelection }
	p.setSelectionMode = a.preferences.SetSharedSelection
	p.columns = func() int { return a.preferences.Global().SharedGridColumns() }
	p.setColumns = a.preferences.SetSharedColumns
	p.renderer.openFolder = func(id int64) {
		p.modal.Close()
		a.openInviteFolder(id)
	}
	// A mention or a link in the info, as its bio has, opens its chat
	// over the dialog, which closes, with the way back.
	p.renderer.openChat = func(chat model.Chat, post model.MessageID) {
		p.modal.Close()
		a.history.openChat(chat, post)
	}
	p.openMessage = func(m model.Message) {
		chat := p.chat
		a.openFromHere(chatPick{ID: chat.ID, Chat: &chat, Message: m.Key.MessageID})
		a.window.Invalidate()
	}
	// A section's photo or video goes through the section's kind alone.
	p.renderer.openPhoto = func(m model.Message) {
		a.viewer.OpenShared(m.Key.ChatID, m, p.messages, p.section, -1)
	}
	p.renderer.openGIF = func(m model.Message) { a.viewer.OpenGIF(m.Key.ChatID, m, p.messages) }
	// A video of the section plays where one of the chat does: in the
	// viewer, when the settings choose it.
	p.renderer.openVideo = func(m model.Message, at time.Duration) {
		a.viewer.OpenShared(m.Key.ChatID, m, p.messages, p.section, at)
	}
	p.renderer.videoEngine = a.videoEngine
	if a.blocking != nil {
		p.blocker, p.block = a.blocking.store, a.askBlock
	}
	if a.gifts != nil {
		p.giftTaker, p.sendGift = a.gifts.store.GiftTaker, a.openGiftSend
	}
	p.openAvatar = func(gtx layout.Context, chat model.Chat) {
		if a.viewer.OpenProfile(chat.ID) {
			a.animateAvatarOpening(gtx, &p.avatar, chat, a.window.Motion.AnimationsEnabled())
		}
	}
}

// openPlaylist opens the playlist of user's profile: the account's own on
// its profile page, another's in the info, over what is open. The user's
// chat is the list's, the info's shown last, or, for one of neither, as
// someone with no dialog yet, asked for by its ID.
func (a *App) openPlaylist(user int64) {
	defer a.window.Invalidate()
	if me := a.store.Me(); user == me.ID {
		if a.profile.info == nil {
			return
		}
		if a.section.kind != sectionProfile {
			a.section = section{kind: sectionProfile}
			a.profile.open(me)
		}
		showPlaylist(a.profile.info)
		return
	}
	if a.info == nil {
		return
	}
	chat, ok := chatByID(a.store.Chats(), user)
	if !ok && a.info.chat.ID == user {
		chat, ok = a.info.chat, true
	}
	if ok {
		a.openPlaylistOf(chat)
		return
	}
	results, invalidate, store := a.playlists, a.window.Invalidate, a.store
	go func() {
		defer crash.Recover("open playlist", nil)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		chat, err := findChat(ctx, store, user)
		if err != nil {
			return
		}
		select {
		case results <- chat:
			invalidate()
		default:
		}
	}()
}

// openPlaylistOf shows the playlist of chat's profile in the info.
func (a *App) openPlaylistOf(chat model.Chat) {
	if !a.info.visible || a.info.chat.ID != chat.ID {
		a.info.Open(chat)
	}
	showPlaylist(a.info)
}

// showPlaylist shows the playlist in info, as it is when it is shown already.
func showPlaylist(info *chatInfo) {
	if info.section != model.SharedSavedMusic {
		info.selectSection(model.SharedSavedMusic)
	}
}
