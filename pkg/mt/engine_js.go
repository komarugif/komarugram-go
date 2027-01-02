// SPDX-License-Identifier: Unlicense OR MIT

//go:build js

package mt

import "context"

// Supported is false in a browser: a translator there needs a worker of its own,
// which there is none of yet.
func Supported() bool { return false }

// Engine is never made in a browser.
type Engine struct{}

func Open(context.Context, []byte, string) (*Engine, error) { return nil, ErrUnsupported }

func (*Engine) Close() {}

type Pair struct{}

func (*Engine) Pair(context.Context, Files) (*Pair, error) { return nil, ErrUnsupported }
func (*Pair) Translate(context.Context, string, func(string)) (string, error) {
	return "", ErrUnsupported
}
func (*Pair) Close() {}
