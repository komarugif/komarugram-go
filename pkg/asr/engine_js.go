// SPDX-License-Identifier: Unlicense OR MIT

//go:build js

package asr

import "context"

// Supported is false in a browser: a recognizer there needs a worker of its
// own, which there is none of yet.
func Supported() bool { return false }

// Engine is never made in a browser.
type Engine struct{}

func Open(context.Context, []byte, Files) (*Engine, error) { return nil, ErrUnsupported }

func (*Engine) Close()              {}
func (*Engine) Languages() []string { return nil }

func (*Engine) Detect(context.Context, []float32, []string) (string, float32, error) {
	return "", 0, ErrUnsupported
}

type Recording struct{}

func (*Engine) NewRecording(context.Context, string) (*Recording, error) { return nil, ErrUnsupported }
func (*Recording) Push(context.Context, []float32) ([]Word, error)       { return nil, ErrUnsupported }
func (*Recording) Finish(context.Context) ([]Word, error)                { return nil, ErrUnsupported }
func (*Recording) Close()                                                {}

type Session struct{}

func (*Engine) NewSession(context.Context, string) (*Session, error) { return nil, ErrUnsupported }
func (*Session) Push(context.Context, []float32) error               { return ErrUnsupported }
func (*Session) Finish(context.Context) error                        { return ErrUnsupported }
func (*Session) Words() []Word                                       { return nil }
func (*Session) Close()                                              {}
