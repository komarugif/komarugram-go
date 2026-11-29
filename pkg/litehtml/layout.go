// SPDX-License-Identifier: Unlicense OR MIT

package litehtml

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
)

// Layout is a Renderer as pkg/widget's Host takes one (widget.Renderer):
// the protocol's messages in and out as JSON text, so that the Host lays its
// widget out with twidget and the script's layout queries are answered from
// the document the validated ops built. The Renderer is the caller's: it is
// painted, given input, and closed apart from the Layout.
type Layout struct {
	ctx context.Context
	r   *Renderer

	mu  sync.Mutex
	qid int
}

// NewLayout lays a widget out with r; ctx is that of every call into it.
func NewLayout(ctx context.Context, r *Renderer) *Layout { return &Layout{ctx: ctx, r: r} }

// Renderer is the renderer the widget is laid out with.
func (l *Layout) Renderer() *Renderer { return l.r }

// Send gives the renderer one host → renderer message, and answers the
// renderer → host messages it sent back, each as it came. A theme message
// also sets the scheme the document's prefers-color-scheme follows.
func (l *Layout) Send(msg string) ([]string, error) {
	var out []Message
	var theme struct {
		Type  string `json:"type"`
		Theme struct {
			ColorScheme string `json:"colorScheme"`
		} `json:"theme"`
	}
	if json.Unmarshal([]byte(msg), &theme) == nil && theme.Type == "theme" {
		got, err := l.r.SetTheme(l.ctx, theme.Theme.ColorScheme == "dark")
		if err != nil {
			return nil, err
		}
		out = got
	}
	got, err := l.r.Receive(l.ctx, []byte(msg))
	if err != nil {
		return nil, err
	}
	out = append(out, got...)
	raw := make([]string, len(out))
	for i, m := range out {
		raw[i] = string(m.Raw)
	}
	return raw, nil
}

// Answer answers a query alone, cleaned by the validator, for a host that
// gives the renderer nothing else; the renderer's other messages are left.
func (l *Layout) Answer(query string) (string, []byte) {
	l.mu.Lock()
	l.qid++
	qid := l.qid
	l.mu.Unlock()
	out, err := l.r.Receive(l.ctx, []byte(fmt.Sprintf(`{"type":"query","qid":%d,"query":%s}`, qid, query)))
	if err != nil {
		return `{"error":"dead"}`, nil
	}
	for _, m := range out {
		if m.Type != "result" {
			continue
		}
		var res struct {
			QID    json.Number     `json:"qid"`
			Result json.RawMessage `json:"result"`
			Binary *string         `json:"binaryBase64"`
		}
		if json.Unmarshal(m.Raw, &res) != nil || res.QID.String() != strconv.Itoa(qid) {
			continue
		}
		var binary []byte
		if res.Binary != nil {
			binary, _ = base64.StdEncoding.DecodeString(*res.Binary)
		}
		if res.Result == nil {
			return "null", binary
		}
		return string(res.Result), binary
	}
	return `{"error":"no answer"}`, nil
}
