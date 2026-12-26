// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package proxy

import "github.com/coder/websocket"

// dialOptions asks for the binary subprotocol, over the client the tests
// set or the default one.
func (r websocketResolver) dialOptions() *websocket.DialOptions {
	return &websocket.DialOptions{Subprotocols: []string{"binary"}, HTTPClient: r.client}
}
