// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strconv"
	"strings"
	"sync"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type walletRecoveryPhase uint8

const (
	walletRecoveryConfirm walletRecoveryPhase = iota
	walletRecoveryLoading
	walletRecoveryPassword
	walletRecoveryShown
	walletRecoveryFailed
)

type walletRecoveryDialog struct {
	modal
	revision      uint64
	phase         walletRecoveryPhase
	submit, close surface
	password      *textField
	invalid       bool
	failure       *model.WalletPhraseFailure
	job           *walletRecoveryJob
	phrase        []byte
	shaper        *text.Shaper
	list          widget.List
}

type walletRecoveryJob struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	ready  bool
	phrase []byte
	err    error
}

func (d *walletRecoveryDialog) open(revision uint64) {
	d.dismiss()
	d.revision = revision
	d.phase = walletRecoveryConfirm
	d.modal.Open()
}

// dismiss drops the dialog's phrase, text shaper, and any pending reply.
func (d *walletRecoveryDialog) dismiss() bool {
	if !d.modal.Shown() && d.job == nil && d.password == nil && d.phrase == nil {
		return false
	}
	if d.job != nil {
		d.job.cancel()
		d.job.mu.Lock()
		clear(d.job.phrase)
		d.job.phrase = nil
		d.job.mu.Unlock()
	}
	if d.password != nil {
		d.password.Clear()
	}
	clear(d.phrase)
	*d = walletRecoveryDialog{}
	return true
}

func (d *walletRecoveryDialog) start(source model.WalletRecovery, password []byte, invalidate func()) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &walletRecoveryJob{cancel: cancel}
	d.job, d.phase = job, walletRecoveryLoading
	d.modal.field, d.modal.focus = nil, true
	revision := d.revision
	go func() {
		finish := func(phrase []byte, err error) {
			job.mu.Lock()
			if ctx.Err() != nil {
				clear(phrase)
			} else {
				job.ready, job.phrase, job.err = true, phrase, err
			}
			job.mu.Unlock()
			if invalidate != nil {
				invalidate()
			}
		}
		defer crash.Recover("wallet recovery", func(p *crash.Panic) { finish(nil, p) })
		defer clear(password)
		phrase, err := source.WalletRecoveryPhrase(ctx, revision, password)
		finish(phrase, err)
	}()
}

func (d *walletRecoveryDialog) update(gtx layout.Context, account model.WalletAccount, source model.WalletRecovery, invalidate func()) {
	d.modal.Update(gtx, false)
	if d.modal.closing || d.close.Clicked(gtx) || !account.RecoveryAvailable || account.RecoveryRevision != d.revision {
		d.dismiss()
		return
	}
	switch d.phase {
	case walletRecoveryConfirm:
		if d.submit.Clicked(gtx) && source != nil {
			d.start(source, nil, invalidate)
		}
	case walletRecoveryLoading:
		d.updateResult()
	case walletRecoveryPassword:
		clicked, submitted := d.submit.Clicked(gtx), d.password.Submitted(gtx)
		if (clicked || submitted) && source != nil && d.password.editor.Len() > 0 {
			var password bytes.Buffer
			password.Grow(d.password.editor.Len())
			_, _ = d.password.editor.WriteTo(&password)
			d.password.Clear()
			d.password = nil
			d.start(source, password.Bytes(), invalidate)
		}
	}
}

func (d *walletRecoveryDialog) updateResult() {
	job := d.job
	job.mu.Lock()
	ready, phrase, err := job.ready, job.phrase, job.err
	job.phrase = nil
	job.mu.Unlock()
	if !ready {
		return
	}
	job.cancel()
	d.job = nil
	switch {
	case errors.Is(err, model.ErrWalletPhrasePassword), errors.Is(err, model.ErrWalletPhrasePasswordInvalid):
		clear(phrase)
		d.phase = walletRecoveryPassword
		d.invalid = errors.Is(err, model.ErrWalletPhrasePasswordInvalid)
		d.password = newTextField('•', "")
		d.modal.field, d.modal.focus = &d.password.editor, true
	case err != nil || len(phrase) == 0:
		clear(phrase)
		d.phase = walletRecoveryFailed
		errors.As(err, &d.failure)
	default:
		d.phase, d.phrase = walletRecoveryShown, phrase
		d.shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	}
}

func (d *walletRecoveryDialog) layout(gtx layout.Context, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	d.modal.Update(gtx, false)
	if d.modal.closing {
		d.dismiss()
		return
	}
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("wallet.phrase_intro_title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.layoutBody(gtx, l)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.layoutActions(gtx, l)
				}),
			)
		}, defaultCardPadding)
	})
	if !shown || d.modal.closing {
		d.dismiss()
	}
}

func (d *walletRecoveryDialog) layoutBody(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	switch d.phase {
	case walletRecoveryPassword:
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("wallet.phrase_password"), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
			}),
			vspace(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return d.password.Layout(gtx, l.T("login.title_password"), d.invalid)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !d.invalid {
					return layout.Dimensions{}
				}
				return label(gtx, l.T("login.password_invalid"), token.TypestyleBodySmall, sc.Error.Color, 0)
			}),
		)
	case walletRecoveryShown:
		return d.layoutWords(gtx)
	case walletRecoveryFailed:
		return d.layoutFailure(gtx, l)
	}
	message := "wallet.phrase_warning"
	switch d.phase {
	case walletRecoveryLoading:
		message = "wallet.phrase_loading"
	}
	return label(gtx, l.T(message), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
}

func (d *walletRecoveryDialog) layoutFailure(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	f := d.failure
	if f == nil {
		return label(gtx, l.T("wallet.phrase_failed"), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
	}
	var lines []string
	if f.DC == 0 || len(f.Holders) == 0 {
		lines = append(lines, walletRecoveryDetail(l, f.DC, f.Bytes, f.Detail))
	}
	for _, holder := range f.Holders {
		lines = append(lines, walletRecoveryDetail(l, holder.DC, holder.Bytes, holder.Detail))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("wallet.phrase_stage_"+string(f.Stage)), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, strings.Join(lines, "\n"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		}),
	)
}

func walletRecoveryDetail(l localization.Catalog, dc, size int, code string) string {
	var details []string
	if dc > 0 {
		details = append(details, "DC "+strconv.Itoa(dc))
	}
	if code != "" {
		details = append(details, code)
	}
	if size > 0 {
		details = append(details, l.Format("wallet.phrase_encrypted_bytes", map[string]string{"size": strconv.Itoa(size)}))
	}
	return strings.Join(details, " · ")
}

func (d *walletRecoveryDialog) layoutActions(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	closeText, submitText := l.T("frozen.close"), ""
	switch d.phase {
	case walletRecoveryConfirm:
		closeText, submitText = l.T("account.cancel"), l.T("wallet.keys_show_phrase")
	case walletRecoveryPassword:
		closeText, submitText = l.T("account.cancel"), l.T("editor.continue")
	case walletRecoveryLoading:
		closeText = l.T("account.cancel")
	}
	return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return textButton(gtx, &d.close, closeText)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if submitText == "" {
				return layout.Dimensions{}
			}
			return textButton(gtx, &d.submit, submitText)
		}),
	)
}

func (d *walletRecoveryDialog) layoutWords(gtx layout.Context) layout.Dimensions {
	// Keep the phrase out of the window's shared text cache.
	theme := *wdk.GetMaterialTheme(gtx)
	theme.TextShaper = d.shaper
	gtx.Values = maps.Clone(gtx.Values)
	wdk.InitMaterialThemeInContext(gtx, &theme)
	gtx.Constraints.Min.Y = 0
	gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(340))
	words := bytes.Fields(d.phrase)
	columns := 2
	if gtx.Constraints.Max.X < gtx.Dp(270) {
		columns = 1
	}
	d.list.Axis = layout.Vertical
	return d.list.Layout(gtx, (len(words)+columns-1)/columns, func(gtx layout.Context, row int) layout.Dimensions {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layoutRecoveryWord(gtx, words, row*columns)
			}),
			layout.Flexed(float32(columns-1), func(gtx layout.Context) layout.Dimensions {
				if columns == 1 {
					return layout.Dimensions{}
				}
				return layoutRecoveryWord(gtx, words, row*columns+1)
			}),
		)
	})
}

func layoutRecoveryWord(gtx layout.Context, words [][]byte, index int) layout.Dimensions {
	if index >= len(words) {
		return layout.Dimensions{}
	}
	return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, strconv.Itoa(index+1)+". "+string(words[index]), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 1)
	})
}
