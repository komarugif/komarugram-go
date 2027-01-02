// SPDX-License-Identifier: Unlicense OR MIT

// Package mt translates text on the device with tinytranslate
// (https://github.com/dkaraush/tinytranslate, Apache-2.0) in the WebAssembly sandbox,
// in one thread. The module and its models are not in this repository: whoever
// uses the package gives the module's bytes and the paths of the models.
//
// The model takes text with the few tags of Telegram's formatting, and puts them
// where they belong in the translation:
//
//	<b> <i> <u> <s> <spoiler> <blockquote>    formatting
//	<a href="1">text</a>                      a link whose text is translated
//	<a href="2" />                            a link in itself, up to 16 in a text
//	<emoji doc-id="3">x</emoji>               something to be left as it is, up to 32
//
// with numbers of the caller's. What else looks like a tag is text to it.
package mt

import "errors"

var (
	// ErrUnsupported is returned where the sandbox cannot compile.
	ErrUnsupported = errors.New("mt: not supported here")
	// ErrClosed is returned by an engine closed, or whose module failed.
	ErrClosed = errors.New("mt: the engine is closed")
)

// Files are the models that translate from a language into another, unpacked.
type Files struct {
	// FromWords and FromIn are of the language translated from, IntoWords and
	// IntoOut of the one translated into.
	FromWords, FromIn, IntoWords, IntoOut string
}
