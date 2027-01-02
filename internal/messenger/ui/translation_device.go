// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/indicator"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/translation"
)

// deviceTranslateTime is how long a text may take on the device: a long one, on a slow
// machine, waiting for others.
const deviceTranslateTime = 5 * time.Minute

// translateTools translate on the device for a window, when the user chose it. The
// languages and the translator are the process's (translation.Service).
type translateTools struct {
	service *translation.Service
	prefs   func() preferences.Translation
	// get offers to download the languages a translation lacks.
	get        languageDownload
	invalidate func()
	ctx        context.Context
	cancel     context.CancelFunc
	unwatch    func()
}

// translationDir is where the languages are kept, as speechDir.
func translationDir(prefs *preferences.Store) string {
	if dir := prefs.DataDir("translation"); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "komarugram-go-demo", "translation")
}

func newTranslateTools(service *translation.Service, prefs func() preferences.Translation, invalidate func()) *translateTools {
	ctx, cancel := context.WithCancel(context.Background())
	t := &translateTools{service: service, prefs: prefs, invalidate: invalidate, ctx: ctx, cancel: cancel, unwatch: service.Watch(invalidate)}
	t.get.service = service
	return t
}

// close ends what is being translated for the window.
func (t *translateTools) close() {
	if t != nil {
		t.cancel()
		t.unwatch()
	}
}

// ready tells whether the device has a language: the choice is open then.
func (t *translateTools) ready() bool {
	return t != nil && translation.Supported() && len(t.service.Installed()) > 0
}

// device tells whether texts are translated here, and not by Telegram.
func (t *translateTools) device() bool { return t.ready() && t.prefs().Device }

// lacks are the languages to be downloaded to translate from one into another; ok is
// false for one the device cannot translate.
func (t *translateTools) lacks(from, into string) (codes []string, ok bool) {
	return t.service.Missing(from, into)
}

// Why a text is not translated on the device.
var errTranslateUnknown = errors.New("the language is not told")

type (
	// translateSame: the text is in the language asked for.
	translateSame struct{ code string }
	// translateUnsupported: there is no model of the language.
	translateUnsupported struct{ code string }
	// translateLacks: the languages are to be downloaded.
	translateLacks struct{ codes []string }
)

func (e translateSame) Error() string        { return "the text is in " + e.code }
func (e translateUnsupported) Error() string { return "no model of " + e.code }
func (e translateLacks) Error() string       { return "no " + strings.Join(e.codes, ", ") + " here" }

// translateError is what the user is told of err.
func translateError(l localization.Catalog, err error) string {
	var same translateSame
	var unsupported translateUnsupported
	switch {
	case errors.Is(err, errTranslateUnknown):
		return l.T("translation.unknown")
	case errors.As(err, &same):
		return strings.ReplaceAll(l.T("translation.same"), "{language}", settingrules.LanguageInText(l, same.code))
	case errors.As(err, &unsupported):
		return strings.ReplaceAll(l.T("translation.no_model"), "{language}", settingrules.LanguageInText(l, unsupported.code))
	}
	return l.T("translate.failed")
}

// translate translates a text here. Its language is told unless from names it.
func (t *translateTools) translate(ctx context.Context, text translation.Text, told func(translation.Coming)) (model.TranslatedText, error) {
	ctx, cancel := context.WithTimeout(ctx, deviceTranslateTime)
	defer cancel()
	defer context.AfterFunc(t.ctx, cancel)()
	if text.From == "" {
		from, err := detectLanguage(ctx, text.Text)
		if err != nil {
			return model.TranslatedText{}, err
		}
		if from == "" {
			return model.TranslatedText{}, errTranslateUnknown
		}
		text.From = from
	}
	if text.From == text.Into {
		return model.TranslatedText{}, translateSame{text.From}
	}
	lacks, ok := t.lacks(text.From, text.Into)
	if !ok {
		for _, code := range []string{text.From, text.Into} {
			if _, ok := t.service.Catalog().Language(code); !ok {
				return model.TranslatedText{}, translateUnsupported{code}
			}
		}
	}
	if len(lacks) > 0 {
		return model.TranslatedText{}, translateLacks{lacks}
	}
	return t.service.Translate(ctx, text, told)
}

// messages translates the texts of messages, which are in the languages from, "" for
// those not told, and nil for none of them; live is told of each as it comes.
func (t *translateTools) messages(ctx context.Context, messages []model.Message, from []string, into string, private bool, live *liveTranslations) ([]model.TranslatedText, error) {
	out := make([]model.TranslatedText, len(messages))
	for i, m := range messages {
		text := translation.Text{Into: into, Text: m.Text, Entities: m.Entities, Private: private}
		if from != nil {
			text.From = from[i]
		}
		var err error
		if out[i], err = t.translate(ctx, text, func(c translation.Coming) { live.tell(m.Key, c) }); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// languageDownload is the dialog that downloads the languages a translation lacks, and
// goes on with it once they are there.
type languageDownload struct {
	service *translation.Service
	modal   modal
	codes   []string
	then    func()
	started bool
	size    int64
	bar     *indicator.Indicator
	ok      surface
	cancel  surface
}

// open asks to download the languages; then, if not nil, is called in a frame, once
// they are there.
func (d *languageDownload) open(codes []string, then func()) {
	d.codes, d.then, d.started = slices.Clone(codes), then, false
	d.size = d.service.DownloadSize(codes...)
	d.bar = indicator.Linear()
	d.modal.Open()
}

// state is how far the download is, and why it failed.
func (d *languageDownload) state() (share float32, active bool, err error) {
	var done int64
	downloads := d.service.Downloads()
	left := int64(0)
	for _, code := range d.codes {
		if v := downloads[code]; v.Active {
			active = true
			left += v.Total - v.Done
		} else if v.Err != nil {
			err = v.Err
		}
	}
	if done = d.size - left; d.size > 0 {
		share = min(max(float32(done)/float32(d.size), 0), 1)
	}
	return share, active, err
}

func (d *languageDownload) layout(gtx layout.Context, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	share, active, err := d.state()
	if !d.modal.closing {
		if missing, _ := d.service.Missing(d.codes...); len(missing) == 0 {
			d.modal.Close()
			if d.then != nil {
				d.then()
			}
		}
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		if d.ok.Clicked(gtx) && !active {
			d.started = true
			for _, code := range d.codes {
				if !d.service.State(code).Installed {
					d.service.Download(code)
				}
			}
			share, active, err = d.state()
		}
	}
	if !active {
		d.modal.confirms(&d.ok.click)
	}
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			var names []string
			for _, code := range d.codes {
				names = append(names, settingrules.LanguageInText(l, code))
			}
			text := l.Format("translation.need", map[string]string{"languages": strings.Join(names, ", "), "size": sizeText(l, d.size)})
			rows := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("translation.languages"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}),
			}
			switch {
			case active:
				rows = append(append(rows, vspace(16)), progressRows(d.bar, l.T("translation.downloading"), share)...)
			case err != nil && d.started:
				rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("translation.failed")+": "+mediaErrorText(err), token.TypestyleBodyMedium, sc.Error.Color, 3)
				}))
			}
			rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					buttons := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &d.cancel, l.T("history.cancel"))
					})}
					if !active {
						buttons = append(buttons, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &d.ok, l.T("emojipacks.download"))
						}))
					}
					return layout.Flex{}.Layout(gtx, buttons...)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}, defaultCardPadding)
	})
	if !shown || d.modal.closing {
		// Closed before they came: nothing goes on, and what it began ends.
		if missing, _ := d.service.Missing(d.codes...); len(missing) > 0 && d.started {
			for _, code := range missing {
				d.service.Cancel(code)
			}
		}
		d.started, d.then = false, nil
	}
}
