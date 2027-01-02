// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
)

func TestGigagroupConversion(t *testing.T) {
	for _, test := range []string{"updates", "lost reply", "already converted", "rejected", "owner changed", "too small", "suggested", "channel count", "no peer in updates", "partial"} {
		t.Run(test, func(t *testing.T) {
			ch := tg.Channel{ID: 33, AccessHash: 77, Title: "Workshop", Megagroup: true, Creator: true}
			count := 249000
			var writes int
			s, id := managedStore(t, &ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
				switch r := in.(type) {
				case *tg.ChannelsGetFullChannelRequest:
					cur := ch
					f := &tg.ChannelFull{ID: ch.ID, ParticipantsCount: count}
					switch test {
					case "already converted":
						cur.Gigagroup = true
					case "owner changed":
						cur.Creator = false
					case "too small":
						f.ParticipantsCount--
						cur.ParticipantsCount = count
					case "channel count":
						f.ParticipantsCount, cur.ParticipantsCount = 0, count
					case "suggested":
						f.ParticipantsCount = 150000
						f.PendingSuggestions = []string{"convert_to_gigagroup"}
					case "partial":
						cur.Min = true
					}
					*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: f, Chats: []tg.ChatClass{&cur}}
				case *tg.ChannelsConvertToGigagroupRequest:
					writes++
					peer, ok := r.Channel.(*tg.InputChannel)
					if !ok || peer.ChannelID != 33 || peer.AccessHash != 77 || readonly.Reads(r.TypeName()) {
						t.Fatal("wrong request", r)
					}
					if test == "rejected" {
						return tgerr.New(400, "PARTICIPANTS_TOO_FEW")
					}
					ch.Gigagroup = true
					if test == "lost reply" {
						return errors.New("connection lost")
					}
					if test == "no peer in updates" {
						out.(*tg.UpdatesBox).Updates = &tg.Updates{}
					} else {
						out.(*tg.UpdatesBox).Updates = &tg.Updates{Chats: []tg.ChatClass{&ch}}
					}
				default:
					return fmt.Errorf("unexpected %T", in)
				}
				return nil
			})
			s.megagroupMax = 250000
			s.history.histories[id] = &model.History{Messages: []model.Message{{Key: model.MessageKey{ChatID: id, MessageID: 7}, Text: "before"}}}
			err := s.ConvertToGigagroup(t.Context(), id)
			switch test {
			case "too small", "owner changed", "partial":
				if err == nil || writes != 0 {
					t.Fatal("stale authorization", err, writes)
				}
				return
			case "rejected":
				if !tgerr.Is(err, "PARTICIPANTS_TOO_FEW") || writes != 1 || s.managePeer(id).Rights.Gigagroup {
					t.Fatal(err, writes)
				}
				return
			}
			if err != nil || !s.managePeer(id).Rights.Gigagroup || !s.CanSend(id) || s.ManageRevision(id) == 0 {
				t.Fatal(err, writes)
			}
			wantWrites := 1
			if test == "already converted" {
				wantWrites = 0
			}
			if err = s.ConvertToGigagroup(t.Context(), id); err != nil || writes != wantWrites {
				t.Fatal("duplicate conversion", err, writes)
			}
			if h := s.History(id); len(h.Messages) != 1 || h.Messages[0].Text != "before" || s.MigratedGroup(id) != 0 {
				t.Fatal("changed the peer or history")
			}
		})
	}
}

func TestGigagroupRoles(t *testing.T) {
	for _, role := range []string{"member", "admin", "creator"} {
		t.Run(role, func(t *testing.T) {
			ch := &tg.Channel{ID: 44, Megagroup: true, Gigagroup: true, Creator: role == "creator", SlowmodeEnabled: true, DefaultBannedRights: tg.ChatBannedRights{SendMessages: true}}
			if role == "admin" {
				ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true, BanUsers: true})
			}
			s, id := managedStore(t, ch, func(context.Context, bin.Encoder, bin.Decoder) error { t.Fatal("unexpected RPC"); return nil })
			s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: ch.ID, Megagroup: true, Min: true}})
			s.history.rememberGroupInfo(id, &tg.ChannelFull{SlowmodeSeconds: 60, BoostsUnrestrict: 3, BoostsApplied: 1})
			perms := s.SendPermissions(id)
			if !perms.Gigagroup || perms.Broadcast || s.CanSend(id) != (role != "member") || perms.SlowModeSeconds != 0 || perms.BoostsToLift != 0 {
				t.Fatal(perms)
			}
			if _, err := s.People(t.Context(), id, model.Invite, "", 0); !errors.Is(err, model.ErrChatInaccessible) {
				t.Fatal(err)
			}
			if role != "creator" && s.ConvertToGigagroup(t.Context(), id) == nil {
				t.Fatal("non-owner")
			}
		})
	}
}
