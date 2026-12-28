// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"errors"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// MembershipError is why a chat, a channel when broadcast is set, was not
// joined, left or opened.
func MembershipError(err error, broadcast bool, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrJoinVerification):
		return l.T("membership.verification")
	case errors.Is(err, model.ErrJoinRequested):
		if broadcast {
			return l.T("membership.request_sent_channel")
		}
		return l.T("membership.request_sent")
	case errors.Is(err, model.ErrJoinFull):
		return l.T("membership.full")
	case errors.Is(err, model.ErrChatInaccessible):
		if broadcast {
			return l.T("links.channel_not_accessible")
		}
		return l.T("links.group_not_accessible")
	case errors.Is(err, model.ErrLeavePlanChanged):
		return l.T("membership.changed")
	case errors.Is(err, model.ErrOwnerCannotLeave):
		return l.T("membership.owner_blocked")
	default:
		return ErrorText(err)
	}
}
