// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"strings"
	"unicode"
)

// Ephemeral describes a private message shown inside another chat. Its
// wire id belongs to the store, never to the ordinary message actions.
type Ephemeral struct {
	Receiver string
	CanReply bool
	Anchored bool
}

var (
	ErrEphemeralGone        = errors.New("private message unavailable")
	ErrEphemeralUnsupported = errors.New("private messages require one message without a schedule")
	ErrEphemeralUnknown     = errors.New("cannot verify bot command visibility")
)

// PrivateCommands lets the composer keep private replies and commands out
// of cloud drafts. The store resolves the recipient again before sending.
type PrivateCommands interface {
	PrivateCommand(chat int64, text string) (private, known bool)
}

// Report options and their opaque codes come from Telegram, including
// the decision whether a comment is required.
type EphemeralReport struct {
	Title              string
	Options            []EphemeralOption
	Comment            []byte
	Optional, Reported bool
}

type EphemeralOption struct {
	Text string
	Code []byte
}

type EphemeralReporter interface {
	ReportEphemeral(context.Context, MessageKey, []byte, string) (EphemeralReport, error)
}

func ParseBotCommand(text string) (command, username string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		text = text[:i]
	}
	command, username, qualified := strings.Cut(text[1:], "@")
	if command == "" || qualified && username == "" {
		return "", ""
	}
	for _, r := range command + username {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			return "", ""
		}
	}
	return command, username
}
