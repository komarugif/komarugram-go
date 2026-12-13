package preferences

import (
	"reflect"
	"strings"
	"testing"
)

// The demo's settings come from a file with only what it changes: the
// rest keeps its default, the demo's account ("") its own part, and
// what this version does not know is refused, a typo in a field's name
// with the rest.
func TestMemoryFrom(t *testing.T) {
	s, err := MemoryFrom([]byte(`{
		"global": {"theme": 2, "audio_volume": 40, "overlays": {"transparency": 10}},
		"accounts": {"": {"premium_media": true}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	g, want := s.Global(), defaults()
	if g.Theme != ThemeDark || g.AudioVolume != 40 || g.Overlays.Transparency != 10 {
		t.Fatalf("the file's settings did not take: theme %v, volume %d, transparency %d", g.Theme, g.AudioVolume, g.Overlays.Transparency)
	}
	if g.Language != want.Language || g.Overlays.MenusBlur != want.Overlays.MenusBlur || !g.ChatArchive {
		t.Fatalf("settings the file leaves out lost their defaults: %+v", g.Overlays)
	}
	if !s.PremiumMediaOf("") {
		t.Fatal("the demo's account did not take its part of the file")
	}

	for name, data := range map[string]string{
		"unknown field":  `{"global": {"audio_volum": 40}}`,
		"unknown nested": `{"global": {"overlays": {"blur": true}}}`,
		"other version":  `{"version": 99, "global": {}}`,
		"invalid value":  `{"global": {"theme": 7}}`,
		"two values":     `{"global": {}} {"global": {}}`,
	} {
		if _, err := MemoryFrom([]byte(data)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// What DefaultJSON prints is what MemoryFrom takes, and comes back as the
// settings out of the box.
func TestDefaultJSONRoundTrips(t *testing.T) {
	b, err := DefaultJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"audio_volume": 100`) {
		t.Fatalf("defaults left out a setting:\n%s", b)
	}
	s, err := MemoryFrom(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Global(); !reflect.DeepEqual(got, Memory().Global()) {
		t.Fatalf("the defaults printed read back otherwise:\n%+v\n%+v", got, Memory().Global())
	}
}
