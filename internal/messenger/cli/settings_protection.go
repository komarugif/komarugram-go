// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"log"
	"strconv"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/passwordstrength"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/settingrules"
)

// protectionPage encrypts the local data with a master password, or decrypts
// them. Another client that has an account open keeps it from both.
func (a *App) protectionPage() *page {
	busy := ""
	failed := false
	// run does work, a switch of the protection, which nothing interrupts: it
	// rewrites what is kept.
	run := func(key string, work func(ctx context.Context) error) {
		busy, failed, a.switching = key, false, true
		ended := func(err error) {
			busy, a.switching = "", false
			if failed = err != nil; failed {
				log.Printf("local data protection: %v", err)
			}
		}
		a.do("local data protection", ended, func() func() {
			err := work(context.Background())
			return func() { ended(err) }
		})
	}
	enable := func(l localization.Catalog) {
		a.settings.ask(question{label: l.T("security.password"), secret: true, hint: l.T("security.forgotten"), done: func(password string) string {
			if password == "" {
				return l.T("security.empty")
			}
			strength := l.T("security.strength_" + strconv.Itoa(passwordstrength.Estimate(password).Level))
			a.settings.ask(question{label: l.T("security.confirm"), secret: true, hint: strength, done: func(again string) string {
				if again != password {
					return l.T("security.mismatch")
				}
				run("security.enabling", func(ctx context.Context) error { return a.Protection.Enable(ctx, password) })
				return ""
			}})
			return ""
		}})
	}
	disable := func(l localization.Catalog) {
		a.settings.ask(question{label: l.T("security.password"), secret: true, hint: l.T("security.decrypt_body"), done: func(password string) string {
			if password == "" {
				return l.T("security.empty")
			}
			run("security.decrypting", func(ctx context.Context) error { return a.Protection.Disable(ctx, password) })
			return ""
		}})
	}
	return &page{title: titled("security.local_title"), rows: func(l localization.Catalog) []row {
		state := a.Protection.State()
		if busy != "" || state.Busy {
			if busy == "" {
				return []row{words(l.T("security.unlocking"))}
			}
			return []row{words(l.T(busy)), words(l.T("cli.protection_busy"))}
		}
		status := "security.off"
		switch {
		case state.Enabled && state.Hardware:
			status = "security.on"
		case state.Enabled:
			status = "security.on_password"
		case !state.Available:
			status = "security.unavailable"
		}
		rows := []row{heading(l.T(status)), words(l.T(state.TextKey("security.explanation")))}
		if failed {
			rows = append(rows, warn(protectionProblem(l, state)))
		}
		switch {
		case state.SecretChats:
			rows = append(rows, words(l.T(state.TextKey("security.secret_recovery"))), words(l.T("security.decrypt_secret_chats")))
		case state.Enabled:
			rows = append(rows, words(l.T("security.recovery_warning")), row{text: l.T("security.decrypt"), alert: true, act: func(int) error { disable(l); return nil }})
		case state.Available:
			access := a.Protection.Access()
			switch access.Kind {
			case security.AccessMissing, security.AccessNoRule, security.AccessNoGroup, security.AccessRelogin:
				if !state.Hardware {
					rows = append(rows, words(access.Explain(l.T)), words(l.T("security.tpm_instead")))
				}
			}
			rows = append(rows, do(l.T("security.enable"), func() { enable(l) }))
		default:
			access := a.Protection.Access()
			rows = append(rows, words(access.Explain(l.T)))
			if command := access.Command(); command != "" {
				rows = append(rows, words(command), words(l.T("security.tpm_then_relogin")))
			}
			rows = append(rows, do(l.T("security.check_again"), a.Protection.Recheck))
		}
		return rows
	}}
}

// protectionProblem says why the protection was not switched.
func protectionProblem(l localization.Catalog, state security.State) string {
	switch {
	case state.InUse:
		return l.T("security.in_use")
	case state.NoRoom > 0:
		return l.Format("security.no_room", map[string]string{"size": settingrules.SizeText(l, state.NoRoom)})
	}
	return l.T(state.TextKey("security.failed"))
}
