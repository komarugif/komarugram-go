// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A Chromium-based browser is driven over the Chrome DevTools Protocol: a
// binding the shim calls for the page's half of the transport, an
// evaluation for the client's, and the page opened with --app, in a window
// without the browser's own controls. A Mini App's window opens blank, and
// the app is navigated to once the shim is in place: opened at once, it
// would run a first time without the shim, and again after a reload.

// chromiumArgs are the switches that open url in a window of its own on
// profile dir; a Mini App's window, with telegram set, opens blank. Its
// address stays off the command line, where any user of the machine can
// read it, and it carries the user's signed init data. Blank is an empty
// data: page, not about:blank, on which --app gives a browser's window with
// tabs and an address bar.
func chromiumArgs(url, dir string, page Page, telegram bool) []string {
	if telegram {
		url = "data:text/html,"
	}
	args := []string{
		"--app=" + url,
		"--user-data-dir=" + dir,
		"--remote-debugging-port=0",
		"--no-first-run", "--no-default-browser-check",
		fmt.Sprintf("--window-size=%d,%d", page.Width, page.Height),
	}
	if GPUFailed != nil && GPUFailed() {
		args = append(args, "--disable-gpu")
	}
	return append(args, page.Args...)
}

// GPUFailed, when set, reports whether the system's GPU driver failed to
// draw the client's windows. A Chromium-based browser then runs without the
// GPU: its windows stay white or hang on that driver too, as Supermium's on
// the Direct3D 11 of VirtualBox's driver for Windows 7.
var GPUFailed func() bool

// seedProfile writes the preferences the browser is to start with. A Mini App
// is a client surface rather than a page the user browsed to, so Chromium's
// offer to translate it — a bar across the top of someone else's app — has no
// place here. There is no command-line switch for it: --disable-features has
// no Translate feature to switch off, and on distributions whose launcher is a
// wrapper script it would also override the flags that script passes. The
// preference is read out of a fresh profile on every launch, which makes it
// permanent for as long as this is the only way a Mini App opens.
func seedProfile(profile string) error {
	dir := filepath.Join(profile, "Default")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Two files, because the browsers keep these two settings at different
	// levels: the offer to translate belongs to the profile, and Brave's notice
	// about its analytics belongs to the browser. A browser that has never
	// heard of the other one's setting ignores it.
	for path, value := range map[string]string{
		filepath.Join(dir, "Preferences"): `{"translate":{"enabled":false}}`,
		filepath.Join(profile, "Local State"): `{"brave":{"p3a":` +
			`{"enabled":false,"notice_acknowledged":true}}}`,
	} {
		// Only where there is none: the browser keeps its whole state in these
		// files, and a kept profile is handed back the ones it wrote last time.
		// The settings survive, because the browser rewrites them with it.
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			return fmt.Errorf("seed browser profile: %w", err)
		}
	}
	return nil
}

// checkNotRunning reports whether a browser already holds this profile.
// Chromium allows one process per profile: a second launch hands its window to
// the first and exits, leaving two pages on one debugging endpoint and this
// bridge attached to whichever it found first. A throwaway profile cannot
// collide, a persistent one can, so it is caught here while it can still be
// explained.
func checkNotRunning(profile string) error {
	path := filepath.Join(profile, "DevToolsActivePort")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	port, _, _ := strings.Cut(string(data), "\n")
	client := http.Client{Timeout: time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/json/version")
	if err == nil {
		resp.Body.Close()
		return fmt.Errorf("this Mini App is already open in another window")
	}
	// Nobody answered, so the file is what an earlier run left behind. It has
	// to go, or the launch below would take it for its own port.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// cdp is a page of a Chromium-based browser, driven over the DevTools
// protocol.
type cdp struct {
	rpc *rpc
	// bridge is what the page's messages and navigations go to. It is set
	// before the connection is read from.
	bridge *Bridge
	// browserWS is the endpoint of the browser itself, the only one that
	// will shut the browser down cleanly on request.
	browserWS string

	// The frames of the page and their execution contexts are what events
	// are told to have come from, and what answers are sent to. A
	// cross-origin frame of the page runs in a process of its own, on a
	// session of its own: its contexts belong to that session.
	mu sync.Mutex
	// frames maps a frame id to where it was last opened, and top is the
	// page's main frame.
	frames map[string]string
	top    string
	// contexts maps what an Event's Frame is — the session a context
	// belongs to and the context's id — to the frame and origin the
	// browser told of it.
	contexts map[string]cdpContext
	// own is the page's own target id, which a popup names as its opener.
	// A page's own target and the frames of its page are what a popup
	// opened by it names; popups of the window's own are what the client
	// is asked about, by the URL the target tells, and closed.
	own string
	// popups are the targets already asked of, and sessions the session
	// each attached target was given, a popup closed on its own.
	popups   map[string]bool
	sessions map[string]string
	// embed, when set, is told of every page the main frame opens and what
	// the history then allows: the driver of a site embedded in a window
	// of the client's own (embed_x11.go). A Mini App's window has none.
	embed func(EmbedState)
}

// cdpContext is one execution context of the page: what an Event's Frame
// names and where to evaluate in.
type cdpContext struct {
	session string
	id      int64
	frame   string
	origin  string
}

// contextKey names a context by its session and id: an Event's Frame.
func contextKey(session string, id int64) string {
	return session + "/" + strconv.FormatInt(id, 10)
}

// connectCDP waits for the debugging endpoint and attaches to the page, and
// installs both halves of the bridge and opens url when transport is set.
func connectCDP(ctx context.Context, b *Bridge, url string, transport bool) (protocol, error) {
	port, err := waitForPort(ctx, b, filepath.Join(b.profile, "DevToolsActivePort"), func(data []byte) (string, bool) {
		port, _, ok := strings.Cut(string(data), "\n")
		return port, ok
	})
	if err != nil {
		return nil, err
	}
	target, err := pageTarget(ctx, port)
	if err != nil {
		return nil, err
	}
	p := &cdp{bridge: b, frames: map[string]string{}, contexts: map[string]cdpContext{}, popups: map[string]bool{}, sessions: map[string]string{}}
	// The endpoint's own path names the page's target.
	_, p.own, _ = strings.Cut(target, "/devtools/page/")
	p.browserWS, _ = browserTarget(ctx, port)
	p.rpc, err = dialRPC(ctx, target, false, p.event)
	if err != nil {
		return nil, fmt.Errorf("attach to page: %w", err)
	}
	b.watch(ctx, p.rpc)

	type step struct {
		method string
		params map[string]any
	}
	steps := []step{{"Runtime.enable", nil}, {"Page.enable", nil},
		// The targets of the browser are watched for a popup the page
		// asks for, as window.open builds one: the client is asked of
		// its URL and the popup closed, as the WebView of Windows does
		// of every new window the page asks for.
		{"Target.setDiscoverTargets", map[string]any{"discover": true}},
	}
	if transport {
		// A frame of the page in a process of its own is told of the
		// binding and the shim on a session of its own, as it is
		// attached: it waits where it started for the page to be told,
		// so no script of it runs without the shim. The window's own
		// popups are attached too, and also set running.
		steps = append(steps,
			step{"Runtime.addBinding", map[string]any{"name": bindingName}},
			step{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": shim}},
			step{"Target.setAutoAttach", map[string]any{
				"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true,
			}},
			step{"Page.navigate", map[string]any{"url": url}},
		)
	}
	for _, step := range steps {
		if _, err := p.rpc.call(ctx, step.method, step.params); err != nil {
			p.close()
			return nil, err
		}
	}
	return p, nil
}

// event takes what the page and its frames tell, on the reading goroutine:
// where they are, and what the page's own script sends. Commands must not be
// waited for here — the answers come on this same goroutine.
func (p *cdp) event(session, method string, params json.RawMessage) {
	switch method {
	case "Runtime.bindingCalled":
		var call struct {
			Name               string `json:"name"`
			Payload            string `json:"payload"`
			ExecutionContextID int64  `json:"executionContextId"`
		}
		if json.Unmarshal(params, &call) != nil || call.Name != bindingName {
			return
		}
		key := contextKey(session, call.ExecutionContextID)
		p.mu.Lock()
		c := p.contexts[key]
		p.mu.Unlock()
		// An unknown context is one the page has already left, told of
		// by no event; its message is answered nowhere.
		if c.frame == "" && c.origin == "" {
			return
		}
		p.bridge.message(call.Payload, key, c.origin)
	case "Runtime.executionContextCreated":
		var created struct {
			Context struct {
				ID     int64  `json:"id"`
				Origin string `json:"origin"`
				Aux    struct {
					FrameID string `json:"frameId"`
				} `json:"auxData"`
			} `json:"context"`
		}
		if json.Unmarshal(params, &created) != nil {
			return
		}
		if created.Context.Aux.FrameID == "" {
			return
		}
		p.mu.Lock()
		p.contexts[contextKey(session, created.Context.ID)] = cdpContext{
			session: session, id: created.Context.ID,
			frame: created.Context.Aux.FrameID, origin: created.Context.Origin,
		}
		p.mu.Unlock()
	case "Runtime.executionContextDestroyed":
		var destroyed struct {
			ExecutionContextID int64 `json:"executionContextId"`
		}
		if json.Unmarshal(params, &destroyed) != nil {
			return
		}
		p.mu.Lock()
		delete(p.contexts, contextKey(session, destroyed.ExecutionContextID))
		p.mu.Unlock()
	case "Runtime.executionContextsCleared":
		p.mu.Lock()
		for key, c := range p.contexts {
			if c.session == session {
				delete(p.contexts, key)
			}
		}
		p.mu.Unlock()
	case "Page.frameNavigated":
		var navigated struct {
			Frame struct {
				ID     string `json:"id"`
				Parent string `json:"parentId"`
				URL    string `json:"url"`
			} `json:"frame"`
		}
		if json.Unmarshal(params, &navigated) != nil {
			return
		}
		p.mu.Lock()
		p.frames[navigated.Frame.ID] = navigated.Frame.URL
		if session == "" && navigated.Frame.Parent == "" {
			p.top = navigated.Frame.ID
		}
		top := p.top == navigated.Frame.ID
		p.mu.Unlock()
		if top && p.bridge != nil {
			p.bridge.navigated(navigated.Frame.URL)
		}
		if top {
			p.mu.Lock()
			notify := p.embed
			p.mu.Unlock()
			if notify != nil {
				// The history takes a moment to settle behind a
				// navigation, and cannot be asked on this goroutine: the
				// answer comes on it. The URL is handed along for what
				// the history says of it yet.
				go p.tellEmbed(navigated.Frame.URL)
			}
		}
	case "Target.attachedToTarget":
		var attached struct {
			SessionID  string `json:"sessionId"`
			Waiting    bool   `json:"waitingForDebugger"`
			TargetInfo struct {
				TargetID string `json:"targetId"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(params, &attached) != nil {
			return
		}
		p.mu.Lock()
		if attached.TargetInfo.TargetID != "" {
			p.sessions[attached.TargetInfo.TargetID] = attached.SessionID
		}
		p.mu.Unlock()
		p.attach(attached.SessionID, attached.Waiting)
	case "Target.detachedFromTarget":
		var detached struct {
			SessionID string `json:"sessionId"`
			TargetID  string `json:"targetId"`
		}
		if json.Unmarshal(params, &detached) != nil {
			return
		}
		p.mu.Lock()
		delete(p.sessions, detached.TargetID)
		for key, c := range p.contexts {
			if c.session == detached.SessionID {
				delete(p.contexts, key)
			}
		}
		p.mu.Unlock()
	case "Target.targetCreated", "Target.targetInfoChanged":
		var info struct {
			TargetInfo struct {
				TargetID      string `json:"targetId"`
				Type          string `json:"type"`
				URL           string `json:"url"`
				OpenerID      string `json:"openerId"`
				OpenerFrameID string `json:"openerFrameId"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(params, &info) != nil {
			return
		}
		t := info.TargetInfo
		if t.Type != "page" || t.OpenerID == "" || t.URL == "" {
			return
		}
		p.mu.Lock()
		// The opener is the page itself, or a frame of it: a popup of
		// the window's own page, not a window the user or the browser
		// opened beside it.
		ours := t.OpenerID == p.own
		if !ours {
			_, ours = p.frames[t.OpenerFrameID]
		}
		first := !p.popups[t.TargetID]
		if first {
			p.popups[t.TargetID] = true
		}
		p.mu.Unlock()
		if !ours || !first {
			return
		}
		if t.URL != "about:blank" {
			p.bridge.windowAsk(t.URL)
		}
		go p.closeTarget(t.TargetID)
	case "Target.targetDestroyed":
		var destroyed struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(params, &destroyed) != nil {
			return
		}
		p.mu.Lock()
		delete(p.popups, destroyed.TargetID)
		p.mu.Unlock()
	}
}

// attach tells a frame of the page in a process of its own — or a popup of
// the window — of the binding and the shim, on the session it was given, and
// sets it running: it waits where it started until then. Waiting for the
// answers here would deadlock the connection's reading, so this runs in a
// goroutine of its own; a frame's scripts wait meanwhile.
func (p *cdp) attach(session string, waiting bool) {
	go func() {
		type command struct {
			method string
			params map[string]any
		}
		commands := []command{
			{"Runtime.enable", nil},
			{"Runtime.addBinding", map[string]any{"name": bindingName}},
			{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": shim}},
		}
		if waiting {
			commands = append(commands, command{"Runtime.run", nil})
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// A target that went away before this — the frame left with the
		// page — fails the commands; that race is the page's own doing,
		// not the bridge's, so the failure is left unreported.
		for _, c := range commands {
			_, _ = p.rpc.callIn(ctx, session, c.method, c.params)
		}
	}()
}

// closeTarget closes a popup the page asked to have opened. Which session
// takes the command differs by browser: the popup's own, when it was
// attached; the page's; and some take it on the browser's own endpoint
// alone — each is tried until one closes it. On a goroutine of its own:
// the connection's reading loop must not wait for the answer.
func (p *cdp) closeTarget(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p.mu.Lock()
	session := p.sessions[id]
	p.mu.Unlock()
	if session != "" {
		if _, err := p.rpc.callIn(ctx, session, "Target.closeTarget", map[string]any{"targetId": id}); err == nil {
			return
		}
	}
	if _, err := p.rpc.call(ctx, "Target.closeTarget", map[string]any{"targetId": id}); err == nil {
		return
	}
	if p.browserWS == "" {
		return
	}
	conn, err := dialRPC(ctx, p.browserWS, false, nil)
	if err != nil {
		return
	}
	defer conn.close()
	_ = conn.send(ctx, "Target.closeTarget", map[string]any{"targetId": id})
}

func (p *cdp) eval(ctx context.Context, expression string, value bool) (string, error) {
	params := map[string]any{"expression": expression}
	if value {
		params["returnByValue"] = true
		params["awaitPromise"] = true
	}
	result, err := p.rpc.call(ctx, "Runtime.evaluate", params)
	if err != nil || !value {
		return "", err
	}
	var wrapper struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(result, &wrapper); err != nil {
		return "", err
	}
	text, _ := wrapper.Result.Value.(string)
	return text, nil
}

func (p *cdp) evalIn(ctx context.Context, frame, expression string) error {
	p.mu.Lock()
	c := p.contexts[frame]
	p.mu.Unlock()
	if c.session == "" && c.id == 0 {
		return fmt.Errorf("the frame that asked is gone")
	}
	_, err := p.rpc.callIn(ctx, c.session, "Runtime.evaluate", map[string]any{
		"expression": expression, "contextId": c.id,
	})
	return err
}

func (p *cdp) frameOrigin(frame string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.contexts[frame]
	return c.origin, ok
}

func (p *cdp) pageOrigin() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.top == "" {
		return ""
	}
	return originOf(p.frames[p.top])
}

func (p *cdp) navigate(ctx context.Context, url string) error {
	_, err := p.rpc.call(ctx, "Page.navigate", map[string]any{"url": url})
	return err
}

// navigationHistory is the history of the page as the browser tells it: the
// entries it holds, and which one the page is on. An entry's id is what asks
// to go to it, which is not the place it holds in the history.
type navigationHistory struct {
	entries []navigationEntry
	current int
}

// navigationEntry is one page the history holds.
type navigationEntry struct {
	id  int
	url string
}

// history reads the page's history, for a site embedded in a window of the
// client's own: where the page is and what moving in it then allows. While
// one page takes the place of another Chromium refuses to tell, for a
// moment that is waited out.
func (p *cdp) history(ctx context.Context) (navigationHistory, error) {
	result, err := p.rpc.call(ctx, "Page.getNavigationHistory", nil)
	for err != nil && strings.Contains(err.Error(), "Not attached to an active page") {
		select {
		case <-ctx.Done():
			return navigationHistory{}, err
		case <-time.After(20 * time.Millisecond):
		}
		result, err = p.rpc.call(ctx, "Page.getNavigationHistory", nil)
	}
	if err != nil {
		return navigationHistory{}, err
	}
	var read struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			ID  int    `json:"id"`
			URL string `json:"url"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(result, &read); err != nil {
		return navigationHistory{}, err
	}
	if read.CurrentIndex < 0 || read.CurrentIndex >= len(read.Entries) {
		return navigationHistory{}, fmt.Errorf("the browser told of no history")
	}
	history := navigationHistory{entries: make([]navigationEntry, len(read.Entries)), current: read.CurrentIndex}
	for i, entry := range read.Entries {
		history.entries[i] = navigationEntry{id: entry.ID, url: entry.URL}
	}
	return history, nil
}

// state is where the embedded site's page is, and what its history
// allows: what the panel's controls are drawn by.
func (p *cdp) state(ctx context.Context) (EmbedState, error) {
	history, err := p.history(ctx)
	if err != nil {
		return EmbedState{}, err
	}
	return history.state(), nil
}

// state is where the page is, and what its history allows.
func (h navigationHistory) state() EmbedState {
	entry := h.entries[h.current]
	return EmbedState{
		URL:        entry.url,
		CanBack:    h.current > 0,
		CanForward: h.current < len(h.entries)-1,
	}
}

// goBack and goForward move the embedded site's page one entry in its
// history, and reload loads the page it is on again.
func (p *cdp) goBack(ctx context.Context) error    { return p.traverse(ctx, -1) }
func (p *cdp) goForward(ctx context.Context) error { return p.traverse(ctx, 1) }

// traverse goes delta entries in the history, to the entry that many steps
// from the one the page is on. Where there is no entry to go to, the page
// stays: the control that asked was drawn off what the history allowed.
func (p *cdp) traverse(ctx context.Context, delta int) error {
	history, err := p.history(ctx)
	if err != nil {
		return err
	}
	index := history.current + delta
	if index < 0 || index >= len(history.entries) {
		return nil
	}
	_, err = p.rpc.call(ctx, "Page.navigateToHistoryEntry", map[string]any{"entryId": history.entries[index].id})
	return err
}

func (p *cdp) reload(ctx context.Context) error {
	_, err := p.rpc.call(ctx, "Page.reload", nil)
	return err
}

// setEmbed tells the protocol who to tell of the embedded site's page, on a
// goroutine of whoever it calls from.
func (p *cdp) setEmbed(notify func(EmbedState)) {
	p.mu.Lock()
	p.embed = notify
	p.mu.Unlock()
}

// tellEmbed tells of where the embedded site's page is and what its history
// allows, on a goroutine of its own: the history is asked of the browser,
// whose answers come on the connection's reading goroutine, which must not
// wait for them. url is the navigation the history is to tell of: it settles
// behind the navigation, so it is asked again while it tells of the page
// before.
func (p *cdp) tellEmbed(url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 5 {
		history, err := p.history(ctx)
		if err != nil {
			return
		}
		state := history.state()
		if state.URL == url {
			p.mu.Lock()
			notify := p.embed
			p.mu.Unlock()
			if notify != nil {
				notify(state)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (p *cdp) windowSize(ctx context.Context) (width, height int, err error) {
	result, err := p.rpc.call(ctx, "Browser.getWindowForTarget", nil)
	if err != nil {
		return 0, 0, err
	}
	var window struct {
		Bounds struct{ Width, Height int } `json:"bounds"`
	}
	if err := json.Unmarshal(result, &window); err != nil {
		return 0, 0, err
	}
	return window.Bounds.Width, window.Bounds.Height, nil
}

func (p *cdp) setWindowBounds(ctx context.Context, left, top, width, height int) error {
	result, err := p.rpc.call(ctx, "Browser.getWindowForTarget", nil)
	if err != nil {
		return err
	}
	var window struct {
		WindowID int `json:"windowId"`
	}
	if err := json.Unmarshal(result, &window); err != nil {
		return err
	}
	// The size and the place are asked for apart, the size first: a window
	// that may not place itself should still be given its size.
	set := func(bounds map[string]any) error {
		_, err := p.rpc.call(ctx, "Browser.setWindowBounds", map[string]any{
			"windowId": window.WindowID,
			"bounds":   bounds,
		})
		return err
	}
	if err := set(map[string]any{"width": width, "height": height, "windowState": "normal"}); err != nil {
		return err
	}
	return set(map[string]any{"left": left, "top": top})
}

// shutdown asks the browser to close, on its own endpoint: Browser.close is
// the browser's own shutdown path, and is answered as soon as the endpoint
// is up.
func (p *cdp) shutdown(ctx context.Context) error {
	if p.browserWS == "" {
		return fmt.Errorf("no browser endpoint")
	}
	conn, err := dialRPC(ctx, p.browserWS, false, nil)
	if err != nil {
		return err
	}
	defer conn.close()
	return conn.send(ctx, "Browser.close", nil)
}

func (p *cdp) close() { p.rpc.close() }

// browserTarget returns the WebSocket of the browser itself, as opposed to the
// page in it.
func browserTarget(ctx context.Context, port string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://127.0.0.1:"+port+"/json/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var version struct {
		WS string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(bufio.NewReader(resp.Body)).Decode(&version); err != nil {
		return "", err
	}
	return version.WS, nil
}

func pageTarget(ctx context.Context, port string) (string, error) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
		if err == nil {
			var targets []struct {
				Type string `json:"type"`
				WS   string `json:"webSocketDebuggerUrl"`
			}
			err = json.NewDecoder(bufio.NewReader(resp.Body)).Decode(&targets)
			resp.Body.Close()
			if err == nil {
				for _, target := range targets {
					if target.Type == "page" && target.WS != "" {
						return target.WS, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("the browser never opened a page")
}
