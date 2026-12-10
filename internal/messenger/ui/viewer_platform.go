// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"encoding/hex"
)

type photoPlatformSignature struct {
	prefix   []byte
	platform string
}

func mustDecodeHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// photoPlatformHeaders mirrors the JPEG header prefix table from
// svatoshgpt/komarugram (media_view_overlay_widget.cpp) to identify the
// client platform that encoded a photo.
var photoPlatformHeaders = []photoPlatformSignature{
	{mustDecodeHex("FFD8FFE000104A46494600010100000100010000FFDB004300090607"), "iOS"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE201D84943435F50524F46494C45"), "Android"},
	{mustDecodeHex("FFD8FFE000104A464946000101010078"), "Desktop Windows"},
	{mustDecodeHex("FFD8FFE000104A464946000101010060"), "Desktop Windows, 2"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE201DB"), "Desktop Windows, 3"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFDB00"), "Desktop Linux, Unigram, Generic"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE202284943435F50524F46494C450001010000021800000000"), "Android, old"},
	{mustDecodeHex("FFD8FFE000104A4649460001010101"), "Desktop macOS"},
	{mustDecodeHex("FFD8FFE000104A46494600010101009000900000FFE201DB"), "Desktop macOS, 2"},
	{mustDecodeHex("FFD8FFE000104A46494600010100000100010000FFDB004300090606"), "macOS"},
	{mustDecodeHex("FFD8FFE000104A46494600010100000100010000FFDB004300080606"), "macOS, 2"},
	{mustDecodeHex("FFD8FFE000104A46494600010101009000900000FFDB004300"), "macOS, 3"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE201F04943435F50524F46494C45"), "Desktop Linux"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE202284943435F50524F46494C45000101000002186170706C"), "iOS, Share menu"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE202184943435F50524F46494C45"), "Android, 2"},
	{mustDecodeHex("FFD8FFE000104A46494600010101004800480000FFE202404943435F50524F46494C45"), "Android, 3"},
	{mustDecodeHex("FFD8FFE000104A46494600010100004800480000FFC000110801"), "iOS, 2"},
}

func detectPhotoPlatform(header []byte, isProfilePhoto, hasVideo bool) string {
	if len(header) == 0 || (isProfilePhoto && hasVideo) {
		return ""
	}
	var platform string
	for _, sig := range photoPlatformHeaders {
		if bytes.HasPrefix(header, sig.prefix) {
			platform = sig.platform
			break
		}
	}
	if isProfilePhoto && platform == "Desktop Linux, Unigram, Generic" {
		return "iOS, Generic"
	}
	return platform
}
