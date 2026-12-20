// SPDX-License-Identifier: Unlicense OR MIT

package langid

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"komarugram/pkg/unpack"
)

// detector loads the module KOMARUGRAM_LANGID names, the absolute path of
// a langid.wasm or langid.wasm.zst: it is not in this repository.
func detector(t *testing.T) *Detector {
	t.Helper()
	path := os.Getenv("KOMARUGRAM_LANGID")
	if path == "" {
		t.Skip("set KOMARUGRAM_LANGID to a langid.wasm")
	}
	module, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(module, []byte{0x28, 0xb5, 0x2f, 0xfd}) {
		if module, err = unpack.Zstd(module); err != nil {
			t.Fatal(err)
		}
	}
	d, err := New(context.Background(), module)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// Posts are told by their language, the most probable first; a greeting
// alone is not sure of it, and an empty text has none.
func TestDetect(t *testing.T) {
	d := detector(t)
	ctx := context.Background()
	for _, c := range []struct{ want, text string }{
		{"ru", "Рассвет над Байкалом. Утром здесь совсем тихо."},
		{"uk", "Сьогодні у Києві буде сонячно, без опадів."},
		{"en", "Go 1.27 is out: what's new in the standard library"},
		{"de", "Heute Abend spielt die Mannschaft gegen Bayern München."},
		{"ja", "今日は東京で桜が満開になりました。"},
	} {
		guesses, err := d.Detect(ctx, c.text, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(guesses) == 0 || guesses[0].Language != c.want || guesses[0].Probability < 0.8 {
			t.Fatalf("%q: %+v, want %s", c.text, guesses, c.want)
		}
		for i := 1; i < len(guesses); i++ {
			if guesses[i].Probability > guesses[i-1].Probability {
				t.Fatalf("%q: guesses out of order: %+v", c.text, guesses)
			}
		}
	}
	if guesses, err := d.Detect(ctx, "Hello!", 1); err != nil || len(guesses) != 1 || guesses[0].Probability > 0.5 {
		t.Fatalf("a greeting alone: %+v, %v", guesses, err)
	}
	if guesses, err := d.Detect(ctx, "  \n ", 1); err != nil || len(guesses) != 0 {
		t.Fatalf("an empty text: %+v, %v", guesses, err)
	}
}

// A long post is read from its start, cut at a rune, and lines do not
// end it.
func TestDetectLong(t *testing.T) {
	d := detector(t)
	long := "Сегодня\nв Москве прошёл большой концерт на Красной площади. " + strings.Repeat("ж", MaxText)
	if c := clip(long); len(c) > MaxText || !utf8.ValidString(c) {
		t.Fatalf("clipped to %d bytes, valid %v", len(c), utf8.ValidString(c))
	}
	guesses, err := d.Detect(context.Background(), long, 1)
	if err != nil || len(guesses) != 1 {
		t.Fatalf("%+v, %v", guesses, err)
	}
}

// Windows ask at once: one call at a time reaches the instance.
func TestDetectConcurrent(t *testing.T) {
	d := detector(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			text, want := "Dzisiaj w Warszawie odbędzie się koncert na rynku.", "pl"
			if i%2 == 1 {
				text, want = "Le gouvernement a annoncé de nouvelles mesures ce matin.", "fr"
			}
			for range 20 {
				guesses, err := d.Detect(context.Background(), text, 1)
				if err != nil || len(guesses) != 1 || guesses[0].Language != want {
					t.Errorf("%+v, %v", guesses, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// An instance a call lost is made again for the next text.
func TestDetectAfterDrop(t *testing.T) {
	d := detector(t)
	d.mu.Lock()
	d.drop(context.Background())
	d.mu.Unlock()
	if guesses, err := d.Detect(context.Background(), "Il partito di stasera sarà decisivo.", 1); err != nil || len(guesses) != 1 || guesses[0].Language != "it" {
		t.Fatalf("%+v, %v", guesses, err)
	}
	d.Close()
	if _, err := d.Detect(context.Background(), "text", 1); err == nil {
		t.Fatal("a closed detector detected")
	}
}
