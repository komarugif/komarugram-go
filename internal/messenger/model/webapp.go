// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// WebViewKind is how a Mini App is asked for, which decides what Telegram
// tells the bot about the user.
type WebViewKind int

const (
	// WebViewInline is a button under a message, or a keyboard's WebView
	// button: messages.requestWebView, from the chat the button is in.
	WebViewInline WebViewKind = iota
	// WebViewSimple is a keyboard's SimpleWebView button:
	// messages.requestSimpleWebView, which tells the bot nothing of the user.
	WebViewSimple
	// WebViewMenu is the bot's menu button beside the composer: like
	// WebViewInline, from the bot menu.
	WebViewMenu
	// WebViewMain is a bot's Main Mini App (messages.requestMainWebView),
	// used for example by the Wallet entry in the main menu.
	WebViewMain
	// WebViewSwitch opens a button above inline results.
	WebViewSwitch
)

// WebViewRequest asks Telegram for the link that opens a bot's Mini App.
type WebViewRequest struct {
	Kind WebViewKind
	// Chat is the chat the button is in, and Bot the bot's user id.
	Chat, Bot int64
	// BotUsername names the bot when Bot is not known yet (for example,
	// Wallet's bot from appConfig).
	BotUsername string
	// URL is the button's; empty for the bot's menu button without one.
	URL        string
	StartParam string
	// Theme is the colors the app is told, as JSON.
	Theme string
}

// WebView is Telegram's answer: the link to open, whose fragment holds the
// user's init data.
type WebView struct {
	// Bot is the resolved user id, even for launches by username.
	Bot       int64
	BotInline bool
	URL       string
	// QueryID names an inline launch, which is kept alive with
	// ProlongWebView while it is open; 0 for a simple one.
	QueryID int64
}

// WebViewStore is a Store that can ask for Mini Apps.
type WebViewStore interface {
	RequestWebView(ctx context.Context, req WebViewRequest) (WebView, error)
	// ProlongWebView tells Telegram that an inline launch is still open.
	ProlongWebView(ctx context.Context, req WebViewRequest, queryID int64) error
	// SendWebViewData sends what a keyboard button's Mini App hands over
	// (Telegram.WebApp.sendData) to its bot.
	SendWebViewData(ctx context.Context, bot int64, buttonText, data string) error
}

// WebAppStore is a Store that does what a running Mini App asks of Telegram.
type WebAppStore interface {
	// InvokeWebAppMethod calls a method Telegram keeps for Mini Apps, such as
	// those of CloudStorage. params and the result are JSON; what Telegram
	// refuses is a WebAppError.
	InvokeWebAppMethod(ctx context.Context, bot int64, method, params string) (string, error)
	// BotMayWrite tells whether the bot may message the user already, and
	// LetBotWrite lets it.
	BotMayWrite(ctx context.Context, bot int64) (bool, error)
	LetBotWrite(ctx context.Context, bot int64) error
	// SharePhone sends the bot the user's own contact.
	SharePhone(ctx context.Context, bot int64) error
	// BotInMenu tells whether the user added the bot to the menu of
	// attachments, or the main one: only such bots are given the clipboard.
	BotInMenu(ctx context.Context, bot int64) (bool, error)
}

// WebAppError is what Telegram answers a Mini App's method with when it
// refuses it, as the app is told it.
type WebAppError string

func (e WebAppError) Error() string { return string(e) }

// URLAuthRequest is what a login with Telegram asks of the user: what
// Telegram answers messages.requestUrlAuth with, for the user to confirm.
// Sites ask for it with the login widget of oauth.telegram.org, which a
// client answers in the user's stead.
type URLAuthRequest struct {
	// Domain is the site the login is for, or, when IsApp, the app's
	// VerifiedAppName (empty for an unverified one).
	Domain, VerifiedAppName string
	IsApp                   bool
	// Bot is the bot the site logs in by, and BotName its first name.
	Bot     int64
	BotName string
	// WriteAccess: the bot asks to message the user. PhoneNumber: the site
	// asks for the user's phone number too.
	WriteAccess, PhoneNumber bool
	// MatchCodes are the codes one of which the site shows on its login
	// page, which the user picks; MatchCodesFirst says the picking comes
	// before the rest of the confirmation.
	MatchCodesFirst bool
	MatchCodes      []string
	// Browser, Platform, IP and Region say where the request came from,
	// which Telegram reports for the user to check it is them.
	Browser, Platform, IP, Region string
}

// URLAuth is Telegram's answer to a login request. Request is what the user
// is asked to confirm; URL is where the login is already complete, to open
// as the site's; Default says the URL is not Telegram's to authorize and is
// to be opened as it came.
type URLAuth struct {
	Request *URLAuthRequest
	URL     string
	Default bool
}

// URLAuthStore is a Store that logs its user into sites with Telegram's
// login widget, by messages.requestUrlAuth and what follows it. url is the
// tg://oauth link the widget gives, and origin the scheme://host of the page
// it is embedded in, which Telegram binds the login to.
type URLAuthStore interface {
	// RequestURLAuth asks Telegram to authorize the login, as the site's
	// widget would.
	RequestURLAuth(ctx context.Context, url, origin string) (URLAuth, error)
	// AcceptURLAuth completes the login the user confirmed, and returns
	// where it is complete at.
	AcceptURLAuth(ctx context.Context, url string, allowWrite, sharePhone bool, matchCode string) (URLAuth, error)
	// DeclineURLAuth tells Telegram the user refused the login.
	DeclineURLAuth(ctx context.Context, url string) error
}

// BotMenu is the button a bot puts beside the composer: it opens the URL as
// a Mini App.
type BotMenu struct {
	Text, URL string
}

// BotInfo is what a bot chat knows of its bot besides the chat itself.
type BotInfo struct {
	Commands []BotCommand
	// Menu is the menu button, nil if the bot has none that opens an app.
	Menu *BotMenu
}

// BotInfoSource is a Store that knows the bots the account has a chat with.
type BotInfoSource interface {
	// BotInfo returns what the bot chat is with tells: empty until it is read,
	// which starts on the first call and redraws the window when done.
	BotInfo(chat int64) BotInfo
}

// WalletConfig is what Telegram's client configuration says about Wallet, as
// Telegram Desktop's AppConfig::walletAvailable and oldWalletBotUsername.
type WalletConfig struct {
	Available       bool
	BotUsername     string
	MinimumTransfer uint64
	GaslessMinimum  uint64
}

// WalletSource is a Store that knows whether Wallet is offered for the account.
type WalletSource interface {
	Wallet() WalletConfig
}
