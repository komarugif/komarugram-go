// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

type refusingSecrets struct {
	*privateDemo
	err error
}

func (s refusingSecrets) SecretFiles(context.Context, int64, model.OutgoingMessage) ([]secretchat.Message, error) {
	return nil, s.err
}

// What stopped an album is told as it is, with the file it was, not as a
// failure of the connection.
func TestSecretSendError(t *testing.T) {
	p := demoSecretPage("chat", secretchat.Established)
	l := localization.For("ru")
	id := p.chat.ID
	send := func(err error) string {
		t.Helper()
		s := &secretConversation{store: refusingSecrets{p.store.(*privateDemo), err}, id: id, ready: true}
		got := s.Send(t.Context(), id, model.OutgoingMessage{Files: &model.OutgoingFiles{Paths: []string{"a.jpg", "b.jpg"}, Group: true}})
		if !errors.Is(got, err) {
			t.Fatal("the reason is lost", got)
		}
		return secretSendErrorText(got, false, l)
	}
	for _, err := range []error{
		fmt.Errorf("b.jpg: %w", errors.New("short Huffman data")),
		fmt.Errorf("b.jpg: %w: changed", secretchat.ErrOperation),
	} {
		if text := send(err); !strings.Contains(text, err.Error()) || strings.Contains(text, "соединение") {
			t.Fatal(text)
		}
	}
	if text := send(fmt.Errorf("b.mp4: %w", model.ErrMediaTooLarge)); text != l.T("secret_chat.too_large") {
		t.Fatal(text)
	}
}
