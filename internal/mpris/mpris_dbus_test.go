// SPDX-License-Identifier: Unlicense OR MIT

//go:build (linux && !android) || freebsd

package mpris

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// What plays is told as the spec's properties: microseconds, a track ID,
// the artist as a list, and nothing to control while nothing plays.
func TestProperties(t *testing.T) {
	st := State{
		Status: Paused, Track: 7, Title: "Song", Artist: "Band", ArtURL: "data:image/jpeg;base64,AA==",
		Length: 3 * time.Second, Position: time.Second, Rate: 1.5, MinRate: 0.5, MaxRate: 2, Volume: 0.4,
		CanNext: true, CanSeek: true, Loop: LoopPlaylist, Shuffle: true, CanOrder: true,
	}
	props := properties(st, Options{Identity: "KomaruGram", DesktopEntry: "komarugram-go"})
	player := props[playerIface]
	value := func(name string) any { return player[name].Value() }
	if value("PlaybackStatus") != "Paused" || value("Rate") != 1.5 || value("Volume") != 0.4 ||
		value("CanGoNext") != true || value("CanGoPrevious") != false || value("CanSeek") != true {
		t.Fatalf("player %v", player)
	}
	if value("LoopStatus") != "Playlist" || value("Shuffle") != true {
		t.Fatalf("order: %v %v", value("LoopStatus"), value("Shuffle"))
	}
	if _, ok := player["Position"]; ok {
		t.Error("Position is worked out when it is read, not kept")
	}
	meta := value("Metadata").(map[string]dbus.Variant)
	if meta["mpris:trackid"].Value() != dbus.ObjectPath("/komarugram/track/7") || meta["mpris:length"].Value() != int64(3_000_000) ||
		meta["xesam:title"].Value() != "Song" || meta["mpris:artUrl"].Value() != st.ArtURL {
		t.Fatalf("metadata %v", meta)
	}
	if artist, _ := meta["xesam:artist"].Value().([]string); len(artist) != 1 || artist[0] != "Band" {
		t.Fatalf("artist %v", meta["xesam:artist"])
	}
	if _, ok := meta["xesam:album"]; ok {
		t.Error("an unknown album is left out")
	}
	if props[rootIface]["DesktopEntry"].Value() != "komarugram-go" {
		t.Fatalf("root %v", props[rootIface])
	}
	none := properties(State{}, Options{})[playerIface]
	if none["CanPlay"].Value() != false || none["CanSeek"].Value() != false || none["Rate"].Value() != 1.0 {
		t.Fatalf("nothing playing: %v", none)
	}
	// Without a length the track cannot be moved through.
	st.Length = 0
	if properties(st, Options{})[playerIface]["CanSeek"].Value() != false {
		t.Error("a track of no length can seek")
	}
}

// Only what changed is told.
func TestChangedProperties(t *testing.T) {
	a := State{Status: Playing, Track: 1, Title: "A", Rate: 1, MinRate: 0.5, MaxRate: 2, Volume: 1}
	b := a
	b.Title, b.Volume = "B", 0.5
	changed := changedProperties(properties(a, Options{})[playerIface], properties(b, Options{})[playerIface])
	if len(changed) != 2 || changed["Metadata"].Value() == nil || changed["Volume"].Value() != 0.5 {
		t.Fatalf("changed %v", changed)
	}
	if len(changedProperties(properties(a, Options{})[playerIface], properties(a, Options{})[playerIface])) != 0 {
		t.Error("the same state changed")
	}
}

// The desktop is told of a jump: another track, or a move through it, by
// it or in a window; not of the track playing on, at its rate.
func TestSeeked(t *testing.T) {
	prev := State{Status: Playing, Track: 1, Position: time.Second, Length: time.Minute, Rate: 2}
	on := prev
	on.Position = 2 * time.Second
	if seeked(prev, on, 500*time.Millisecond) {
		t.Error("playing on at twice the speed is a jump")
	}
	moved := prev
	moved.Position = 30 * time.Second
	if !seeked(prev, moved, 500*time.Millisecond) {
		t.Error("a move through the track is no jump")
	}
	next := on
	next.Track = 2
	if !seeked(prev, next, 500*time.Millisecond) {
		t.Error("another track is no jump")
	}
	paused := prev
	paused.Status = Paused
	if seeked(paused, paused, 10*time.Second) {
		t.Error("a paused track moved")
	}
	if seeked(prev, State{}, time.Second) {
		t.Error("nothing playing is a jump")
	}
}

// The desktop's requests become commands of the player, as the spec has
// them: Seek is relative, past the end to the next track; SetPosition is
// for the track shown; a rate of 0 pauses.
func TestRequests(t *testing.T) {
	st := State{Status: Playing, Track: 3, Position: 10 * time.Second, Length: 20 * time.Second, Rate: 1, MinRate: 0.5, MaxRate: 2, CanSeek: true, CanNext: true}
	// Only music has an order the desktop may change.
	music := st
	music.CanOrder = true
	for _, tc := range []struct {
		name string
		got  func() (Command, bool)
		want Command
		ok   bool
	}{
		{"seek ahead", func() (Command, bool) { return seek(st, 5_000_000) }, Command{Kind: SetPosition, Position: 15 * time.Second}, true},
		{"seek back past the start", func() (Command, bool) { return seek(st, -30_000_000) }, Command{Kind: SetPosition}, true},
		{"seek past the end", func() (Command, bool) { return seek(st, 30_000_000) }, Command{Kind: Next}, true},
		{"set position", func() (Command, bool) { return setPosition(st, "/komarugram/track/3", 2_000_000) }, Command{Kind: SetPosition, Position: 2 * time.Second}, true},
		{"set position of another track", func() (Command, bool) { return setPosition(st, "/komarugram/track/2", 2_000_000) }, Command{}, false},
		{"set position past the end", func() (Command, bool) { return setPosition(st, "/komarugram/track/3", 21_000_000) }, Command{}, false},
		{"rate", func() (Command, bool) { return setRate(st, 1.5) }, Command{Kind: SetRate, Value: 1.5}, true},
		{"rate 0", func() (Command, bool) { return setRate(st, 0) }, Command{Kind: Pause}, true},
		{"rate out of range", func() (Command, bool) { return setRate(st, 4) }, Command{}, false},
		{"volume", func() (Command, bool) { return setVolume(st, 1.5) }, Command{Kind: SetVolume, Value: 1}, true},
		{"seek with nothing", func() (Command, bool) { return seek(State{}, 1) }, Command{}, false},
		{"loop", func() (Command, bool) { return setLoop(st, "Track") }, Command{}, false},
		{"loop of music", func() (Command, bool) { return setLoop(music, "Track") }, Command{Kind: SetLoop, Loop: LoopTrack}, true},
		{"loop unknown", func() (Command, bool) { return setLoop(music, "Forever") }, Command{}, false},
		{"shuffle", func() (Command, bool) { return setShuffle(st, true) }, Command{}, false},
		{"shuffle of music", func() (Command, bool) { return setShuffle(music, true) }, Command{Kind: SetShuffle, Shuffle: true}, true},
		{"shuffle as it is", func() (Command, bool) { return setShuffle(music, false) }, Command{}, false},
	} {
		got, ok := tc.got()
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: %+v, %v", tc.name, got, ok)
		}
	}
	noSeek := st
	noSeek.CanSeek = false
	if _, ok := seek(noSeek, 1_000_000); ok {
		t.Error("a track that cannot seek seeks")
	}
}
