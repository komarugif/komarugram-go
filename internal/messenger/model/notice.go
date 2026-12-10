// SPDX-License-Identifier: Unlicense OR MIT

package model

// MessageNotice is a message that just came to the account, for a desktop
// notification.
type MessageNotice struct {
	Chat Chat
	// MessageID is the incoming message's ID, used to verify it has not been
	// read before displaying a desktop notification.
	MessageID MessageID
	// Message is the message as the chat list shows it.
	Message Preview
	// Silent is set when the sender sent it without sound.
	Silent bool
}
