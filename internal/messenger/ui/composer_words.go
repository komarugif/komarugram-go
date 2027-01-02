// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strings"
	"unicode/utf8"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// spokenWords is what the user says while a voice message records, over the
// composer: a click puts it into the message field, and the recording goes.
type spokenWords struct {
	click  surface
	fade   wdk.FloatTween
	height heightTransition
	// text is the one drawn, which stays while it fades out.
	text    string
	loading loadingIndicator
}

const (
	// wordsLines is how many of the last lines show, and wordsShown how many
	// of the last characters are laid out for them.
	wordsLines = 4
	wordsShown = 600
	wordsPad   = unit.Dp(10)
)

// updateWords takes the click on the text, and the text once it is whole. It
// reports whether the recording is the text's: nothing else is done with it then.
func (c *messageComposer) updateWords(gtx layout.Context, l localization.Catalog) bool {
	r := c.recording
	d := r.dictation
	if d == nil {
		return false
	}
	if r.taken {
		select {
		case text := <-d.done:
			c.takeWords(r, text, l)
		default:
		}
		return true
	}
	if !c.words.click.Clicked(gtx) || d.shown() == "" || !c.permissions(c.chat).Allows(model.SendText) {
		return false
	}
	r.taken = true
	c.control.cancelHold()
	c.control.phase = recordFinalizing
	recordingWorkers.Go(func() {
		// The rest of the sound is there once the recorder stopped.
		defer close(d.ended)
		defer crash.Recover("end dictation", nil)
		_, _ = r.rec.Stop()
	})
	return true
}

// takeWords puts text into the field, which was empty for the recording to begin.
func (c *messageComposer) takeWords(r *voiceRecording, text string, l localization.Catalog) {
	c.recording = nil
	c.control.phase = recordIdle
	d := c.draft(r.chat)
	if text == "" {
		d.err = errorText(l.T("history.transcript_empty"))
		return
	}
	d.editor.SetText(text)
	n := utf8.RuneCountInString(text)
	d.editor.SetCaret(n, n)
}

// errorText is an error that is its own text.
type errorText string

func (e errorText) Error() string { return string(e) }

// tail is the end of text, of some n characters, from the beginning of a word.
func tail(text string, n int) string {
	skip := utf8.RuneCountInString(text) - n
	if skip <= 0 {
		return text
	}
	for i := range text {
		if skip--; skip < 0 {
			text = text[i:]
			break
		}
	}
	if _, rest, ok := strings.Cut(text, " "); ok {
		text = rest
	}
	return "…" + text
}

// layoutWords draws the text at the bottom of area, over the composer.
func (c *messageComposer) layoutWords(gtx layout.Context, area image.Rectangle, classic bool, backdrop *blurBackdrop, l localization.Catalog) {
	w := &c.words
	taken := false
	said := ""
	if r := c.recording; r != nil {
		said, taken = r.dictation.shown(), r.taken
	}
	w.fade.Duration = token.DurationShort4
	shown := w.fade.AnimateFor(gtx, wdk.AnimationMenu, boolFloat(said != ""))
	if said != "" {
		w.text = said
	} else if shown == 0 {
		w.text, w.height = "", heightTransition{}
		return
	}
	sc := scheme(gtx)
	if said == "" || taken {
		gtx = gtx.Disabled()
	}
	gap := gtx.Dp(replyGap)
	if classic {
		gap = 0
	}
	area.Max.Y = max(0, area.Max.Y-gap)
	padX, pad := gtx.Dp(16), gtx.Dp(wordsPad)
	text := gtx
	text.Constraints = layout.Constraints{Max: image.Pt(max(0, area.Dx()-2*padX), 1<<20)}
	macro := op.Record(gtx.Ops)
	words := label(text, tail(w.text, wordsShown), token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
	wordsCall := macro.Stop()
	// As many whole lines as show, which is less than so many lines of one.
	macro = op.Record(gtx.Ops)
	lines := label(text, strings.Repeat("A\n", wordsLines-1)+"A", token.TypestyleBodyLarge, sc.Surface.OnColor, 0).Size.Y
	macro.Stop()
	macro = op.Record(gtx.Ops)
	hint := layout.Flex{Alignment: layout.Middle}.Layout(text,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !taken {
				return layout.Dimensions{}
			}
			return layout.Inset{Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return w.loading.sized(gtx, l, 14) })
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			key := "speech.take"
			if taken {
				key = "speech.taking"
			}
			return label(gtx, l.T(key), token.TypestyleLabelMedium, sc.Primary.Color, 1)
		}),
	)
	hintCall := macro.Stop()
	visible := min(words.Size.Y, lines)
	space := gtx.Dp(4)
	height := w.height.Value(gtx, min(area.Max.Y, visible+space+hint.Size.Y+2*pad), true)
	rect := image.Rect(area.Min.X, area.Max.Y-height, area.Max.X, area.Max.Y)
	if rect.Empty() {
		return
	}
	defer paint.PushOpacity(gtx.Ops, shown).Pop()
	inRect(gtx, rect, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		radius := gtx.Dp(16)
		if classic {
			radius = 0
		}
		composerShadow(gtx, classic, image.Rectangle{Max: size}, radius)
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		composerFill(gtx, classic, backdrop, size, rect.Min, sc.SurfaceContainerHigh, radius)
		if classic {
			fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
		}
		style := surfaceStyle{radius: radius, background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: l.T("speech.take")}
		return w.click.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			// The newest words are at the bottom, over the hint; the older
			// go under the top edge.
			bottom := size.Y - pad - hint.Size.Y - space
			top := max(pad, bottom-visible)
			func() {
				defer clip.Rect{Min: image.Pt(0, top), Max: image.Pt(size.X, bottom)}.Push(gtx.Ops).Pop()
				defer op.Offset(image.Pt(padX, bottom-words.Size.Y)).Push(gtx.Ops).Pop()
				wordsCall.Add(gtx.Ops)
			}()
			defer op.Offset(image.Pt(padX, size.Y-pad-hint.Size.Y)).Push(gtx.Ops).Pop()
			hintCall.Add(gtx.Ops)
			return layout.Dimensions{Size: size}
		})
	})
}
