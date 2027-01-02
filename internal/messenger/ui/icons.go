// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/messenger/model"
)

var (
	iconAdmins        = wdk.RequireIconWidget(icons.ActionSupervisorAccount)
	iconRequests      = wdk.RequireIconWidget(icons.SocialPersonAdd)
	iconReset         = wdk.RequireIconWidget(icons.ActionRestore)
	iconKeyboard      = wdk.RequireIconWidget(icons.HardwareKeyboard)
	iconKeyboardHide  = wdk.RequireIconWidget(icons.HardwareKeyboardHide)
	iconPinnedList    = wdk.RequireIconWidget(icons.ActionList)
	iconReorder       = wdk.RequireIconWidget(icons.ActionReorder)
	iconAttach        = wdk.RequireIconWidget(icons.EditorAttachFile)
	iconSkipPrevious  = wdk.RequireIconWidget(icons.AVSkipPrevious)
	iconSkipNext      = wdk.RequireIconWidget(icons.AVSkipNext)
	iconVolumeUp      = wdk.RequireIconWidget(icons.AVVolumeUp)
	iconVolumeDown    = wdk.RequireIconWidget(icons.AVVolumeDown)
	iconVolumeOff     = wdk.RequireIconWidget(icons.AVVolumeOff)
	iconEmoji         = wdk.RequireIconWidget(icons.EditorInsertEmoticon)
	iconSend          = wdk.RequireIconWidget(icons.ContentSend)
	iconAttachPhoto   = wdk.RequireIconWidget(icons.ImagePhoto)
	iconAttachFile    = wdk.RequireIconWidget(icons.EditorInsertDriveFile)
	iconAttachTasks   = wdk.RequireIconWidget(icons.ActionCheckCircle)
	iconAllChats      = wdk.RequireIconWidget(icons.CommunicationForum)
	iconFolder        = wdk.RequireIconWidget(icons.FileFolder)
	iconArchive       = wdk.RequireIconWidget(icons.ContentArchive)
	iconUnarchive     = wdk.RequireIconWidget(icons.ContentUnarchive)
	iconPersonal      = wdk.RequireIconWidget(icons.SocialPerson)
	iconGroups        = wdk.RequireIconWidget(icons.SocialGroup)
	iconNews          = wdk.RequireIconWidget(icons.CommunicationRSSFeed)
	iconBots          = wdk.RequireIconWidget(icons.ActionExtension)
	iconSearch        = wdk.RequireIconWidget(icons.ActionSearch)
	iconProfile       = wdk.RequireIconWidget(icons.ActionAccountCircle)
	iconSaved         = wdk.RequireIconWidget(icons.ActionBookmark)
	iconSettings      = wdk.RequireIconWidget(icons.ActionSettings)
	iconDark          = wdk.RequireIconWidget(icons.ImageBrightness2)
	iconLight         = wdk.RequireIconWidget(icons.ImageWBSunny)
	iconBack          = wdk.RequireIconWidget(icons.NavigationArrowBack)
	iconAhead         = wdk.RequireIconWidget(icons.NavigationArrowForward)
	iconMenu          = wdk.RequireIconWidget(icons.NavigationMenu)
	iconClear         = wdk.RequireIconWidget(icons.ContentClear)
	iconBlurOn        = wdk.RequireIconWidget(icons.ImageBlurOn)
	iconBlurOff       = wdk.RequireIconWidget(icons.ImageBlurOff)
	iconChevron       = wdk.RequireIconWidget(icons.NavigationChevronRight)
	iconExpandMore    = wdk.RequireIconWidget(icons.NavigationExpandMore)
	iconPeek          = wdk.RequireIconWidget(icons.ImageRemoveRedEye)
	iconVisibility    = wdk.RequireIconWidget(icons.ImageRemoveRedEye)
	iconVisibilityOff = wdk.RequireIconWidget(icons.ActionVisibilityOff)
	iconAutoTheme     = wdk.RequireIconWidget(icons.DeviceBrightnessAuto)
	iconProxy         = wdk.RequireIconWidget(icons.HardwareRouter)
	iconInvertColors  = wdk.RequireIconWidget(icons.ActionInvertColors)
	iconExpandLess    = wdk.RequireIconWidget(icons.NavigationExpandLess)
	iconToTop         = wdk.RequireIconWidget(icons.NavigationArrowUpward)
	iconToBottom      = wdk.RequireIconWidget(icons.NavigationArrowDownward)
	iconEmojiPeople   = wdk.RequireIconWidget(icons.SocialMood)
	iconEmojiNature   = wdk.RequireIconWidget(icons.ActionPets)
	iconEmojiFood     = wdk.RequireIconWidget(icons.MapsRestaurant)
	iconEmojiActivity = wdk.RequireIconWidget(icons.MapsDirectionsBike)
	iconEmojiTravel   = wdk.RequireIconWidget(icons.MapsDirectionsCar)
	iconEmojiObjects  = wdk.RequireIconWidget(icons.ActionLightbulbOutline)
	iconEmojiSymbols  = wdk.RequireIconWidget(icons.ContentFlag)
	iconRefresh       = wdk.RequireIconWidget(icons.NavigationRefresh)
	iconRead          = wdk.RequireIconWidget(icons.ActionDoneAll)
	iconMarkUnread    = wdk.RequireIconWidget(icons.ContentMarkUnread)
	iconJournal       = wdk.RequireIconWidget(icons.NotificationEventNote)
	iconHistory       = wdk.RequireIconWidget(icons.ActionHistory)
	iconFilter        = wdk.RequireIconWidget(icons.ContentFilterList)
	iconTranslate     = wdk.RequireIconWidget(icons.ActionTranslate)
	iconSongInfo      = wdk.RequireIconWidget(icons.ActionInfoOutline)
	iconReverseQueue  = wdk.RequireIconWidget(icons.ActionSwapVert)
	iconLyrics        = wdk.RequireIconWidget(icons.EditorFormatQuote)
	iconQuote         = wdk.RequireIconWidget(icons.EditorFormatQuote)
	iconShuffle       = wdk.RequireIconWidget(icons.AVShuffle)
	iconRepeatOne     = wdk.RequireIconWidget(icons.AVRepeatOne)
	iconQueue         = wdk.RequireIconWidget(icons.AVQueueMusic)
	iconRepeat        = wdk.RequireIconWidget(icons.AVRepeat)
	iconVideoNote     = wdk.RequireIconWidget(icons.AVVideocam)
	iconSwitchCamera  = wdk.RequireIconWidget(icons.ImageSwitchCamera)
	iconMic           = wdk.RequireIconWidget(icons.AVMic)
	iconSortUp        = wdk.RequireIconWidget(icons.NavigationArrowUpward)
	iconSortDown      = wdk.RequireIconWidget(icons.NavigationArrowDownward)
	iconSortDate      = wdk.RequireIconWidget(icons.ActionSchedule)
	iconSortNumber    = wdk.RequireIconWidget(icons.EditorFormatListNumbered)
	iconMarket        = wdk.RequireIconWidget(icons.ActionStore)
	iconCalendar      = wdk.RequireIconWidget(icons.ActionEvent)
	iconNetworkUsage  = wdk.RequireIconWidget(icons.EditorInsertChart)
	iconStatistics    = wdk.RequireIconWidget(icons.EditorInsertChart)
	iconBoost         = wdk.RequireIconWidget(icons.ImageFlashOn)
	iconDataCenter    = wdk.RequireIconWidget(icons.ActionDNS)
	iconUserID        = wdk.RequireIconWidget(icons.ActionPermIdentity)
	iconMessages      = wdk.RequireIconWidget(icons.CommunicationChatBubbleOutline)
	iconPhone         = wdk.RequireIconWidget(icons.CommunicationCall)
	iconDevices       = wdk.RequireIconWidget(icons.DeviceDevices)
	iconChevronLeft   = wdk.RequireIconWidget(icons.NavigationChevronLeft)
	iconCompactPlayer = wdk.RequireIconWidget(icons.NavigationFullscreenExit)
	iconOpenInNew     = wdk.RequireIconWidget(icons.ActionOpenInNew)
	iconOpenInBrowser = wdk.RequireIconWidget(icons.ActionOpenInBrowser)
	iconPalette       = wdk.RequireIconWidget(icons.ImagePalette)
	iconThumbUp       = wdk.RequireIconWidget(icons.ActionThumbUp)
	iconThumbDown     = wdk.RequireIconWidget(icons.ActionThumbDown)
	iconPrivacy       = wdk.RequireIconWidget(icons.ActionLock)
	iconSecretKey     = wdk.RequireIconWidget(icons.CommunicationVPNKey)
	iconPower         = wdk.RequireIconWidget(icons.DeviceBatteryStd)
	iconGraphics      = wdk.RequireIconWidget(icons.HardwareMemory)
	iconNotifications = wdk.RequireIconWidget(icons.SocialNotifications)
	iconPlayCircle    = wdk.RequireIconWidget(icons.AVPlayCircleOutline)
	iconWidgets       = wdk.RequireIconWidget(icons.DeviceWidgets)
	iconIntegrations  = wdk.RequireIconWidget(icons.ActionSettingsInputComponent)
	iconAddAccount    = wdk.RequireIconWidget(icons.SocialPersonAdd)
	iconLogOut        = wdk.RequireIconWidget(icons.ActionExitToApp)
	iconUninstall     = wdk.RequireIconWidget(icons.ActionDeleteForever)
	iconEdit          = wdk.RequireIconWidget(icons.EditorModeEdit)
	iconLinkEdit      = wdk.RequireIconWidget(icons.ImageEdit)
	iconLinkDone      = wdk.RequireIconWidget(icons.ActionDone)
	iconReply         = wdk.RequireIconWidget(icons.ContentReply)
	iconCopy          = wdk.RequireIconWidget(icons.ContentContentCopy)
	iconLink          = wdk.RequireIconWidget(icons.ContentLink)
	iconMusic         = wdk.RequireIconWidget(icons.ImageMusicNote)
	iconPlace         = wdk.RequireIconWidget(icons.MapsPlace)
	iconSnapshot      = wdk.RequireIconWidget(icons.ImagePhotoCamera)
	iconForward       = wdk.RequireIconWidget(icons.ContentForward)
	iconDelete        = wdk.RequireIconWidget(icons.ActionDelete)
	iconClearHistory  = wdk.RequireIconWidget(icons.ContentDeleteSweep)
	iconBlock         = wdk.RequireIconWidget(icons.ContentBlock)
	iconUnblock       = wdk.RequireIconWidget(icons.ActionLockOpen)
	iconHeart         = wdk.RequireIconWidget(icons.ActionFavorite)
	iconCheck         = wdk.RequireIconWidget(icons.NavigationCheck)
	iconGIF           = wdk.RequireIconWidget(icons.ActionGIF)
	iconEditBrush     = wdk.RequireIconWidget(icons.ImageBrush)
	iconEditCrop      = wdk.RequireIconWidget(icons.ImageCrop)
	iconEditRotate    = wdk.RequireIconWidget(icons.ImageRotateLeft)
	iconEditFlip      = wdk.RequireIconWidget(icons.ImageFlip)
	iconEditUndo      = wdk.RequireIconWidget(icons.ContentUndo)
	iconEditRedo      = wdk.RequireIconWidget(icons.ContentRedo)
	iconEditSticker   = wdk.RequireIconWidget(icons.EditorInsertEmoticon)
	iconEditText      = wdk.RequireIconWidget(icons.EditorTextFields)
	iconEditShapes    = wdk.RequireIconWidget(icons.ImageCropSquare)
	iconEditPen       = wdk.RequireIconWidget(icons.EditorModeEdit)
	iconEditArrow     = wdk.RequireIconWidget(icons.NavigationArrowForward)
	iconEditMarker    = wdk.RequireIconWidget(icons.EditorHighlight)
	iconEditEraser    = wdk.RequireIconWidget(icons.ContentBackspace)
	iconEditBlur      = wdk.RequireIconWidget(icons.ImageBlurOn)
	iconEditDelete    = wdk.RequireIconWidget(icons.ActionDelete)
	iconEditCopy      = wdk.RequireIconWidget(icons.ContentContentCopy)
	iconEditCircle    = wdk.RequireIconWidget(icons.ImagePanoramaFishEye)
	iconEditStar      = wdk.RequireIconWidget(icons.ToggleStarBorder)
	iconEditBubble    = wdk.RequireIconWidget(icons.CommunicationChatBubbleOutline)
	iconEditFill      = wdk.RequireIconWidget(icons.EditorFormatColorFill)
	iconEditAlignL    = wdk.RequireIconWidget(icons.EditorFormatAlignLeft)
	iconEditAlignC    = wdk.RequireIconWidget(icons.EditorFormatAlignCenter)
	iconEditAlignR    = wdk.RequireIconWidget(icons.EditorFormatAlignRight)
	iconSelect        = wdk.RequireIconWidget(icons.ActionCheckCircle)
	iconReacted       = wdk.RequireIconWidget(icons.ActionFavoriteBorder)
	iconLiked         = wdk.RequireIconWidget(icons.ActionFavorite)
	iconMore          = wdk.RequireIconWidget(icons.NavigationMoreVert)
	iconMoreHoriz     = wdk.RequireIconWidget(icons.NavigationMoreHoriz)
	iconDownload      = wdk.RequireIconWidget(icons.FileFileDownload)

	// The actions of a channel's bottom bar.
	iconDirectMessages   = wdk.RequireIconWidget(icons.ContentCreate)
	iconDiscussion       = wdk.RequireIconWidget(icons.CommunicationChatBubbleOutline)
	iconNotificationsOn  = wdk.RequireIconWidget(icons.SocialNotificationsNone)
	iconNotificationsOff = wdk.RequireIconWidget(icons.SocialNotificationsOff)
	iconGift             = wdk.RequireIconWidget(icons.ActionCardGiftcard)

	// Polls: a quiz's explanation, a wrong answer, and the menu's items
	// that take a vote back and close a poll.
	iconSolution = wdk.RequireIconWidget(icons.ActionLightbulbOutline)
	iconAddNews  = wdk.RequireIconWidget(icons.ContentAdd)
	iconClose    = wdk.RequireIconWidget(icons.NavigationClose)
	iconRetract  = wdk.RequireIconWidget(icons.ContentUndo)
	iconStopPoll = wdk.RequireIconWidget(icons.AVStop)
	// The mini icons of a poll and a checklist in the chat list.
	iconPollMini = wdk.RequireIconWidget(icons.SocialPoll)
	iconTodoMini = wdk.RequireIconWidget(icons.ActionAssignmentTurnedIn)
)

// folderIcon picks an icon for a folder by the kinds of chats it holds.
func folderIcon(f model.Folder) wdk.IconWidget {
	if f.Emoticon != "" {
		return emojiIcon(f.Emoticon)
	}
	switch {
	case f.Contacts || f.NonContacts:
		return iconPersonal
	case f.Groups:
		return iconGroups
	case f.Channels:
		return iconKindChannel
	case f.Bots:
		return iconBots
	default:
		return iconFolder
	}
}

// emojiIcon draws an emoji in the place of an icon: a square of the size an
// icon takes, the emoji in its middle. The label alone would take a line of
// text at the top of what room there is.
func emojiIcon(emoji string) wdk.IconWidget {
	return func(gtx layout.Context, col token.MatColor) layout.Dimensions {
		side := gtx.Constraints.Min.X
		if side == 0 {
			side = gtx.Dp(24)
		}
		side = min(side, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
		macro := op.Record(gtx.Ops)
		free := gtx
		free.Constraints = layout.Constraints{Max: image.Pt(2*side, 2*side)}
		dims := label(free, emoji, token.TypestyleTitleMedium, col, 1)
		call := macro.Stop()
		at := image.Pt((side-dims.Size.X)/2, (side-dims.Size.Y)/2)
		return offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(side, side)}
		})
	}
}

// iconExternalPlayer opens a video in the external player.
var iconExternalPlayer = wdk.RequireIconWidget(icons.ActionLaunch)

// iconQRCode opens a profile's QR code: Material Symbols' qr_code, which
// the icons of golang.org/x/exp/shiny lack, drawn from its squares on the
// icon's grid of 24: three frames in the corners, and the modules of the
// fourth.
func iconQRCode(gtx layout.Context, c token.MatColor) layout.Dimensions {
	side := min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	unit := float32(side) / 24
	var path clip.Path
	path.Begin(gtx.Ops)
	rect := func(x, y, w, h float32) {
		path.MoveTo(f32.Pt(x*unit, y*unit))
		path.LineTo(f32.Pt((x+w)*unit, y*unit))
		path.LineTo(f32.Pt((x+w)*unit, (y+h)*unit))
		path.LineTo(f32.Pt(x*unit, (y+h)*unit))
		path.Close()
	}
	for _, at := range [][2]float32{{3, 3}, {13, 3}, {3, 13}} {
		x, y := at[0], at[1]
		rect(x, y, 8, 2)
		rect(x, y+6, 8, 2)
		rect(x, y+2, 2, 4)
		rect(x+6, y+2, 2, 4)
	}
	for _, at := range [][2]float32{{13, 13}, {17, 13}, {15, 15}, {19, 15}, {13, 17}, {17, 17}, {15, 19}, {19, 19}} {
		rect(at[0], at[1], 2, 2)
	}
	paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Outline{Path: path.End()}.Op())
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

// iconWallet is Telegram Desktop's Money / Wallet menu icon: an outlined
// diamond with a four-point sparkle inside, drawn on the 24x24 icon grid.
func iconWallet(gtx layout.Context, c token.MatColor) layout.Dimensions {
	return drawWalletGem(gtx, c, false)
}

// walletGem is the solid version used in prices and on collectible covers.
func walletGem(gtx layout.Context, c token.MatColor) layout.Dimensions {
	return drawWalletGem(gtx, c, true)
}

func drawWalletGem(gtx layout.Context, c token.MatColor, filled bool) layout.Dimensions {
	side := gtx.Constraints.Min.X
	if side == 0 {
		side = gtx.Dp(24)
	}
	side = min(side, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	u := float32(side) / 24
	pt := func(x, y float32) f32.Point { return f32.Pt(x*u, y*u) }

	var diamond clip.Path
	diamond.Begin(gtx.Ops)
	diamond.MoveTo(pt(6.6, 4.8))
	diamond.LineTo(pt(17.4, 4.8))
	diamond.QuadTo(pt(18.5, 4.8), pt(19.1, 5.7))
	diamond.LineTo(pt(21.1, 8.9))
	diamond.QuadTo(pt(21.7, 9.8), pt(21.0, 10.7))
	diamond.LineTo(pt(13.0, 19.3))
	diamond.QuadTo(pt(12.0, 20.3), pt(11.0, 19.3))
	diamond.LineTo(pt(3.0, 10.7))
	diamond.QuadTo(pt(2.3, 9.8), pt(2.9, 8.9))
	diamond.LineTo(pt(4.9, 5.7))
	diamond.QuadTo(pt(5.5, 4.8), pt(6.6, 4.8))
	diamond.Close()
	if !filled {
		paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Stroke{Path: diamond.End(), Width: 1.8 * u}.Op())
		diamond.Begin(gtx.Ops)
	}

	// Four-point sparkle inside the gem.
	cx, cy, r := float32(13.6), float32(10.8), float32(3.1)
	if filled {
		cx, r = 12, 4.5
	}
	// Wind the inner path backwards to cut it out of the solid diamond.
	diamond.MoveTo(pt(cx, cy-r))
	diamond.QuadTo(pt(cx, cy), pt(cx-r, cy))
	diamond.QuadTo(pt(cx, cy), pt(cx, cy+r))
	diamond.QuadTo(pt(cx, cy), pt(cx+r, cy))
	diamond.QuadTo(pt(cx, cy), pt(cx, cy-r))
	diamond.Close()
	paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Outline{Path: diamond.End()}.Op())

	return layout.Dimensions{Size: image.Pt(side, side)}
}
