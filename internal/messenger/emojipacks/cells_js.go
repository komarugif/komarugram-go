// SPDX-License-Identifier: Unlicense OR MIT

package emojipacks

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall/js"
	"time"
)

// cutTimeout is how long the worker may take over one sprite.
const cutTimeout = 30 * time.Second

// cutCells cuts and packs the cells of a set in a worker of the page's:
// here it would hold the page's only thread for seconds. A browser whose
// workers cannot leaves it to this thread.
func cutCells(ctx context.Context, set *SpriteSet) ([]byte, []uint32, error) {
	body, offsets, err := cutCellsInWorker(ctx, set)
	if err != nil && ctx.Err() == nil {
		return cutCellsHere(ctx, set)
	}
	return body, offsets, err
}

func cutCellsInWorker(ctx context.Context, set *SpriteSet) ([]byte, []uint32, error) {
	for _, name := range []string{"Worker", "OffscreenCanvas", "CompressionStream"} {
		if !js.Global().Get(name).Truthy() {
			return nil, nil, errors.New("the browser has no " + name)
		}
	}
	replies := make(chan js.Value, 1)
	failed := make(chan string, 1)
	onMessage := js.FuncOf(func(_ js.Value, args []js.Value) any {
		select {
		case replies <- args[0].Get("data"):
		default:
		}
		return nil
	})
	defer onMessage.Release()
	onError := js.FuncOf(func(_ js.Value, args []js.Value) any {
		reason := "the worker did not start"
		if message := args[0].Get("message"); message.Type() == js.TypeString {
			reason = message.String()
		}
		select {
		case failed <- reason:
		default:
		}
		return nil
	})
	defer onError.Release()
	worker := js.Global().Get("Worker").New("cells.js")
	defer func() {
		worker.Set("onmessage", nil)
		worker.Set("onerror", nil)
		worker.Call("terminate")
	}()
	worker.Set("onmessage", onMessage)
	worker.Set("onerror", onError)

	var body []byte
	offsets := make([]uint32, 1, set.count+1)
	per := set.layout.Columns * set.layout.Rows
	for i, name := range set.layout.Images {
		count := min(per, set.count-i*per)
		if count <= 0 {
			break
		}
		data, err := os.ReadFile(filepath.Join(set.dir, name))
		if err != nil {
			return nil, nil, err
		}
		sprite := js.Global().Get("Uint8Array").New(len(data))
		js.CopyBytesToJS(sprite, data)
		worker.Call("postMessage", map[string]any{
			"bytes": sprite, "cell": set.layout.Cell, "columns": set.layout.Columns, "count": count,
		}, []any{sprite.Get("buffer")})
		var reply js.Value
		timeout := time.NewTimer(cutTimeout)
		select {
		case reply = <-replies:
		case reason := <-failed:
			err = errors.New(reason)
		case <-timeout.C:
			err = errors.New("the worker is silent")
		case <-ctx.Done():
			err = ctx.Err()
		}
		timeout.Stop()
		if err != nil {
			return nil, nil, err
		}
		if reason := reply.Get("error"); reason.Truthy() {
			return nil, nil, errors.New(reason.String())
		}
		sizes := make([]byte, 4*count)
		packed := reply.Get("body")
		length := packed.Length()
		if reply.Get("sizes").Length() != len(sizes) {
			return nil, nil, errors.New("the worker cut another number of cells")
		}
		js.CopyBytesToGo(sizes, reply.Get("sizes"))
		at := len(body)
		body = append(body, make([]byte, length)...)
		js.CopyBytesToGo(body[at:], packed)
		for ; len(sizes) > 0; sizes = sizes[4:] {
			offsets = append(offsets, offsets[len(offsets)-1]+binary.LittleEndian.Uint32(sizes))
		}
		if int(offsets[len(offsets)-1]) != len(body) {
			return nil, nil, errors.New("the worker's cells do not add up")
		}
	}
	return body, offsets, nil
}
