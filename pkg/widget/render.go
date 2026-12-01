// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"encoding/base64"
	"strconv"
)

// Renderer is a Layout that lays the widget out: a renderer of
// widget-sandbox's protocol (docs/protocol.md), host → renderer messages
// in, renderer → host messages out, each a JSON object. pkg/litehtml's
// Layout is one.
//
// A Host whose Layout is a Renderer sends it, as widget-sandbox's WidgetHost
// does, the theme, the content safe area and the policy before the widget
// boots; then, in the order the script made them, every batch of ops, list
// of listened events, preventDefault and animation the validator passed;
// the script's queries themselves, the theme when it changes, and "frozen"
// when the widget stops. It acts on what the renderer answers: the widget's
// events go to its engine (trusted ones as the user's input), its viewport
// and the elements it observes resized too, a paint limit passed stops it
// under the strict policy, and a violation is a diagnostic.
//
// What a renderer answers was made from ops a widget chose, and is read as
// a stranger's here too.
type Renderer interface {
	Layout
	// Send gives the renderer msg and answers what it sent back. An error is
	// a renderer that answers no more, and the widget is stopped.
	Send(msg string) ([]string, error)
}

// The paint limits of widget-sandbox's renderers (paint-policy.ts): heavy
// boxes at once, and of them with a backdrop filter.
const (
	maxHeavyBoxes    = 16
	maxBackdropBoxes = 2
)

// paintLimitMessage is the reason a widget is stopped for passing a paint
// limit, the same on every platform (paintLimitMessage in paint-policy.ts).
func paintLimitMessage(code string, count int) string {
	if code == "backdrop-limit" {
		return "Paint limit exceeded: " + strconv.Itoa(count) + " boxes with backdrop-filter (max " + strconv.Itoa(maxBackdropBoxes) + ")"
	}
	return "Paint limit exceeded: " + strconv.Itoa(count) + " boxes with shadows, filters or transparency (max " + strconv.Itoa(maxHeavyBoxes) + ")"
}

// The bubble's height bounds (widget-sandbox's docs/integration.md, "Bubble
// sizing").
const (
	minHeight = 50
	maxHeight = 600
)

// startRenderer sends the renderer what comes before the widget boots.
func (h *Host) startRenderer(cfg Config) {
	if h.renderer == nil {
		return
	}
	h.render(nil, themeMessage(cfg.Theme, cfg.ThemeParams, cfg.Tokens), 0)
	area := object()
	area.set("type", str("safeArea")).set("inset", cfg.SafeArea.json())
	h.render(nil, area.String(), 0)
	policy := "strict"
	if cfg.Compat {
		policy = "compat"
	}
	h.render(nil, `{"type":"policy","policy":"`+policy+`"}`, 0)
}

// render sends msg to the renderer and acts on what it answers; it returns
// the result of query qid, when qid is not 0. e is nil before the widget
// boots. On the engine's goroutine, or before it runs.
func (h *Host) render(e *Engine, msg string, qid int) (result string, binary []byte, ok bool) {
	h.mu.Lock()
	dead := h.rendererDead
	h.mu.Unlock()
	if h.renderer == nil || dead {
		return "", nil, false
	}
	out, err := h.renderer.Send(msg)
	h.update(func(r *Record) { r.Rendered++ })
	if f := h.hooks.Rendered; f != nil && err == nil {
		defer f()
	}
	if err != nil {
		h.mu.Lock()
		h.rendererDead = true
		h.mu.Unlock()
		reason := "The renderer failed (" + truncate(err.Error(), 200) + ")"
		h.diag("renderer-error", reason)
		if e != nil {
			e.stop(reason)
		} else {
			h.engine.Stop(reason)
		}
		return "", nil, false
	}
	result, binary, ok = h.handle(e, out, qid)
	return result, binary, ok
}

// handle acts on what the renderer answered, as render describes; e is nil
// before the widget boots.
func (h *Host) handle(e *Engine, out []string, qid int) (result string, binary []byte, ok bool) {
	for _, raw := range out {
		m, parsed := parseJSON(raw, false)
		if !parsed || !m.isObject() {
			h.diag("renderer-violation", "a message that is not a JSON object")
			continue
		}
		switch m.get("type").text() {
		case "result":
			if qid != 0 && m.get("qid").isNumber() && m.get("qid").number() == float64(qid) {
				result, ok = "null", true
				if r := m.find("result"); r != nil {
					result = r.String()
				}
				if b := m.get("binaryBase64"); b.isString() {
					binary, _ = base64.StdEncoding.DecodeString(b.s)
				}
			}
		case "event":
			if ev := m.find("ev"); ev != nil && ev.isObject() {
				h.Input(ev.String(), m.get("trusted").boolOr(false))
			}
		case "size":
			height := min(max(m.get("height").numberOr(0), minHeight), maxHeight)
			w, vh, dpr := m.get("innerWidth").numberOr(h.viewport[0]), m.get("innerHeight").numberOr(h.viewport[1]), m.get("dpr").numberOr(h.viewport[2])
			changed := false
			h.update(func(r *Record) { changed, r.Height = r.Height != height, height })
			if f := h.hooks.Changed; f != nil && changed {
				f()
			}
			if [3]float64{w, vh, dpr} != h.viewport {
				h.viewport = [3]float64{w, vh, dpr}
				h.engine.Viewport(w, vh, dpr)
			}
		case "resize":
			if entries := m.find("entries"); entries != nil {
				h.engine.Resize(entries.String())
			}
		case "frame":
			h.engine.Frame(m.get("time").numberOr(0))
		case "gesture":
			// A primary press began, which the widget cannot fake: haptics are
			// free while it lasts. What the widget claims of it is step 6's.
			h.mu.Lock()
			h.gestures.pressBegan()
			h.mu.Unlock()
			h.engine.PressBegan()
		case "release":
			h.engine.PressEnded()
		case "violation":
			h.diag("renderer-violation", truncate(m.get("detail").text(), 4000))
		case "limit":
			code, count := m.get("code").text(), m.get("count")
			if code != "paint-limit" && code != "backdrop-limit" || !count.isNumber() || !(count.number() >= 0) {
				h.diag("renderer-violation", "a limit report with an unknown code or no count")
				continue
			}
			if h.compat {
				continue
			}
			reason := paintLimitMessage(code, int(min(count.number(), 1e9)))
			h.diag(code, reason)
			if e != nil {
				e.stop(reason)
			} else {
				h.engine.Stop(reason)
			}
		}
	}
	return result, binary, ok
}

// themeMessage is the renderer's theme message: the scheme and the palette,
// checked, and the bubble's button and text tokens.
func themeMessage(scheme string, params map[string]string, tokens Tokens) string {
	theme := object()
	theme.set("colorScheme", str(scheme)).set("params", themeParamsJSON(checkThemeParams(params)))
	button, text := tokens.json()
	theme.set("button", button).set("text", text)
	msg := object()
	msg.set("type", str("theme")).set("theme", theme)
	return msg.String()
}
