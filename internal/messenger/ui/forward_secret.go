// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/secretview"
)

// Forwarding to the account's secret chats, beside the others in the picker.
// They take copies, without who the messages are from.

func isSecret(c model.Chat) bool { return c.Kind == model.KindSecret }

// recipientTitle names c, a chat to send to: a secret one by its peer.
func recipientTitle(l localization.Catalog, c model.Chat) string {
	if isSecret(c) {
		return secretview.Title(l, c)
	}
	return l.ChatTitle(c)
}

// recipientAvatar is whose avatar c has.
func recipientAvatar(c model.Chat) (int64, model.ChatKind) {
	if isSecret(c) && c.SecretPeer != 0 {
		return c.SecretPeer, model.KindUser
	}
	return c.ID, c.Kind
}

// askSecret reads which secret chats there are, in the background.
func (f *forwardPicker) askSecret() {
	f.secret, f.secrets, f.forced = nil, nil, false
	source, ok := f.source.(model.SecretForwarder)
	if !ok || f.noSecret || !f.several() || len(f.parts) == 0 {
		return
	}
	found, invalidate := make(chan []model.Chat, 1), f.invalidate
	f.secrets = found
	go func() {
		defer crash.Recover("secret chats to forward to", func(*crash.Panic) { found <- nil })
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		found <- source.SecretRecipients(ctx)
		if invalidate != nil {
			invalidate()
		}
	}()
}

// secretTakes tells whether a secret chat takes all that is forwarded.
func (f *forwardPicker) secretTakes() bool {
	return !slices.ContainsFunc(f.parts, func(m model.Message) bool { return !model.SecretForwardable(m) })
}

// forceCopies leaves the author out, and takes the choice away, while all the
// chats picked are secret; the choice made comes back with another chat.
func (f *forwardPicker) forceCopies(on bool) {
	if f.mustDropAuthor() || on == f.forced {
		return
	}
	if on && f.options.DropAuthor {
		// Chosen already: it stays so for other chats too.
		return
	}
	f.forced, f.options.DropAuthor = on, on
	if on {
		f.dropAuthor.SetValues([]string{"author"})
		f.dropAuthor.Disable()
		return
	}
	f.dropAuthor.SetValues(nil)
	f.dropAuthor.Enable()
	if f.omitAlbumCaptions == nil {
		f.options.DropCaptions = false
		f.dropCaptions.SetValues(nil)
	}
}

func forwardToSecret(ctx context.Context, source any, parts []model.Message, to int64, options model.ForwardOptions) error {
	forwarder, ok := source.(model.SecretForwarder)
	if !ok {
		return model.ErrSecretForward
	}
	return forwarder.ForwardToSecret(ctx, parts, to, options)
}

func forwardErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrSecretForward):
		return l.T("history.forward_secret_refused")
	case errors.Is(err, model.ErrMediaTooLarge):
		return l.T("secret_chat.too_large")
	case errors.Is(err, secretchat.ErrUnsupported):
		return l.T("secret_chat.format_unsupported")
	case errors.Is(err, secretchat.ErrOperation), errors.Is(err, secretchat.ErrNotReady):
		return secretSendErrorText(err, false, l)
	}
	return composerErrorText(err, l)
}

// secretSendErrorText tells why a message did not go to a secret chat: what
// the user can act on in words, anything else as it is.
func secretSendErrorText(err error, offline bool, l localization.Catalog) string {
	switch {
	case offline:
		return l.T("secret_chat.offline")
	case errors.Is(err, model.ErrMediaTooLarge):
		return l.T("secret_chat.too_large")
	case errors.Is(err, secretchat.ErrUnsupported):
		return l.T("secret_chat.format_unsupported")
	case errors.Is(err, secretchat.ErrNotReady):
		return l.T("secret_chat.negotiating")
	}
	return l.Format("secret_chat.send_failed", map[string]string{"error": composerErrorText(err, l)})
}

// drawSecretMark draws the lock over the lower right of an avatar of size.
func drawSecretMark(gtx layout.Context, size image.Point, background token.MatColor) {
	px := gtx.Dp(14)
	defer op.Offset(size.Sub(image.Pt(px, px))).Push(gtx.Ops).Pop()
	fillRounded(gtx, background, image.Pt(px, px), px/2)
	exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconPrivacy(gtx, secretAccent(gtx)) })
}
