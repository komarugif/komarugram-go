// SPDX-License-Identifier: Unlicense OR MIT

package proxy

import "github.com/coder/websocket"

// dialOptions asks for the binary subprotocol. In a browser the page's
// WebSocket makes the connection: there is no HTTP client to give it.
func (r websocketResolver) dialOptions() *websocket.DialOptions {
	return &websocket.DialOptions{Subprotocols: []string{"binary"}}
}
