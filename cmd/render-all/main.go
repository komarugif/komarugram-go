// SPDX-License-Identifier: Unlicense OR MIT

// Command render-all renders every screen the render tests of
// internal/messenger/ui draw, every variant, into one directory, to look
// them over after a change that touches much of the UI:
//
//	go run ./cmd/render-all [-only regexp] [-compare directory] [-timeout d] [directory]
//
// The directory defaults to komarugram-renders in the system's temporary
// directory, outside the tree, and its PNGs, those of its directories too,
// are removed first. The tests compile once; a test that fails, or that
// is skipped or not found, is reported and the others still run.
//
// The tests draw on a clock of their own, the same in every run, so that
// two runs of the same code draw the same pixels. -compare names the
// directory of an earlier run, of the code before a change, and the renders
// that differ from its are listed with the box of what changed: those are
// the ones to look at. It costs a run of the code before as well, so it is
// for finding a regression, or what a shared change reached, not for every
// change.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// render is one run of a render test: its name in the report, the test,
// and the variables that make it draw; {out} in a value is the directory.
type render struct {
	name, test string
	env        []string
}

// phoneRenders are the runs, by their names, drawn once more at a phone's
// width (RENDER_PHONE), into the directory phone: the screens a phone shows,
// one state of each. What draws whole windows of a phone's size already, as
// one-column, miniapp and viewer-phone, is not among them.
var phoneRenders = regexp.MustCompile(`^(composer-(` +
	`text|slow|slow-hover|slow-enter|slow-long|slow-empty|slow-pending|send-menu|media-menu|media-schedule|forward-schedule|inline-schedule|schedule|reminder|queue|queue-menu|queue-failed|queue-edit|queue-new|queue-button|attach-replace|attach-add|lines-two|lines-many|lines-many-classic|lines-limit|lines-limit-classic|lines-reply|lines-picker|edit|edit-menu|emoji|stickers|gif|files|files-documents|files-timer|files-timer-menu|files-many|files-convert|tasks|voice|round-menu|toast|` +
	`forward|forward-confirm|folder-invite|channel-readonly|channel-news-add|channel-news-remove|restricted-text|bot-keyboard)` +
	`|settings-(` +
	`main|data|data-auto|storage|network|network-reset|appearance|chats|wallpapers|menus|shortcuts|shortcut-record|` +
	`folders|folder-edit|folder-peers|folder-icons|folder-links|folder-link-edit|folder-link-card|folder-save|folder-tag-colors|` +
	`visibility|notify|power|premium|privacy|graphics|integrations(-(players|browser|recognition))?)` +
	`|wallet(-(receive|send|collectibles|explorers|keys|phrase|staking))?` +
	`|phone|session-ended|sessions|downloads|sticker-set|message-menu|reaction-menu|reacted|player|polls|gifts|gift-send|gift-market|stats|boosts|` +
	`snapshot|profiles|shared|own-gifts|notify-permission|toasts)$`)

// renders are all the runs: every screen, then those of phoneRenders at a
// phone's width.
func renders() []render {
	all := screens()
	for _, r := range all {
		if !phoneRenders.MatchString(r.name) {
			continue
		}
		env := []string{"RENDER_PHONE=1"}
		for _, v := range r.env {
			env = append(env, strings.ReplaceAll(v, "{out}", "{out}/phone"))
		}
		all = append(all, render{"phone-" + r.name, r.test, env})
	}
	return all
}

func screens() []render {
	var all []render
	for _, view := range []string{"folder-invite", "folder-invite-already", "folder-invite-selecting", "folder-invite-deselecting", "forward", "forward-confirm", "forward-send", "forward-text", "channel-readonly", "channel-readonly-hover", "channel-news-add", "channel-news-remove", "restricted-text", "restricted-media", "emoji", "stickers", "gif", "featured-stickers", "featured-emoji", "emoji-search", "floating", "classic", "text", "text-classic", "slow", "slow-hover", "slow-enter", "slow-long", "slow-empty", "slow-pending", "send-menu", "schedule", "reminder", "schedule-repeat", "media-menu", "media-schedule", "forward-schedule", "inline-schedule", "queue-button", "queue", "queue-menu", "queue-failed", "queue-reschedule", "queue-edit", "queue-album", "queue-new", "queue-send", "queue-reminders", "attach-menu", "attach-replace", "attach-progress", "attach-add", "attach-add-progress", "lines-two", "lines-two-classic", "lines-many", "lines-many-classic", "lines-limit", "lines-limit-classic", "lines-reply", "lines-reply-classic", "lines-picker", "floating-translucent", "classic-translucent", "blur", "avatars", "voice", "round-mic", "round-camera", "round-hover", "round-press", "round-hold", "round-menu", "round-dark", "round-light", "round-switch", "round-send", "round-narrow", "files", "files-one", "files-documents", "files-timer", "files-timer-menu", "files-many", "files-convert", "files-caption", "files-music", "files-spoiler", "files-drag", "files-emoji", "files-emoji-narrow", "gif-caption", "gif-caption-emoji", "drop-photos", "drop-media", "drop-files", "tasks", "toast", "toast-classic", "bot-keyboard", "bot-keyboard-hidden", "edit", "edit-classic", "edit-menu"} {
		all = append(all, render{"composer-" + view, "TestRenderComposer", []string{"COMPOSER_VIEW=" + view, "COMPOSER_PNG={out}/composer-" + view + ".png"}})
	}
	all = append(all, render{"composer-motion", "TestRenderComposerMotion", []string{"COMPOSER_MOTION_PNG={out}/composer-motion"}})
	all = append(all, render{"composer-custom-emoji", "TestRenderComposer", []string{"COMPOSER_VIEW=custom-emoji", "COMPOSER_PNG={out}/composer-custom-emoji.png"}})
	for _, view := range []string{"wallet-attach", "wallet-review", "wallet-message"} {
		all = append(all, render{"composer-" + view, "TestRenderComposer", []string{"COMPOSER_VIEW=" + view, "COMPOSER_PNG={out}/composer-" + view + ".png"}})
	}
	all = append(all, render{"outgoing-delivery", "TestRenderOutgoingDelivery", []string{"OUTBOX_PNG={out}/outgoing-delivery.png"}})
	for _, section := range []string{"main", "data", "data-auto", "data-auto-dark", "data-auto-hover", "storage", "storage-tab-hover", "network", "network-tab-hover", "network-narrow", "network-dark", "network-reset", "network-empty", "network-hover", "appearance", "app-icon-hover", "menus", "shortcuts", "shortcut-record", "folders", "folders-hover", "folders-empty", "folder-create", "folder-edit", "folder-tag-colors", "folder-icons", "folder-links", "folder-link-card", "folder-link-edit", "folder-link-revoke", "folder-peers", "folder-save", "chats", "chats-ghost", "wallpapers", "notify", "privacy", "visibility", "premium", "integrations", "integrations-hover", "integrations-players", "integrations-browser", "integrations-recognition", "header-scrolled", "header-scrolled-dark", "header-two-lines", "power", "graphics", "graphics-discrete", "graphics-auto"} {
		all = append(all, render{"settings-" + section, "TestRenderSettingsAccounts", []string{"SETTINGS_SECTION=" + section, "SETTINGS_PNG={out}/settings-" + section + ".png"}})
	}
	return append(all,
		render{"text-blocks", "TestRenderTextBlocks", []string{"TEXT_BLOCKS_PNG_DIR={out}"}},
		render{"code-colors", "TestRenderCodeColors", []string{"CODE_COLORS_PNG_DIR={out}"}},
		render{"article", "TestRenderArticle", []string{"ARTICLE_PNG_DIR={out}"}},
		render{"window-surfaces", "TestWindowSurfacePixels", []string{"WINDOW_SURFACES_PNG_DIR={out}"}},
		render{"accounts", "TestRenderAccountScreens", []string{"ACCOUNTS_PNG_DIR={out}"}},
		render{"secret-chats", "TestRenderSecretChats", []string{"ACCOUNTS_PNG_DIR={out}"}},
		render{"secret-row-menu", "TestRenderSecretRowMenu", []string{"ACCOUNTS_PNG_DIR={out}"}},
		render{"login-leave", "TestRenderLoginLeave", []string{"ACCOUNTS_PNG_DIR={out}"}},
		render{"phone", "TestRenderPhoneStep", []string{"PHONE_PNG_DIR={out}"}},
		render{"session-ended", "TestRenderSessionEnded", []string{"SESSION_PNG_DIR={out}"}},
		render{"lent-out", "TestRenderLentOut", []string{"SESSION_PNG_DIR={out}"}},
		render{"following", "TestRenderFollowing", []string{"SESSION_PNG_DIR={out}"}},
		render{"panel", "TestRenderPanel", []string{"PANEL_PNG_DIR={out}"}},
		render{"paused-account", "TestRenderPausedAccount", []string{"SESSION_PNG_DIR={out}"}},
		render{"sessions", "TestRenderSessions", []string{"SESSIONS_PNG={out}/sessions.png"}},
		render{"news", "TestRenderNews", []string{"NEWS_PNG={out}/news.png"}},
		render{"news-settings", "TestRenderNewsSettings", []string{"NEWS_SETTINGS_PNG_DIR={out}"}},
		render{"news-translate", "TestRenderNewsTranslate", []string{"NEWS_TRANSLATE_PNG={out}/news-translate.png"}},
		render{"translation", "TestRenderTranslation", []string{"TRANSLATE_PNG_DIR={out}"}},
		render{"download-mark", "TestRenderDownloadMark", []string{"DOWNLOAD_MARK_PNG_DIR={out}"}},
		render{"downloads", "TestRenderDownloads", []string{"DOWNLOADS_PNG={out}/downloads.png"}},
		render{"wallet", "TestRenderWallet", []string{"WALLET_PNG={out}/wallet.png"}},
		render{"wallet-receive", "TestRenderWallet", []string{"WALLET_SECTION=receive", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-send", "TestRenderWallet", []string{"WALLET_SECTION=send", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-mainnet-send", "TestRenderWallet", []string{"WALLET_SECTION=mainnet-send", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-gasless-send", "TestRenderWallet", []string{"WALLET_SECTION=gasless-send", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-testnet-send", "TestRenderWallet", []string{"WALLET_SECTION=testnet-send", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-send-card", "TestRenderWallet", []string{"WALLET_SECTION=send-card", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-transfer-progress", "TestRenderWallet", []string{"WALLET_SECTION=transfer-progress", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-hover", "TestRenderWallet", []string{"WALLET_SECTION=hover", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-explorers", "TestRenderWallet", []string{"WALLET_SECTION=explorers", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-explorer-help", "TestRenderWallet", []string{"WALLET_SECTION=explorer-help", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-transaction-explorers", "TestRenderWallet", []string{"WALLET_SECTION=transaction-explorers", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-collectibles", "TestRenderWallet", []string{"WALLET_SECTION=collectibles", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-keys", "TestRenderWallet", []string{"WALLET_SECTION=keys", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-phrase", "TestRenderWallet", []string{"WALLET_SECTION=phrase", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-phrase-failed", "TestRenderWallet", []string{"WALLET_SECTION=phrase-failed", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-staking", "TestRenderWallet", []string{"WALLET_SECTION=staking", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-staking-private", "TestRenderWallet", []string{"WALLET_SECTION=staking-private", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-skeleton", "TestRenderWallet", []string{"WALLET_SECTION=skeleton", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-failed", "TestRenderWallet", []string{"WALLET_SECTION=failed", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-private", "TestRenderWallet", []string{"WALLET_SECTION=private", "WALLET_PNG={out}/wallet.png"}},
		render{"wallet-navigation", "TestRenderWallet", []string{"WALLET_SECTION=navigation", "WALLET_PNG={out}/wallet.png"}},
		render{"sticker-set", "TestRenderStickerSet", []string{"STICKER_SET_PNG_DIR={out}"}},
		render{"keyboard", "TestRenderKeyboard", []string{"KEYBOARD_PNG_DIR={out}"}},
		render{"message-menu", "TestRenderMessageMenu", []string{"MENU_PNG={out}/menu.png"}},
		render{"reaction-menu", "TestRenderReactionMenu", []string{"MENU_PNG={out}/menu.png"}},
		render{"picker-menu", "TestRenderPickerMenu", []string{"MENU_PNG={out}/menu.png"}},
		render{"reacted", "TestRenderReacted", []string{"REACTED_PNG={out}/reacted.png"}},
		render{"viewer", "TestRenderMediaViewer", []string{"VIEWER_PNG={out}/viewer.png"}},
		render{"viewer-round-shapes", "TestRenderMediaViewer", []string{"VIEWER_ROUNDS=shapes", "VIEWER_PNG={out}/viewer-round-shapes.png"}},
		render{"viewer-timed", "TestRenderMediaViewer", []string{"VIEWER_TIMED=1", "VIEWER_PNG={out}/viewer-timed.png"}},
		render{"viewer-open", "TestRenderViewerOpening", []string{"VIEWER_OPEN_PNG_DIR={out}/viewer-open"}},
		render{"viewer-open-avatar", "TestRenderViewerOpening", []string{"VIEWER_OPEN_AVATAR=header", "VIEWER_OPEN_PNG_DIR={out}/viewer-open-avatar"}},
		render{"viewer-places", "TestRenderViewerPlaces", []string{"VIEWER_PLACES_PNG_DIR={out}"}},
		render{"chat-motion-header", "TestRenderChatMotion", []string{"CHAT_MOTION=header", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"chat-motion-page", "TestRenderChatMotion", []string{"CHAT_MOTION=page", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"chat-motion-send", "TestRenderChatMotion", []string{"CHAT_MOTION=send", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"chat-motion-jump", "TestRenderChatMotion", []string{"CHAT_MOTION=jump", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"chat-motion-select", "TestRenderChatMotion", []string{"CHAT_MOTION=select", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"chat-motion-collectible", "TestRenderChatMotion", []string{"CHAT_MOTION=collectible", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"search-fields", "TestRenderSearchFields", []string{"SEARCH_FIELDS_PNG_DIR={out}"}},
		render{"chat-motion-counter", "TestRenderChatMotion", []string{"CHAT_MOTION=counter", "CHAT_MOTION_PNG_DIR={out}"}},
		render{"viewer-zoom", "TestRenderMediaViewer", []string{"VIEWER_ZOOM=2", "VIEWER_PNG={out}/viewer-zoom.png"}},
		render{"viewer-profile-plays", "TestRenderMediaViewer", []string{"VIEWER_PROFILE=plays", "VIEWER_PNG={out}/viewer-profile-plays.png"}},
		render{"viewer-gifs", "TestRenderMediaViewer", []string{"VIEWER_GIFS=1", "VIEWER_PNG={out}/viewer-gifs.png"}},
		render{"viewer-hover", "TestRenderMediaViewer", []string{"VIEWER_GIFS=1", "VIEWER_HOVER=1", "VIEWER_PNG={out}/viewer-hover.png"}},
		render{"viewer-speed", "TestRenderMediaViewer", []string{"VIEWER_SPEED=1", "VIEWER_PNG={out}/viewer-speed.png"}},
		render{"viewer-swipe", "TestRenderMediaViewer", []string{"VIEWER_SWIPE=1", "VIEWER_PNG={out}/viewer-swipe.png"}},
		render{"viewer-phone", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_PNG={out}/viewer-phone.png"}},
		render{"viewer-phone-more", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_MORE=1", "VIEWER_PNG={out}/viewer-phone-more.png"}},
		render{"viewer-phone-more-dark", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_MORE=1", "VIEWER_DARK=1", "VIEWER_PNG={out}/viewer-phone-more-dark.png"}},
		render{"viewer-phone-swipe", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_SWIPE=1", "VIEWER_PNG={out}/viewer-phone-swipe.png"}},
		render{"viewer-phone-gifs", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_GIFS=1", "VIEWER_PNG={out}/viewer-phone-gifs.png"}},
		render{"viewer-phone-speed", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_SPEED=1", "VIEWER_PNG={out}/viewer-phone-speed.png"}},
		render{"viewer-blur", "TestRenderMediaViewer", []string{"VIEWER_BLUR=1", "VIEWER_PNG={out}/viewer-blur.png"}},
		render{"viewer-stories", "TestRenderMediaViewer", []string{"VIEWER_STORIES=1", "VIEWER_PNG={out}/viewer-stories.png"}},
		render{"viewer-save-gif", "TestRenderMediaViewer", []string{"VIEWER_SAVE_GIF=1", "VIEWER_PNG={out}/viewer-save-gif.png"}},
		render{"viewer-edit-paint", "TestRenderMediaViewer", []string{"VIEWER_EDIT=paint", "VIEWER_PNG={out}/viewer-edit-paint.png"}},
		render{"viewer-edit-crop", "TestRenderMediaViewer", []string{"VIEWER_EDIT=crop", "VIEWER_PNG={out}/viewer-edit-crop.png"}},
		render{"viewer-edit-text", "TestRenderMediaViewer", []string{"VIEWER_EDIT=text", "VIEWER_PNG={out}/viewer-edit-text.png"}},
		render{"viewer-edit-shapes", "TestRenderMediaViewer", []string{"VIEWER_EDIT=shapes", "VIEWER_PNG={out}/viewer-edit-shapes.png"}},
		render{"viewer-edit-turned", "TestRenderMediaViewer", []string{"VIEWER_EDIT=turned", "VIEWER_PNG={out}/viewer-edit-turned.png"}},
		render{"viewer-edit-opening", "TestRenderMediaViewer", []string{"VIEWER_EDIT=opening", "VIEWER_PNG={out}/viewer-edit-opening.png"}},
		render{"viewer-edit-opening-late", "TestRenderMediaViewer", []string{"VIEWER_EDIT=opening-late", "VIEWER_PNG={out}/viewer-edit-opening-late.png"}},
		render{"viewer-edit-trim", "TestRenderMediaViewer", []string{"VIEWER_EDIT=trim", "VIEWER_PNG={out}/viewer-edit-trim.png"}},
		render{"viewer-edit-stickers", "TestRenderMediaViewer", []string{"VIEWER_EDIT=stickers", "VIEWER_PNG={out}/viewer-edit-stickers.png"}},
		render{"viewer-edit-choice", "TestRenderMediaViewer", []string{"VIEWER_EDIT=choice", "VIEWER_PNG={out}/viewer-edit-choice.png"}},
		render{"viewer-edit-choice-dark", "TestRenderMediaViewer", []string{"VIEWER_EDIT=choice", "VIEWER_DARK=1", "VIEWER_PNG={out}/viewer-edit-choice-dark.png"}},
		render{"viewer-edit-work", "TestRenderMediaViewer", []string{"VIEWER_EDIT=work", "VIEWER_PNG={out}/viewer-edit-work.png"}},
		render{"viewer-edit-failed", "TestRenderMediaViewer", []string{"VIEWER_EDIT=failed", "VIEWER_PNG={out}/viewer-edit-failed.png"}},
		render{"viewer-edit-discard", "TestRenderMediaViewer", []string{"VIEWER_EDIT=discard", "VIEWER_PNG={out}/viewer-edit-discard.png"}},
		render{"viewer-phone-edit-paint", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_EDIT=paint", "VIEWER_HOVER=1", "VIEWER_PNG={out}/viewer-phone-edit-paint.png"}},
		render{"viewer-phone-edit-crop", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_EDIT=crop", "VIEWER_PNG={out}/viewer-phone-edit-crop.png"}},
		render{"viewer-phone-edit-text", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_EDIT=text", "VIEWER_PNG={out}/viewer-phone-edit-text.png"}},
		render{"viewer-phone-edit-shapes", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_EDIT=shapes", "VIEWER_PNG={out}/viewer-phone-edit-shapes.png"}},
		render{"viewer-phone-edit-trim", "TestRenderMediaViewer", []string{"VIEWER_PHONE=1", "VIEWER_EDIT=trim", "VIEWER_PNG={out}/viewer-phone-edit-trim.png"}},
		render{"player", "TestRenderPlayerChoice", []string{"PLAYER_PNG={out}/player.png"}},
		render{"comments", "TestRenderCommentsHead", []string{"COMMENTS_PNG={out}/comments.png"}},
		render{"channel-manage", "TestRenderChannelManage", []string{"CHANNEL_MANAGE_PNG_DIR={out}"}},
		render{"ephemeral", "TestRenderEphemeral", []string{"EPHEMERAL_PNG_DIR={out}"}},
		render{"group-manage", "TestRenderGroupManage", []string{"GROUP_MANAGE_PNG_DIR={out}"}},
		render{"group-message-price", "TestRenderGroupMessagePrice", []string{"GROUP_MANAGE_PNG_DIR={out}"}},
		render{"group-stickers", "TestRenderGroupStickers", []string{"GROUP_MANAGE_PNG_DIR={out}"}},
		render{"group-look", "TestRenderGroupLook", []string{"GROUP_MANAGE_PNG_DIR={out}"}},
		render{"moderate", "TestRenderModerate", []string{"GROUP_MANAGE_PNG_DIR={out}"}},
		render{"welcome", "TestRenderWelcome", []string{"GROUP_MANAGE_PNG_DIR={out}"}},
		render{"journal", "TestRenderJournal", []string{"JOURNAL_PNG_DIR={out}"}},
		render{"edits", "TestRenderEdits", []string{"EDITS_PNG_DIR={out}"}},
		render{"channel-header", "TestRenderChannelHeader", []string{"CHANNEL_HEADER_PNG={out}/channel-header.png"}},
		render{"loading", "TestRenderLoadingIndicator", []string{"LOADING_PNG={out}/loading.png"}},
		render{"miniapp", "TestRenderMiniApp", []string{"MINIAPP_PNG_DIR={out}"}},
		render{"one-column", "TestRenderOneColumn", []string{"ONE_COLUMN_PNG_DIR={out}/one-column"}},
		render{"forum", "TestRenderForum", []string{"FORUM_PNG={out}/forum.png"}},
		render{"community", "TestRenderCommunity", []string{"COMMUNITY_PNG={out}/community.png"}},
		render{"community-manage", "TestRenderCommunityManage", []string{"COMMUNITY_MANAGE_PNG_DIR={out}"}},
		render{"chat-previews", "TestRenderChatPreviews", []string{"CHAT_PREVIEW_PNG={out}/chat-previews.png"}},
		render{"unwrapped", "TestRenderUnwrapped", []string{"UNWRAPPED_PNG={out}/unwrapped.png"}},
		render{"service", "TestRenderService", []string{"SERVICE_PNG={out}/service.png"}},
		render{"inline", "TestRenderInline", []string{"INLINE_PNG_DIR={out}/inline"}},
		render{"inline-share", "TestInlineSwitchAndShare", []string{"INLINE_PNG_DIR={out}/inline"}},
		render{"gifts", "TestRenderGiftsAndPlaces", []string{"GIFT_PNG_DIR={out}/gifts"}},
		render{"gift-send", "TestRenderGiftSending", []string{"GIFT_SEND_PNG_DIR={out}/gift-send"}},
		render{"speech", "TestRenderSpeech", []string{"SPEECH_PNG_DIR={out}/speech"}},
		render{"device-translation", "TestRenderDeviceTranslation", []string{"DEVICE_TRANSLATE_PNG_DIR={out}/device-translation"}},
		render{"gift-market", "TestRenderGiftMarket", []string{"GIFT_MARKET_PNG_DIR={out}/gift-market"}},
		render{"stats", "TestRenderChannelStats", []string{"STATS_PNG_DIR={out}/stats"}},
		render{"boosts", "TestRenderBoosts", []string{"BOOST_PNG_DIR={out}/boosts"}},
		render{"polls", "TestRenderPolls", []string{"POLL_PNG={out}/polls.png"}},
		render{"jump-buttons", "TestRenderJumpButtons", []string{"JUMP_PNG_DIR={out}"}},
		render{"skeletons", "TestRenderSkeletonBars", []string{"SKELETON_PNG_DIR={out}"}},
		render{"plain", "TestRenderPlain", []string{"PLAIN_PNG_DIR={out}"}},
		render{"plain-skeletons", "TestRenderPlainSkeletons", []string{"SKELETON_PNG_DIR={out}"}},
		render{"tile-fit", "TestRenderTileFit", []string{"TILE_FIT_PNG={out}/tile-fit.png"}},
		render{"shared-folder-flows", "TestSharedFolderFlows", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"folder-tags", "TestFolderTags", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"folder-menu", "TestFolderContextMenu", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-row-folders", "TestChatRowFolderActions", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-folder-submenu", "TestChatFolderSubmenu", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-folder-submenu-last", "TestChatFolderSubmenuLast", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-folder-dialog", "TestChatFolderDialogWithoutRoom", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-archive", "TestChatArchive", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-removal", "TestChatRemoval", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"chat-selection", "TestRenderChatSelection", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"queue-panel", "TestRenderQueuePanel", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"undo-removal", "TestUndoRemoval", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"undo-messages", "TestUndoMessages", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"undo-archive", "TestUndoArchiveAndPins", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"pin-message", "TestPinMessage", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"pin-selected", "TestPinSelected", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"pinned-list", "TestPinnedList", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"pinned-topic", "TestPinnedOfTopic", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"pinned-key", "TestPinnedKey", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"pinned-phone", "TestRenderPinnedPhone", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"undo-unpin", "TestUndoUnpin", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"undo-folder", "TestUndoFolder", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"block-user", "TestBlockUser", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"ghost-switch", "TestGhostSwitch", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"ghost-icon", "TestRenderGhostIcon", []string{"GHOST_ICON_PNG={out}/ghost-icon.png"}},
		render{"block-info", "TestBlockFromInfo", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"read-marks", "TestReadMarksFromList", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"unread-marks", "TestUnreadMarks", []string{"FOLDER_MENU_PNG_DIR={out}"}},
		render{"forward-picker", "TestForwardFolderFilter", []string{"FORWARD_PICKER_PNG_DIR={out}"}},
		render{"forward-several", "TestRenderForwardSeveral", []string{"FORWARD_SEVERAL_PNG_DIR={out}"}},
		render{"forward-secret", "TestRenderForwardSecret", []string{"FORWARD_SEVERAL_PNG_DIR={out}"}},
		render{"album-selection", "TestRenderAlbumSelection", []string{"ALBUM_SELECTION_PNG_DIR={out}"}},
		render{"profiler", "TestRenderProfiler", []string{"PROFILER_PNG_DIR={out}"}},
		render{"pinned", "TestRenderPinned", []string{"PINNED_PNG={out}/pinned.png"}},
		render{"bubble-fit", "TestRenderBubbleFit", []string{"BUBBLE_FIT_PNG={out}/bubble-fit.png"}},
		render{"media-inset", "TestRenderMediaInset", []string{"MEDIA_INSET_PNG={out}/media-inset.png"}},
		render{"media-time", "TestRenderMediaTime", []string{"MEDIA_TIME_PNG={out}/media-time.png"}},
		render{"media-backdrop", "TestRenderMediaBackdrop", []string{"MEDIA_BACKDROP_PNG_DIR={out}"}},
		render{"transcripts-attached", "TestAttachedTranscriptRow", []string{"TRANSCRIPT_PNG_DIR={out}/transcripts"}},
		render{"transcripts-server", "TestServerTranscriptRow", []string{"TRANSCRIPT_PNG_DIR={out}/transcripts"}},
		render{"round-shapes", "TestRoundShapes", []string{"ROUND_SHAPES_PNG={out}/round-shapes.png"}},
		render{"chat-search", "TestRenderChatSearch", []string{"CHAT_SEARCH_PNG={out}/chat-search.png"}},
		render{"snapshot", "TestRenderSnapshotDialog", []string{"SHOT_PNG={out}/snapshot.png"}},
		render{"profiles", "TestRenderProfiles", []string{"PROFILE_PNG_DIR={out}"}},
		render{"profile-links-edit", "TestRenderProfileLinksEdit", []string{"PROFILE_PNG_DIR={out}"}},
		render{"profile-links-drag", "TestLinksEditActivatesAndOrdersUsernames", []string{"PROFILE_PNG_DIR={out}"}},
		render{"profile-links-inactive", "TestLinksEditFirstInactiveCollectible", []string{"PROFILE_PNG_DIR={out}"}},
		render{"saved-empty", "TestRenderEmptySavedMessages", []string{"SAVED_EMPTY_PNG={out}/saved-empty.png"}},
		render{"shared", "TestRenderSharedMediaAndThemes", []string{"SHARED_PNG={out}/shared"}},
		render{"own-gifts", "TestRenderOwnGifts", []string{"SHARED_PNG={out}/shared"}},
		render{"notify-permission", "TestRenderNotifyPermission", []string{"NOTIFY_PNG_DIR={out}"}},
		render{"registration-offer", "TestRenderRegistrationOffer", []string{"REGISTRATION_OFFER_PNG={out}/registration-offer"}},
		render{"storage-usage", "TestRenderStorageUsage", []string{"USAGE_PNG_DIR={out}"}},
		render{"storage-offer", "TestRenderStorageOffer", []string{"STORAGE_PNG_DIR={out}"}},
		render{"toasts", "TestRenderToasts", []string{"TOAST_PNG_DIR={out}"}},
		render{"audio", "TestRenderAudio", []string{"AUDIO_PNG_DIR={out}"}},
		render{"music-player", "TestRenderMusicPlayer", []string{"AUDIO_PNG_DIR={out}"}},
		render{"music-lyrics", "TestRenderMusicLyrics", []string{"AUDIO_PNG_DIR={out}"}},
		render{"music-queue", "TestRenderMusicQueue", []string{"AUDIO_PNG_DIR={out}"}},
		render{"spoiler-dust", "TestRenderSpoilerDust", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"media-dust", "TestRenderMediaDust", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"countdown-sparks", "TestRenderCountdownSparks", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"message-leaves", "TestRenderMessageLeaves", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"secret-expiry", "TestRenderSecretExpiry", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"secret-viewer", "TestRenderSecretViewer", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"secret-timed-photo", "TestSecretTimedPhoto", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"secret-attachment-timer", "TestSecretAttachmentTimer", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"cloud-timed-media", "TestCloudMediaTile", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"scheduled-leaves", "TestRenderScheduledLeaves", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"welcome-leaves", "TestRenderWelcomeLeaves", []string{"EFFECTS_PNG_DIR={out}"}},
		render{"message-resize", "TestMessageRevisionAnimatesHeight", []string{"MESSAGE_RESIZE_PNG_DIR={out}/message-resize"}},
	)
}

func main() {
	only := flag.String("only", "", "render only the runs whose name matches this regular expression, as composer or settings-")
	compare := flag.String("compare", "", "list the renders that differ from those of an earlier run in this directory")
	timeout := flag.Duration("timeout", 5*time.Minute, "fail a render test that runs longer, with the stacks of its goroutines")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: go run ./cmd/render-all [-only regexp] [-compare directory] [-timeout d] [directory]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*only, *compare, *timeout, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(only, compare string, timeout time.Duration, out string) error {
	match, err := regexp.Compile(only)
	if err != nil {
		return err
	}
	if out == "" {
		out = filepath.Join(os.TempDir(), "komarugram-renders")
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	if compare != "" {
		if compare, err = filepath.Abs(compare); err != nil {
			return err
		}
		if compare == out {
			return fmt.Errorf("-compare names the directory renders go to, whose PNGs are removed first")
		}
		if _, err := os.Stat(compare); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(out, "phone"), 0o755); err != nil {
		return err
	}
	old, _ := listPNGs(out)
	for _, f := range old {
		os.Remove(f)
	}
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "render-all")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "ui.test")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	fmt.Println("compiling the tests of internal/messenger/ui")
	build := exec.Command("go", "test", "-c", "-o", bin, "./internal/messenger/ui")
	build.Dir, build.Stdout, build.Stderr = root, os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return err
	}

	failed := 0
	for _, r := range renders() {
		if !match.MatchString(r.name) {
			continue
		}
		fmt.Printf("%-40s", r.name)
		// From the package's directory, as go test runs it.
		// A test that hangs fails with the stacks of its goroutines.
		cmd := exec.Command(bin, "-test.run", "^"+r.test+"$", "-test.count=1", "-test.v", "-test.timeout="+timeout.String())
		cmd.Dir = filepath.Join(root, "internal", "messenger", "ui")
		cmd.Env = os.Environ()
		for _, v := range r.env {
			cmd.Env = append(cmd.Env, strings.ReplaceAll(v, "{out}", out))
		}
		log, err := cmd.CombinedOutput()
		// A test that was skipped, or that is not there any more, passes
		// without drawing anything.
		if err == nil && bytes.Contains(log, []byte("--- PASS: "+r.test+" ")) {
			fmt.Println("ok")
			continue
		}
		failed++
		fmt.Println("FAILED")
		lines := strings.Split(strings.TrimSpace(string(log)), "\n")
		for _, line := range lines[max(0, len(lines)-20):] {
			fmt.Println("    " + line)
		}
	}
	pngs, _ := listPNGs(out)
	fmt.Printf("%d PNGs in %s\n", len(pngs), out)
	if compare != "" {
		diffs, err := compareRenders(out, compare)
		if err != nil {
			return err
		}
		if only != "" {
			// The renders not run now are not in out.
			kept := diffs[:0]
			for _, d := range diffs {
				if d.note != "gone" {
					kept = append(kept, d)
				}
			}
			diffs = kept
		}
		for _, d := range diffs {
			fmt.Println(d)
		}
		fmt.Printf("%d differ from %s\n", len(diffs), compare)
	}
	if failed > 0 {
		return fmt.Errorf("%d failed", failed)
	}
	return nil
}

// moduleRoot is the directory of the module's go.mod.
func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", err
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", fmt.Errorf("run it inside the komarugram module")
	}
	return filepath.Dir(mod), nil
}
