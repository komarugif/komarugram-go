// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"errors"
	"log"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/security"
	"komarugram/internal/terminal"
)

// lockWidth is the most columns the form that unlocks takes.
const lockWidth = 60

// lockForm asks for the master password of the local data.
type lockForm struct {
	// page centers rows, which are above, the field and below.
	page, rows   *tview.Flex
	above, below *bar
	field        *tview.InputField
	// told and problem are the rows of above and below.
	told, problem []line
	// busy is set while the password is checked, and err is why the last one
	// was not taken: errNoPassword when it was empty.
	busy bool
	err  error
}

var errNoPassword = errors.New("no password")

func (a *App) buildLock() {
	f := &a.lock
	f.above = newBar(plain, func(int) []line { return f.told })
	f.below = newBar(plain, func(int) []line { return f.problem })
	f.field = tview.NewInputField().SetMaskCharacter('*')
	f.field.SetFieldStyle(plain.Underline(true)).SetLabelStyle(accent)
	f.field.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			a.unlock()
		case tcell.KeyEscape:
			f.field.SetText("")
		}
	})
	f.rows = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).AddItem(f.above, 0, 0, false).AddItem(f.field, 1, 0, true).
		AddItem(f.below, 0, 0, false).AddItem(nil, 0, 1, false)
	f.page = tview.NewFlex().AddItem(nil, 0, 1, false).AddItem(f.rows, 0, 0, true).AddItem(nil, 0, 1, false)
}

// unlock tries the password written.
func (a *App) unlock() {
	f := &a.lock
	password := f.field.GetText()
	if f.busy {
		return
	}
	if password == "" {
		f.err = errNoPassword
		return
	}
	f.field.SetText("")
	f.busy, f.err = true, nil
	failed := func(err error) {
		log.Printf("unlock the local data: %v", err)
		f.busy, f.err = false, err
	}
	a.do("unlock the local data", failed, func() func() {
		if err := a.Protection.Unlock(a.ctx, password); err != nil {
			return func() { failed(err) }
		}
		accounts, id, err := a.Unlocked()
		return func() {
			if err != nil {
				a.failure = err
				a.stop()
				return
			}
			f.busy, a.locked, a.Accounts = false, false, accounts
			a.open(id)
			a.setFocus()
		}
	})
}

// refreshLock lays the form out in w columns and h rows.
func (a *App) refreshLock(w, h int, l localization.Catalog) {
	f, state := &a.lock, a.Protection.State()
	width := min(w-2, lockWidth)
	add := func(rows []line, text string, style tcell.Style) []line {
		for _, row := range terminal.Wrap(text, width) {
			rows = append(rows, styled(row, style))
		}
		return rows
	}
	title := add(nil, l.T("security.unlock_title"), bold)
	f.told = append(add(append(title, line{}), l.T(state.TextKey("security.unlock_body")), plain), line{})
	f.problem = []line{{}}
	field := 1
	switch {
	case !state.Available:
		// The key cannot be unsealed without the TPM, whatever the password.
		access := a.Protection.Access()
		field, f.problem = 0, add(nil, access.Explain(l.T), failure)
		if command := access.Command(); command != "" {
			f.problem = add(append(f.problem, line{}), command, bold)
			f.problem = add(append(f.problem, line{}), l.T("security.tpm_then_relogin"), plain)
		}
	case f.busy:
		f.problem = add(f.problem, l.T("security.unlocking"), dim)
	case errors.Is(f.err, errNoPassword):
		f.problem = add(f.problem, l.T("security.empty"), failure)
	case errors.Is(f.err, security.ErrUnlockFailed):
		f.problem = add(f.problem, l.T(state.TextKey("security.failed")), failure)
	case f.err != nil:
		f.problem = add(f.problem, terminal.CleanLine(f.err.Error()), failure)
	}
	// Where all of it does not fit, the field and what is wrong stay.
	if len(f.told)+field+len(f.problem) > h {
		f.told = nil
	}
	f.field.SetLabel(l.T("security.password") + ": ").SetDisabled(f.busy || field == 0)
	f.rows.ResizeItem(f.above, len(f.told), 0).ResizeItem(f.field, field, 0).
		ResizeItem(f.below, min(len(f.problem), h-field), 0)
	f.page.ResizeItem(f.rows, width, 0)
}
