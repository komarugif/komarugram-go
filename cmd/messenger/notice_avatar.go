// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"time"

	"komarugram/internal/messenger/model"
)

func noticeAvatar(chat int64, source func(int64) (model.Message, bool), localMedia func(context.Context, model.Message) ([]byte, error)) image.Image {
	msg, ok := source(chat)
	if !ok || msg.Media == nil {
		return nil
	}
	// This runs on the store's notification path. Use the local cache or
	// the peer's preview so a network fetch cannot delay message updates.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if data, err := localMedia(ctx, msg); err == nil {
		if avatar := decodeNoticeAvatar(data); avatar != nil {
			return avatar
		}
	}

	return decodeNoticeAvatar(msg.Media.Preview)
}

func decodeNoticeAvatar(data []byte) image.Image {
	r := bytes.NewReader(data)
	cfg, _, err := image.DecodeConfig(r)
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1024 || cfg.Height > 1024 {
		return nil
	}
	r.Reset(data)
	avatar, _, err := image.Decode(r)
	if err != nil {
		return nil
	}
	return avatar
}
