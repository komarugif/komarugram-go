// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"encoding/json"
	"strconv"
	"strings"
)

// What an app asks of the parts around its page: the buttons under it, the
// colors, the whole screen. The client draws them where the page lies in its
// window (Shown), and the page itself elsewhere.

// Button is one of the two buttons an app has under its page.
type Button struct {
	Visible  bool   `json:"is_visible"`
	Active   bool   `json:"is_active"`
	Progress bool   `json:"is_progress_visible"`
	Text     string `json:"text"`
	// Color and TextColor are "#rrggbb", "" for the client's own.
	Color     string `json:"color"`
	TextColor string `json:"text_color"`
	// Position is the secondary button's beside the main one: "left", the
	// default, "right", "top" or "bottom".
	Position string `json:"position,omitempty"`
}

// Buttons are the buttons under the page of an app.
type Buttons struct {
	Main      Button `json:"main"`
	Secondary Button `json:"secondary"`
}

// Colors are what an app asked of the client's parts: "#rrggbb", or the key of
// a color of the theme, which changes with it. "" is the client's own.
type Colors struct {
	Header, Background, Bottom string
}

const noInsets = `{"top":0,"right":0,"bottom":0,"left":0}`

// hexColor returns s if it is a "#rrggbb", and "" otherwise.
func hexColor(s string) string {
	digits, ok := strings.CutPrefix(s, "#")
	if _, err := strconv.ParseUint(digits, 16, 32); !ok || err != nil || len(digits) != 6 {
		return ""
	}
	return s
}

// in is the color itself, with the theme given as JSON.
func (c Colors) in(theme string) Colors {
	var keys map[string]string
	_ = json.Unmarshal([]byte(theme), &keys)
	of := func(s string) string {
		if hex := hexColor(s); hex != "" {
			return hex
		}
		return hexColor(keys[s])
	}
	return Colors{Header: of(c.Header), Background: of(c.Background), Bottom: of(c.Bottom)}
}

// setButton takes what the app wants of one of its buttons.
func (a *run) setButton(b *Button, data string) {
	// Active unless told otherwise.
	next := Button{Active: true}
	if json.Unmarshal([]byte(data), &next) != nil {
		return
	}
	next.Text = strings.TrimSpace(next.Text)
	next.Visible = next.Visible && next.Text != ""
	next.Color, next.TextColor = hexColor(next.Color), hexColor(next.TextColor)
	*b = next
	a.drawAround()
}

// setColor takes the color of one of the client's parts, or the key of one of
// the theme's.
func (a *run) setColor(c *string, color, key string) {
	next := hexColor(color)
	if next == "" {
		next = key
	}
	if *c != next {
		*c = next
		a.drawAround()
		a.colorPage()
	}
}

// drawAround has the buttons and the colors drawn as they are now.
func (a *run) drawAround() {
	if s := a.shown; s != nil {
		s.mu.Lock()
		s.buttons, s.colors = a.buttons, a.colors
		s.mu.Unlock()
		s.redraw()
		return
	}
	if !a.buttons.Main.Visible && !a.buttons.Secondary.Visible && a.drawn == "" {
		return
	}
	theme := Colors{Header: "bg_color", Background: "button_color", Bottom: "button_text_color"}.in(a.theme)
	bar := a.colors.in(a.theme).Bottom
	if bar == "" {
		bar = theme.Header
	}
	js, _ := json.Marshal(struct {
		Buttons
		Bar  string `json:"bar"`
		Fill string `json:"fill"`
		Ink  string `json:"ink"`
	}{a.buttons, bar, theme.Background, theme.Bottom})
	if string(js) == a.drawn {
		return
	}
	a.drawn = string(js)
	a.eval(buttonsScript + "(" + string(js) + ")")
}

// colorPage gives the page of a browser's window the colors of its parts: the
// title takes the page's theme color in some, and a page that has no color
// of its own shows the background.
func (a *run) colorPage() {
	if a.shown != nil {
		return
	}
	c := a.colors.in(a.theme)
	js, _ := json.Marshal(map[string]string{"header": c.Header, "background": c.Background})
	a.eval(colorsScript + "(" + string(js) + ")")
}

// setFullscreen gives the app the whole screen, or takes it back.
func (a *run) setFullscreen(on bool) {
	if s := a.shown; s != nil {
		if s.setFullscreen(on) {
			a.send("fullscreen_changed", `{"is_fullscreen":`+strconv.FormatBool(on)+`}`)
		} else if on {
			a.send("fullscreen_failed", `{"error":"ALREADY_FULLSCREEN"}`)
		}
		return
	}
	a.eval(fullscreenScript + "(" + strconv.FormatBool(on) + ")")
}

// buttonsScript is a function that draws, updates or removes the buttons under
// the page; a press goes back as the SDK's own event.
const buttonsScript = `(function (p) {
  var id = '__tg_buttons', row = document.getElementById(id);
  if (!p.main.is_visible && !p.secondary.is_visible) { if (row) row.remove(); document.body.style.paddingBottom = ''; return; }
  if (!row) {
    row = document.createElement('div');
    row.id = id;
    row.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:2147483647;box-sizing:border-box;display:flex;gap:8px;padding:8px';
    ['secondary', 'main'].forEach(function (name) {
      var el = document.createElement('button');
      el.type = 'button';
      el.dataset.name = name;
      el.style.cssText = 'flex:1;min-width:0;min-height:44px;border:0;border-radius:10px;padding:0 12px;overflow:hidden;text-overflow:ellipsis;' +
        'font:600 15px system-ui,sans-serif;cursor:pointer';
      el.onclick = function () { window.Telegram.WebView.receiveEvent(name + '_button_pressed', null); };
      row.appendChild(el);
    });
    document.body.appendChild(row);
  }
  row.style.background = p.bar || '#ffffff';
  var at = p.secondary.position, column = at === 'top' || at === 'bottom';
  row.style.flexDirection = column ? 'column' : 'row';
  Array.prototype.forEach.call(row.children, function (el) {
    var name = el.dataset.name, b = p[name];
    el.style.display = b.is_visible ? '' : 'none';
    el.style.flex = column ? 'none' : '1';
    if (name === 'secondary') el.style.order = at === 'right' || at === 'bottom' ? 1 : 0;
    el.textContent = b.text + (b.is_progress_visible ? ' …' : '');
    el.style.background = b.color || p.fill || '#2481cc';
    el.style.color = b.text_color || p.ink || '#ffffff';
    el.disabled = !b.is_active || b.is_progress_visible;
    el.style.opacity = el.disabled ? '0.5' : '1';
  });
  document.body.style.paddingBottom = row.offsetHeight + 'px';
})`

// colorsScript is a function that gives the page the colors the app asked of
// the client: the title's is the page's theme color, and the background shows
// where the page has none.
const colorsScript = `(function (c) {
  if (c.header) {
    var m = document.querySelector('meta[name="theme-color"]');
    if (!m) { m = document.createElement('meta'); m.name = 'theme-color'; document.head.appendChild(m); }
    m.content = c.header;
  }
  var root = document.documentElement, clear = function (el) {
    var s = el && getComputedStyle(el);
    return !s || s.backgroundImage === 'none' && /^(transparent|rgba\(.*, 0\))$/.test(s.backgroundColor);
  };
  if (root.dataset.tgBackground) root.style.backgroundColor = '';
  delete root.dataset.tgBackground;
  if (c.background && clear(root) && clear(document.body)) {
    root.style.backgroundColor = c.background;
    root.dataset.tgBackground = '1';
  }
})`

// fullscreenScript is a function that has the page fill the screen, or not: a
// browser allows it soon after a touch of the page, which is when apps ask.
const fullscreenScript = `(function (on) {
  var send = function (type, data) { window.Telegram.WebView.receiveEvent(type, data); };
  var failed = function () { send('fullscreen_failed', {error: 'UNSUPPORTED'}); };
  if (!window.__tgFullscreen) {
    window.__tgFullscreen = true;
    document.addEventListener('fullscreenchange', function () {
      send('fullscreen_changed', {is_fullscreen: !!document.fullscreenElement});
    });
  }
  if (!on) { if (document.fullscreenElement) document.exitFullscreen(); return; }
  if (document.fullscreenElement) { send('fullscreen_failed', {error: 'ALREADY_FULLSCREEN'}); return; }
  if (!document.documentElement.requestFullscreen) { failed(); return; }
  document.documentElement.requestFullscreen().catch(failed);
})`
