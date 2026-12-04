// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
)

// WalletAddressForms returns a user-friendly non-bounceable address for receiving
// funds and a raw address for identifying the same account across encodings.
func WalletAddressForms(address string) (friendly, raw string) {
	var data [36]byte
	const nonBounceable = 0x51
	if chain, hash, ok := strings.Cut(address, ":"); ok {
		wc, err := strconv.ParseInt(chain, 10, 8)
		if err != nil || len(hash) != 64 {
			return "", ""
		}
		data[0], data[1] = nonBounceable, byte(wc)
		if _, err := hex.Decode(data[2:34], []byte(hash)); err != nil {
			return "", ""
		}
	} else {
		decoded := walletFriendlyBytes(address)
		if decoded == nil {
			return "", ""
		}
		copy(data[:], decoded)
		data[0] = nonBounceable | (data[0] & 0x80) // Preserve the testnet flag.
	}
	binary.BigEndian.PutUint16(data[34:], walletAddressChecksum(data[:34]))
	return base64.RawURLEncoding.EncodeToString(data[:]), strconv.Itoa(int(int8(data[1]))) + ":" + hex.EncodeToString(data[2:34])
}

// WalletTestnetAddress accepts a checksummed testnet address and preserves
// its bounce flag. The result uses the URL-safe alphabet.
func WalletTestnetAddress(address string) string {
	data := walletFriendlyBytes(strings.TrimSpace(address))
	if data == nil || data[0]&0x80 == 0 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// WalletMainnetAddress returns a checksummed, non-bounceable mainnet address.
func WalletMainnetAddress(address string) string {
	friendly, _ := WalletAddressForms(strings.TrimSpace(address))
	if !strings.HasPrefix(friendly, "U") {
		return ""
	}
	return friendly
}

// WalletMainnetDestination keeps the bounce flag of a friendly address.
func WalletMainnetDestination(address string) string {
	address = strings.TrimSpace(address)
	if data := walletFriendlyBytes(address); data != nil {
		if data[0]&0x80 != 0 {
			return ""
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	return WalletMainnetAddress(address)
}

func walletFriendlyBytes(address string) []byte {
	if len(address) != 48 {
		return nil
	}
	data, err := base64.RawURLEncoding.DecodeString(address)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(address)
	}
	if err != nil || len(data) != 36 {
		return nil
	}
	tag := data[0] & 0x7f
	if (tag != 0x11 && tag != 0x51) || walletAddressChecksum(data[:34]) != binary.BigEndian.Uint16(data[34:]) {
		return nil
	}
	return data
}

// TON friendly addresses use CRC-16/XMODEM.
func walletAddressChecksum(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			high := crc & 0x8000
			crc <<= 1
			if high != 0 {
				crc ^= 0x1021
			}
		}
	}
	return crc
}
