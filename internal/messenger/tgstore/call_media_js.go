// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import "komarugram/internal/messenger/model"

const callsSupported = false

func openCallMedia(callMediaConfig) (callMedia, error) { return nil, model.ErrCallUnsupported }

func ringCall(bool) (stop func()) { return func() {} }
