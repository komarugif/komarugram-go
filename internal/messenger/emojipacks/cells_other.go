// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package emojipacks

import "context"

// cutCells cuts and packs the cells of a set.
func cutCells(ctx context.Context, set *SpriteSet) ([]byte, []uint32, error) {
	return cutCellsHere(ctx, set)
}
