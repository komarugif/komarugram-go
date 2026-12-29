// SPDX-License-Identifier: Unlicense OR MIT

package model

import "github.com/gotd/td/constant"

// SecretDialogID fills the signed 32-bit interval between ordinary channels
// and monoforums. Zero is reserved for an invalid or absent conversation.
func SecretDialogID(chat int) int64 {
	if chat == 0 || int(int32(chat)) != chat {
		return 0
	}
	return constant.ZeroTDLibSecretChatID + int64(chat)
}

func IsSecretDialog(id int64) bool {
	return id >= constant.ZeroTDLibSecretChatID-1<<31 && id < constant.ZeroTDLibSecretChatID+1<<31
}

func SecretChatID(id int64) int {
	if !IsSecretDialog(id) {
		return 0
	}
	return int(id - constant.ZeroTDLibSecretChatID)
}
