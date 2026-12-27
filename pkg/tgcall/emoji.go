// SPDX-License-Identifier: Unlicense OR MIT

package tgcall

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

// Emoji are the four pictures both sides of a call see and may compare aloud:
// they are the same only where the two have the same key, with nobody between
// them. gA is the caller's public value.
func Emoji(key, gA []byte) [4]string {
	h := sha256.New()
	h.Write(key)
	h.Write(gA)
	sum := h.Sum(nil)
	all := strings.Fields(emoji)
	var four [4]string
	for i := range four {
		n := binary.BigEndian.Uint64(sum[i*8:]) & (1<<63 - 1)
		four[i] = all[n%uint64(len(all))]
	}
	return four
}

// emoji are the pictures a key is told by, in the order every client of
// Telegram has them (calls_emoji_fingerprint.cpp).
const emoji = `
😉 😍 😛 😭 😱 😡 😎 😴 😵 😈 😬 😇 😏 👮 👷 💂 👶 👨 👩 👴 👵 😻 😽 🙀
👺 🙈 🙉 🙊 💀 👽 💩 🔥 💥 💤 👂 👀 👃 👅 👄 👍 👎 👌 👊 ✌ ✋ 👐 👆 👇
👉 👈 🙏 👏 💪 🚶 🏃 💃 👫 👪 👬 👭 💅 🎩 👑 👒 👟 👞 👠 👕 👗 👖 👙 👜
👓 🎀 💄 💛 💙 💜 💚 💍 💎 🐶 🐺 🐱 🐭 🐹 🐰 🐸 🐯 🐨 🐻 🐷 🐮 🐗 🐴 🐑
🐘 🐼 🐧 🐥 🐔 🐍 🐢 🐛 🐝 🐜 🐞 🐌 🐙 🐚 🐟 🐬 🐋 🐐 🐊 🐫 🍀 🌹 🌻 🍁
🌾 🍄 🌵 🌴 🌳 🌞 🌚 🌙 🌎 🌋 ⚡ ☔ ❄ ⛄ 🌀 🌈 🌊 🎓 🎆 🎃 👻 🎅 🎄 🎁
🎈 🔮 🎥 📷 💿 💻 ☎ 📡 📺 📻 🔉 🔔 ⏳ ⏰ ⌚ 🔒 🔑 🔎 💡 🔦 🔌 🔋 🚿 🚽
🔧 🔨 🚪 🚬 💣 🔫 🔪 💊 💉 💰 💵 💳 ✉ 📫 📦 📅 📁 ✂ 📌 📎 ✒ ✏ 📐 📚
🔬 🔭 🎨 🎬 🎤 🎧 🎵 🎹 🎻 🎺 🎸 👾 🎮 🃏 🎲 🎯 🏈 🏀 ⚽ ⚾ 🎾 🎱 🏉 🎳
🏁 🏇 🏆 🏊 🏄 ☕ 🍼 🍺 🍷 🍴 🍕 🍔 🍟 🍗 🍱 🍚 🍜 🍡 🍳 🍞 🍩 🍦 🎂 🍰
🍪 🍫 🍭 🍯 🍎 🍏 🍊 🍋 🍒 🍇 🍉 🍓 🍑 🍌 🍐 🍍 🍆 🍅 🌽 🏡 🏥 🏦 ⛪ 🏰
⛺ 🏭 🗻 🗽 🎠 🎡 ⛲ 🎢 🚢 🚤 ⚓ 🚀 ✈ 🚁 🚂 🚋 🚎 🚌 🚙 🚗 🚕 🚛 🚨 🚔
🚒 🚑 🚲 🚠 🚜 🚦 ⚠ 🚧 ⛽ 🎰 🗿 🎪 🎭 🇯🇵 🇰🇷 🇩🇪 🇨🇳 🇺🇸 🇫🇷 🇪🇸 🇮🇹 🇷🇺 🇬🇧 1⃣
2⃣ 3⃣ 4⃣ 5⃣ 6⃣ 7⃣ 8⃣ 9⃣ 0⃣ 🔟 ❗ ❓ ♥ ♦ 💯 🔗 🔱 🔴 🔵 🔶 🔷
`
