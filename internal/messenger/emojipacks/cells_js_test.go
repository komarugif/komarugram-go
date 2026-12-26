// SPDX-License-Identifier: Unlicense OR MIT

package emojipacks

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"io"
	"path/filepath"
	"syscall/js"
	"testing"
)

// The cells cut by the worker are those Go cuts, and a cancelled
// installation does not go on here. It needs a page: docs/BUILD_WEB.md.
func TestWorkerCutsTheCells(t *testing.T) {
	if !js.Global().Get("Worker").Truthy() || !js.Global().Get("document").Truthy() {
		t.Skip("no page with workers")
	}
	catalog, sprites, _ := testCatalog(t)
	set, err := OpenSprites(filepath.Join(catalog, "sprites"), sprites)
	if err != nil {
		t.Fatal(err)
	}
	body, offsets, err := cutCellsInWorker(context.Background(), set)
	if err != nil {
		t.Fatal(err)
	}
	if len(offsets) != set.count+1 || int(offsets[set.count]) != len(body) {
		t.Fatalf("%d offsets up to %d for %d cells of %d bytes", len(offsets), offsets[len(offsets)-1], set.count, len(body))
	}
	here, at, err := cutCellsHere(context.Background(), set)
	if err != nil {
		t.Fatal(err)
	}
	unpack := func(body []byte, offsets []uint32, id int) []byte {
		pix, err := io.ReadAll(flate.NewReader(bytes.NewReader(body[offsets[id]:offsets[id+1]])))
		if err != nil {
			t.Fatalf("cell %d: %v", id, err)
		}
		return pix
	}
	for id := range set.count {
		if !bytes.Equal(unpack(body, offsets, id), unpack(here, at, id)) {
			t.Errorf("cell %d is not the one Go cuts", id)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := cutCells(ctx, set); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
