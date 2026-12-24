// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

// What an app asks of Telegram (CloudStorage and the like), and of the user:
// a popup of its own, to be written to by the bot, the phone number, the
// clipboard. The last three are the client's to ask, in its own window: a
// page could draw the same question, and answer it.

// methodsAtOnce is how many of an app's methods Telegram is asked at a time.
const methodsAtOnce = 4

// QuestionKind is what an app asks of the user.
type QuestionKind int

const (
	// AskPopup is a popup of the app's, with its own words and buttons.
	AskPopup QuestionKind = iota
	// AskWrite lets the bot message the user, and AskPhone sends it the
	// user's phone number.
	AskWrite
	AskPhone
	// AskClipboard gives the app the text on the clipboard: the answer's Text.
	AskClipboard
)

// Question is one thing an app asks of the user.
type Question struct {
	Kind QuestionKind
	// App is the title of the app, and Shown the app itself where the
	// client's window shows it.
	App   string
	Shown *Shown
	// Title, Text and Buttons are a popup's.
	Title, Text string
	Buttons     []PopupButton

	ctx    context.Context
	once   sync.Once
	answer func(Reply)
}

// Reply is what the user said to a Question: No is that they closed it.
type Reply struct {
	No bool
	// Button is the id of the popup's button pressed.
	Button string
	// Text is the clipboard's.
	Text string
}

// PopupButton is a button of an app's popup. Type is "default", "destructive",
// or "ok", "close" and "cancel", which have no Text: the client words them.
type PopupButton struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Text string `json:"text"`
}

// Reply answers the question, once; it does not wait.
func (q *Question) Reply(r Reply) {
	q.once.Do(func() {
		if q.answer == nil {
			return
		}
		go func() {
			defer crash.Recover("mini app question", nil)
			q.answer(r)
		}()
	})
}

// Done is closed once the app that asked is gone.
func (q *Question) Done() <-chan struct{} {
	if q.ctx == nil {
		return nil
	}
	return q.ctx.Done()
}

// WhenDone has f called once the app that asked is gone, until stop.
func (q *Question) WhenDone(f func()) (stop func() bool) {
	if q.ctx == nil {
		return func() bool { return true }
	}
	return context.AfterFunc(q.ctx, f)
}

// QuestionForTest makes q a question of no app, answered to answer.
func QuestionForTest(q *Question, answer func(Reply)) *Question {
	q.answer = answer
	return q
}

// Words are the client's own on the buttons of an app's popup, for where the
// page draws them.
type Words struct {
	OK, Close, Cancel string
}

// on returns b with a text.
func (w Words) on(b PopupButton) PopupButton {
	switch b.Type {
	case "ok":
		b.Text = w.OK
	case "close":
		b.Text = w.Close
	case "cancel":
		b.Text = w.Cancel
	}
	return b
}

// own reports whether e came from the bot's app itself, and not from another
// site's page in a frame of it.
func (a *run) own(e miniapp.Event) bool {
	return a.launch.Request.Bot != 0 && (e.Origin == "" || e.Origin == a.app.PageOrigin())
}

// reply answers the page that asked with e, and no other that took its place.
func (a *run) reply(e miniapp.Event, eventType, data string) {
	if e.Frame == "" {
		a.send(eventType, data)
		return
	}
	ctx, cancel := context.WithTimeout(a.r.ctx, 10*time.Second)
	defer cancel()
	_ = a.app.SendTo(ctx, e.Frame, e.Origin, eventType, data)
}

// requestID is the req_id of a request, as it came: a text or a number.
func requestID(e miniapp.Event) (json.RawMessage, bool) {
	var data struct {
		ID json.RawMessage `json:"req_id"`
	}
	err := json.Unmarshal([]byte(e.Data), &data)
	return data.ID, err == nil && len(data.ID) > 0
}

// answerRequest answers e, which has a req_id, with one more field.
func (a *run) answerRequest(e miniapp.Event, eventType string, id json.RawMessage, field string, value json.RawMessage) {
	data, err := json.Marshal(map[string]json.RawMessage{"req_id": id, field: value})
	if err == nil {
		a.reply(e, eventType, string(data))
	}
}

// aside does work that waits for Telegram, for the loop to go on.
func (a *run) aside(what string, work func(ctx context.Context)) {
	a.r.wg.Add(1)
	go func() {
		defer crash.Recover(what, nil)
		defer a.r.wg.Done()
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		work(ctx)
	}()
}

// invoke calls a method Telegram keeps for apps, such as CloudStorage's.
func (a *run) invoke(e miniapp.Event) {
	id, ok := requestID(e)
	if !ok {
		return
	}
	const event = "custom_method_invoked"
	fail := func(code string) {
		a.answerRequest(e, event, id, "error", json.RawMessage(jsonString(code)))
	}
	var data struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal([]byte(e.Data), &data)
	if a.r.methods == nil || !a.own(e) || data.Method == "" {
		fail("METHOD_INVALID")
		return
	}
	params := "{}"
	if p := strings.TrimSpace(string(data.Params)); strings.HasPrefix(p, "{") {
		params = p
	}
	a.aside("mini app method", func(ctx context.Context) {
		select {
		case a.methods <- struct{}{}:
			defer func() { <-a.methods }()
		case <-ctx.Done():
			return
		}
		result, err := a.r.methods.InvokeWebAppMethod(ctx, a.launch.Request.Bot, data.Method, params)
		var refused model.WebAppError
		switch {
		case errors.As(err, &refused):
			fail(string(refused))
		case err != nil:
			fail("REQUEST_FAILED")
		case !json.Valid([]byte(result)):
			fail("RESPONSE_INVALID")
		default:
			a.answerRequest(e, event, id, "result", json.RawMessage(result))
		}
	})
}

// ask has the client ask the user, and answer do what follows. One question is
// asked at a time: it reports false when another is, or none can be.
func (a *run) ask(q *Question, answer func(Reply)) bool {
	if a.r.hooks.Ask == nil || !a.asking.CompareAndSwap(false, true) {
		return false
	}
	q.App, q.Shown, q.ctx = a.launch.Title, a.shown, a.ctx
	q.answer = func(r Reply) {
		// What follows may be another question.
		a.asking.Store(false)
		answer(r)
	}
	a.r.hooks.Ask(q)
	return true
}

// writeAccess answers whether the bot may message the user, whom it asks.
func (a *run) writeAccess(e miniapp.Event) {
	tell := func(status string) {
		a.reply(e, "write_access_requested", `{"status":"`+status+`"}`)
	}
	if a.r.methods == nil || !a.own(e) {
		tell("cancelled")
		return
	}
	bot := a.launch.Request.Bot
	a.aside("mini app write access", func(ctx context.Context) {
		if ok, err := a.r.methods.BotMayWrite(ctx, bot); err == nil && ok {
			tell("allowed")
			return
		}
		asked := a.ask(&Question{Kind: AskWrite}, func(r Reply) {
			if r.No {
				tell("cancelled")
				return
			}
			a.finish(func(ctx context.Context) error { return a.r.methods.LetBotWrite(ctx, bot) }, tell, "allowed")
		})
		if !asked {
			tell("cancelled")
		}
	})
}

// phone sends the bot the user's phone number, if the user agrees.
func (a *run) phone(e miniapp.Event) {
	tell := func(status string) {
		a.reply(e, "phone_requested", `{"status":"`+status+`"}`)
	}
	bot := a.launch.Request.Bot
	if a.r.methods == nil || !a.own(e) || !a.ask(&Question{Kind: AskPhone}, func(r Reply) {
		if r.No {
			tell("cancelled")
			return
		}
		a.finish(func(ctx context.Context) error { return a.r.methods.SharePhone(ctx, bot) }, tell, "sent")
	}) {
		tell("cancelled")
	}
}

// finish does what the user agreed to, and tells the page done, or that it was
// cancelled, and the user why it failed.
func (a *run) finish(work func(ctx context.Context) error, tell func(string), done string) {
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	if err := work(ctx); err != nil {
		tell("cancelled")
		if a.ctx.Err() == nil && a.r.hooks.Failed != nil {
			a.r.hooks.Failed(err)
		}
		return
	}
	tell(done)
}

// clipboard gives the page the text on the clipboard. Telegram's clients give
// it to the bots of their menus alone, after a touch of the page, which is not
// told here: the user is asked instead.
func (a *run) clipboard(e miniapp.Event) {
	id, ok := requestID(e)
	if !ok {
		return
	}
	const event = "clipboard_text_received"
	refuse := func() { a.answerRequest(e, event, id, "data", json.RawMessage("null")) }
	if a.r.methods == nil || !a.own(e) {
		refuse()
		return
	}
	a.aside("mini app clipboard", func(ctx context.Context) {
		in, err := a.r.methods.BotInMenu(ctx, a.launch.Request.Bot)
		if err != nil || !in || !a.ask(&Question{Kind: AskClipboard}, func(r Reply) {
			if r.No {
				refuse()
				return
			}
			a.answerRequest(e, event, id, "data", json.RawMessage(jsonString(r.Text)))
		}) {
			refuse()
		}
	})
}

// popup shows a popup of the app's: around the page where the client draws
// there, and in the page elsewhere.
func (a *run) popup(e miniapp.Event) {
	var p struct {
		Title   string        `json:"title"`
		Message string        `json:"message"`
		Buttons []PopupButton `json:"buttons"`
	}
	err := json.Unmarshal([]byte(e.Data), &p)
	if err != nil || strings.TrimSpace(p.Message) == "" || len(p.Buttons) == 0 || len(p.Buttons) > 3 {
		a.send("popup_closed", "{}")
		return
	}
	if a.shown == nil {
		for i, b := range p.Buttons {
			p.Buttons[i] = a.launch.Words.on(b)
		}
		js, _ := json.Marshal(map[string]any{"title": p.Title, "text": p.Message, "buttons": p.Buttons, "theme": json.RawMessage(themeOf(a.theme))})
		a.eval(popupScript + "(" + string(js) + ")")
		return
	}
	q := &Question{Kind: AskPopup, Title: p.Title, Text: p.Message, Buttons: p.Buttons}
	if !a.ask(q, func(r Reply) {
		if r.No {
			a.send("popup_closed", "{}")
			return
		}
		a.send("popup_closed", `{"button_id":`+jsonString(r.Button)+`}`)
	}) {
		a.send("popup_closed", "{}")
	}
}

// themeOf is theme, the colors as JSON, or an empty object.
func themeOf(theme string) string {
	if !json.Valid([]byte(theme)) {
		return "{}"
	}
	return theme
}

// popupScript is a function that shows a popup over the page, which the page
// waits for: a dialog, whose Escape and shade close it with no button. Its
// texts are set as texts, never as HTML.
const popupScript = `(function (p) {
  var id = '__tg_popup';
  if (document.getElementById(id)) return;
  var t = p.theme || {}, d = document.createElement('dialog');
  d.id = id;
  d.style.cssText = 'box-sizing:border-box;width:min(340px,calc(100vw - 32px));max-height:calc(100vh - 32px);overflow:auto;' +
    'border:0;border-radius:16px;padding:20px;font:15px/1.4 system-ui,sans-serif;box-shadow:0 8px 32px rgba(0,0,0,.4)';
  d.style.background = t.secondary_bg_color || t.bg_color || '#ffffff';
  d.style.color = t.text_color || '#000000';
  var line = function (text, css) {
    var el = document.createElement('div');
    el.textContent = text;
    el.style.cssText = 'white-space:pre-wrap;overflow-wrap:anywhere;' + css;
    d.appendChild(el);
  };
  if (p.title) line(p.title, 'font-weight:600;font-size:17px;margin-bottom:8px');
  line(p.text, '');
  var closed = false, close = function (button) {
    if (closed) return;
    closed = true;
    d.remove();
    window.Telegram.WebView.receiveEvent('popup_closed', button ? {button_id: button.id} : {});
  };
  var row = document.createElement('div');
  row.style.cssText = 'display:flex;flex-wrap:wrap;justify-content:flex-end;gap:4px;margin:16px -8px -8px';
  p.buttons.forEach(function (b) {
    var el = document.createElement('button');
    el.type = 'button';
    el.textContent = b.text;
    el.style.cssText = 'border:0;border-radius:10px;padding:10px 14px;background:none;font:600 15px system-ui,sans-serif;cursor:pointer';
    el.style.color = b.type === 'destructive' ? t.destructive_text_color || '#e53935' : t.link_color || '#2481cc';
    el.onclick = function () { close(b); };
    row.appendChild(el);
  });
  d.appendChild(row);
  d.addEventListener('cancel', function (e) { e.preventDefault(); close(null); });
  d.addEventListener('click', function (e) {
    if (e.target !== d) return;
    var r = d.getBoundingClientRect();
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close(null);
  });
  document.body.appendChild(d);
  d.showModal();
})`
