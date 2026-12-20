// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/gotd/td/mt"
	"github.com/gotd/td/mtproto"
	"github.com/gotd/td/tg"

	"komarugram/internal/traffic"
)

func TestWireUsage(t *testing.T) {
	words := func(v ...uint32) []byte {
		var b []byte
		for _, w := range v {
			b = binary.LittleEndian.AppendUint32(b, w)
		}
		return b
	}
	m := traffic.New()
	m.Register("a", "", time.Now())
	w := wireUsage{m, "a"}
	body := words(mt.MsgContainerTypeID, 3,
		0, 0, 0, 20, mt.RPCResultTypeID, 0, 0, tg.UploadCDNFileTypeID, 0,
		0, 0, 0, 4, mt.MsgsAckTypeID,
		0, 0, 0, 8, mt.GzipPackedTypeID, 0)
	w.OnMessage(mtproto.WireMessage{Direction: mtproto.WireIn}, body)
	w.OnMessage(mtproto.WireMessage{Direction: mtproto.WireOut}, words(tg.UploadSaveFilePartRequestTypeID, 0))
	got := m.Snapshot("a", false).Counts
	if got != (traffic.Counts{traffic.Service: {Received: 60}, traffic.CDN: {Received: 20}, traffic.Files: {Sent: 8}, traffic.Telegram: {Received: 8}}) {
		t.Fatal(got)
	}
	for i := range len(body) + 1 {
		var c traffic.Counts
		countBody(&c, mtproto.WireIn, body[:i])
		if c.Total().Received != int64(i) {
			t.Fatal(i, c)
		}
	}
}
