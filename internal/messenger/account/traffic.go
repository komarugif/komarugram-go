// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"encoding/binary"

	"github.com/gotd/td/mt"
	"github.com/gotd/td/mtproto"
	"github.com/gotd/td/tg"

	"komarugram/internal/traffic"
)

// gotd calls the same tracer on main, media-only, foreign DC and CDN
// connections. dcpool can fall back to the main connection, so adding
// download or RPC counters on top of this would count transfers twice.
type wireUsage struct {
	meter   *traffic.Meter
	account string
}

func (w wireUsage) OnEvent(mtproto.WireEvent) {}
func (w wireUsage) OnMessage(m mtproto.WireMessage, body []byte) {
	var delta traffic.Counts
	countBody(&delta, m.Direction, body)
	w.meter.Add(w.account, delta)
}

func charge(c *traffic.Counts, dir mtproto.WireDirection, k traffic.Category, n int) {
	switch dir {
	case mtproto.WireIn:
		c[k].Received += int64(n)
	case mtproto.WireOut:
		c[k].Sent += int64(n)
	}
}

// A container carries an 8-byte header and a bare 16-byte header per
// child. Charge just those headers to service. Never unpack gzip, copy
// content or follow nested containers in this synchronous callback.
func countBody(c *traffic.Counts, dir mtproto.WireDirection, b []byte) {
	if len(b) < 8 || binary.LittleEndian.Uint32(b) != mt.MsgContainerTypeID {
		charge(c, dir, bodyKind(b), len(b))
		return
	}
	count := binary.LittleEndian.Uint32(b[4:])
	charge(c, dir, traffic.Service, 8)
	b = b[8:]
	for ; count > 0 && len(b) >= 16; count-- {
		n := binary.LittleEndian.Uint32(b[12:])
		if uint64(n) > uint64(len(b)-16) {
			break
		}
		charge(c, dir, traffic.Service, 16)
		b = b[16:]
		charge(c, dir, bodyKind(b[:n]), int(n))
		b = b[n:]
	}
	charge(c, dir, traffic.Service, len(b))
}

var serviceTypes = mt.TypesMap()

func bodyKind(b []byte) traffic.Category {
	if len(b) < 4 {
		return traffic.Service
	}
	id := binary.LittleEndian.Uint32(b)
	if id == mt.RPCResultTypeID && len(b) >= 16 {
		id = binary.LittleEndian.Uint32(b[12:])
	}
	switch id {
	case tg.UploadGetCDNFileRequestTypeID, tg.UploadCDNFileTypeID, tg.UploadCDNFileReuploadNeededTypeID, tg.UploadGetCDNFileHashesRequestTypeID, tg.UploadReuploadCDNFileRequestTypeID:
		return traffic.CDN
	case tg.UploadGetFileRequestTypeID, tg.UploadGetWebFileRequestTypeID, tg.UploadGetFileHashesRequestTypeID, tg.UploadSaveFilePartRequestTypeID, tg.UploadSaveBigFilePartRequestTypeID, tg.UploadFileTypeID, tg.UploadWebFileTypeID, tg.UploadFileCDNRedirectTypeID:
		return traffic.Files
	case mt.GzipPackedTypeID:
		return traffic.Telegram
	}
	if _, ok := serviceTypes[id]; ok {
		return traffic.Service
	}
	return traffic.Telegram
}
