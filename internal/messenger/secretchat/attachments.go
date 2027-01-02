// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"math"
	"path"
	"strings"
	"time"

	"github.com/gotd/td/tg/e2e"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/savefile"
)

func mediaTTL(ttl int, f *model.MessageMedia) int {
	if ttl > 0 && f != nil && f.Duration > 0 && f.Duration <= 7*24*time.Hour {
		return max(ttl, int(math.Ceil(f.Duration.Seconds()))+1)
	}
	return ttl
}

func stickerAttributes(f *model.MessageMedia) []e2e.DocumentAttributeClass {
	var set e2e.InputStickerSetClass = &e2e.InputStickerSetEmpty{}
	if s := f.StickerSet; s != nil && s.ShortName != "" {
		set = &e2e.InputStickerSetShortName{ShortName: s.ShortName}
	}
	return []e2e.DocumentAttributeClass{&e2e.DocumentAttributeSticker{Alt: f.Emoji, Stickerset: set}, &e2e.DocumentAttributeImageSize{W: f.Width, H: f.Height}}
}

func (m *mutation) attach(msg *e2e.DecryptedMessage, u Upload) error {
	if u.Contact != nil {
		c := u.Contact
		if len(c.Phone)+len(c.FirstName)+len(c.LastName) > 1024 {
			return refused("the contact is too long")
		}
		msg.SetMedia(&e2e.DecryptedMessageMediaContact{PhoneNumber: c.Phone, FirstName: c.FirstName, LastName: c.LastName, UserID: int(c.UserID)})
		if err := m.storeAttachment(msg.RandomID, u.Attachment, fileRef{}, nil); err != nil {
			return err
		}
		return m.queue(msg)
	}
	if p := u.Place; p != nil {
		if !(math.Abs(p.Lat) <= 90 && math.Abs(p.Long) <= 180) || len(p.Title)+len(p.Address) > 1024 {
			return refused("invalid place")
		}
		if p.Title != "" {
			msg.SetMedia(&e2e.DecryptedMessageMediaVenue{Lat: p.Lat, Long: p.Long, Title: p.Title, Address: p.Address})
		} else {
			msg.SetMedia(&e2e.DecryptedMessageMediaGeoPoint{Lat: p.Lat, Long: p.Long})
		}
		if err := m.storeAttachment(msg.RandomID, u.Attachment, fileRef{}, nil); err != nil {
			return err
		}
		return m.queue(msg)
	}
	f := u.Media
	if f == nil || f.Size <= 0 || f.Size > MaxFileSize || u.sealed == nil && int64(len(u.Data)) != f.Size || len(f.Preview) > 20000 || len(f.Waveform) > 1024 || len(f.FileName)+len(f.MIMEType)+len(f.Title)+len(f.Performer)+len(f.Emoji) > 4096 {
		return refused("the file or its description is too large")
	}
	if s := u.Sticker; s != nil {
		ref := fileRef{Sticker: s}
		if u.Kind != model.MessageSticker || !ref.valid(f.Size) {
			return refused("invalid sticker")
		}
		msg.SetMedia(&e2e.DecryptedMessageMediaExternalDocument{ID: s.ID, AccessHash: s.AccessHash, DCID: s.DC, Date: int(m.now), Size: int(f.Size), MimeType: f.MIMEType, Thumb: &e2e.PhotoSizeEmpty{Type: "s"}, Attributes: stickerAttributes(f)})
		if err := m.storeAttachment(msg.RandomID, u.Attachment, ref, u.Data); err != nil {
			return err
		}
		return m.queue(msg)
	}
	var r fileRef
	var body []byte
	var err error
	if u.sealed != nil {
		// Copies: the message may have to be written again.
		r = *u.sealed
		r.Key, r.IV = bytes.Clone(r.Key), bytes.Clone(r.IV)
	} else {
		r, body, err = sealFile(u.Data)
	}
	if err != nil {
		return err
	}
	defer clear(r.Key)
	defer clear(r.IV)
	w, h := f.Width, f.Height
	duration := int(math.Ceil(f.Duration.Seconds()))
	if u.Group != 0 {
		msg.SetGroupedID(u.Group)
	}
	switch u.Kind {
	case model.MessagePhoto:
		msg.SetMedia(&e2e.DecryptedMessageMediaPhoto{Thumb: f.Preview, ThumbW: u.ThumbW, ThumbH: u.ThumbH, W: w, H: h, Size: int(f.Size), Key: r.Key, Iv: r.IV})
	default:
		attrs := []e2e.DocumentAttributeClass{&e2e.DocumentAttributeFilename{FileName: f.FileName}}
		switch u.Kind {
		case model.MessageMusic, model.MessageVoice:
			attrs = append(attrs, &e2e.DocumentAttributeAudio{Voice: u.Kind == model.MessageVoice, Duration: duration, Title: f.Title, Performer: f.Performer, Waveform: f.Waveform})
		case model.MessageGIF, model.MessageVideo, model.MessageRound:
			if u.Kind == model.MessageGIF {
				attrs = append(attrs, &e2e.DocumentAttributeAnimated{})
			}
			if strings.HasPrefix(f.MIMEType, "video/") {
				attrs = append(attrs, &e2e.DocumentAttributeVideo{RoundMessage: u.Kind == model.MessageRound, Duration: duration, W: w, H: h})
			} else {
				attrs = append(attrs, &e2e.DocumentAttributeImageSize{W: w, H: h})
			}
		case model.MessageSticker:
			attrs = append(attrs, stickerAttributes(f)...)
		case model.MessageFile:
		default:
			return refused("this kind of file is not supported")
		}
		msg.SetMedia(&e2e.DecryptedMessageMediaDocument46{Thumb: f.Preview, ThumbW: u.ThumbW, ThumbH: u.ThumbH, MimeType: f.MIMEType, Size: int(f.Size), Key: r.Key, Iv: r.IV, Attributes: attrs})
	}
	// Encode the layer before the local key copies are cleared.
	if err := m.storeAttachment(msg.RandomID, u.Attachment, r, body); err != nil {
		return err
	}
	return m.queue(msg)
}

func fileAttributes(a *Attachment, attrs []e2e.DocumentAttributeClass) {
	f := a.Media
	var sticker, animated bool
	for _, attr := range attrs {
		switch v := attr.(type) {
		case *e2e.DocumentAttributeFilename:
			f.FileName = savefile.SafeName(path.Base(strings.ReplaceAll(v.FileName, "\\", "/")))
		case *e2e.DocumentAttributeImageSize:
			f.Width, f.Height = v.W, v.H
		case *e2e.DocumentAttributeAnimated:
			animated = true
		case *e2e.DocumentAttributeSticker:
			sticker = true
			f.Emoji = v.Alt
			if set, ok := v.Stickerset.(*e2e.InputStickerSetShortName); ok && set.ShortName != "" && len(set.ShortName) <= 128 {
				f.StickerSet = &model.StickerSetRef{Type: "short_name", ShortName: set.ShortName}
			}
		case *e2e.DocumentAttributeSticker23:
			sticker = true
		case *e2e.DocumentAttributeVideo:
			a.Kind = model.MessageVideo
			if v.RoundMessage {
				a.Kind = model.MessageRound
			}
			f.Width, f.Height, f.Duration = v.W, v.H, time.Duration(v.Duration)*time.Second
		case *e2e.DocumentAttributeVideo23:
			a.Kind = model.MessageVideo
			f.Width, f.Height, f.Duration = v.W, v.H, time.Duration(v.Duration)*time.Second
		case *e2e.DocumentAttributeAudio:
			a.Kind = model.MessageMusic
			if v.Voice {
				a.Kind = model.MessageVoice
			}
			f.Duration, f.Title, f.Performer, f.Waveform = time.Duration(v.Duration)*time.Second, v.Title, v.Performer, v.Waveform
		case *e2e.DocumentAttributeAudio45:
			a.Kind = model.MessageMusic
			f.Duration, f.Title, f.Performer = time.Duration(v.Duration)*time.Second, v.Title, v.Performer
		case *e2e.DocumentAttributeAudio23:
			a.Kind = model.MessageVoice
			f.Duration = time.Duration(v.Duration) * time.Second
		}
	}
	if animated {
		a.Kind = model.MessageGIF
	}
	if sticker {
		a.Kind = model.MessageSticker
	}
}

func incomingAttachment(p buffered, media e2e.DecryptedMessageMediaClass) (Attachment, fileRef, string, bool) {
	var a Attachment
	var ref fileRef
	var caption string
	f := &model.MessageMedia{FileName: "file"}
	switch v := media.(type) {
	case *e2e.DecryptedMessageMediaContact:
		if len(v.PhoneNumber)+len(v.FirstName)+len(v.LastName) > 1024 {
			return a, ref, "", false
		}
		a.Contact = &model.Contact{Phone: v.PhoneNumber, FirstName: v.FirstName, LastName: v.LastName, UserID: int64(v.UserID)}
	case *e2e.DecryptedMessageMediaGeoPoint:
		a.Place = &model.Place{Lat: v.Lat, Long: v.Long}
	case *e2e.DecryptedMessageMediaVenue:
		a.Place = &model.Place{Lat: v.Lat, Long: v.Long, Title: v.Title, Address: v.Address}
	case *e2e.DecryptedMessageMediaPhoto:
		a.Kind, a.Media = model.MessagePhoto, f
		f.Width, f.Height, f.Size, f.MIMEType, f.FileName, f.Preview = v.W, v.H, int64(v.Size), "image/jpeg", "photo.jpg", v.Thumb
		ref.Key, ref.IV, caption = v.Key, v.Iv, v.Caption
	case *e2e.DecryptedMessageMediaVideo:
		a.Kind, a.Media = model.MessageVideo, f
		f.Width, f.Height, f.Size, f.MIMEType, f.FileName, f.Preview, f.Duration = v.W, v.H, int64(v.Size), v.MimeType, "video.mp4", v.Thumb, time.Duration(v.Duration)*time.Second
		ref.Key, ref.IV, caption = v.Key, v.Iv, v.Caption
	case *e2e.DecryptedMessageMediaAudio:
		a.Kind, a.Media = model.MessageVoice, f
		f.Size, f.MIMEType, f.FileName, f.Duration = int64(v.Size), v.MimeType, "voice.ogg", time.Duration(v.Duration)*time.Second
		ref.Key, ref.IV = v.Key, v.Iv
	case *e2e.DecryptedMessageMediaDocument46:
		a.Kind, a.Media = model.MessageFile, f
		f.Size, f.MIMEType, f.Preview = int64(v.Size), v.MimeType, v.Thumb
		ref.Key, ref.IV, caption = v.Key, v.Iv, v.Caption
		fileAttributes(&a, v.Attributes)
	case *e2e.DecryptedMessageMediaDocument:
		a.Kind, a.Media = model.MessageFile, f
		f.Size, f.MIMEType, f.Preview = v.Size, v.MimeType, v.Thumb
		ref.Key, ref.IV, caption = v.Key, v.Iv, v.Caption
		fileAttributes(&a, v.Attributes)
	case *e2e.DecryptedMessageMediaExternalDocument:
		a.Media = f
		f.Size, f.MIMEType = int64(v.Size), v.MimeType
		fileAttributes(&a, v.Attributes)
		if a.Kind != model.MessageSticker || p.File != nil {
			return a, ref, "", false
		}
		ref.Sticker = &StickerDocument{ID: v.ID, AccessHash: v.AccessHash, DC: v.DCID}
	default:
		return a, ref, "", false
	}
	if a.Place != nil && (!(math.Abs(a.Place.Lat) <= 90 && math.Abs(a.Place.Long) <= 180) || len(a.Place.Title)+len(a.Place.Address) > 1024) {
		return a, ref, "", false
	}
	if a.Media != nil {
		ref.Remote = p.File
		if (p.File == nil && ref.Sticker == nil) || !ref.valid(f.Size) || f.Width < 0 || f.Height < 0 || f.Width > 32768 || f.Height > 32768 || f.Duration < 0 || f.Duration > 7*24*time.Hour || len(f.FileName)+len(f.MIMEType)+len(f.Title)+len(f.Performer)+len(f.Emoji) > 4096 || len(f.Waveform) > 1024 || !validText(caption) {
			return a, ref, "", false
		}
		if len(f.Preview) > 20000 {
			f.Preview = nil
		}
	}
	return a, ref, caption, true
}
