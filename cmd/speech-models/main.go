// SPDX-License-Identifier: Unlicense OR MIT

// Command speech-models writes the catalog of the models that recognize
// speech on the device, built into the client:
//
//	go run ./cmd/speech-models [-revision COMMIT]
//
// It reads Telegram's list of tinyasr's models on Hugging Face at a commit, the
// newest without one, and pins each to it with its size and hash. Of the models
// it takes those the module the client was tested with can read.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"komarugram/internal/messenger/speech"
)

const (
	repository = "https://huggingface.co/TelegramMessenger/TinyASR"
	api        = "https://huggingface.co/api/models/TelegramMessenger/TinyASR"
	// version is the newest version of a model the module reads
	// (tinyasr_version).
	version = 10
)

func get(url string, v any) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func main() {
	log.SetFlags(0)
	revision := flag.String("revision", "", "the commit to pin; the newest by default")
	out := flag.String("o", "internal/messenger/speech/models.json", "the file to write")
	flag.Parse()
	if *revision == "" {
		var head struct{ SHA string }
		if err := get(api+"/revision/main", &head); err != nil {
			log.Fatal(err)
		}
		*revision = head.SHA
	}
	var tree []struct {
		Path string
		Size int64
		LFS  struct{ OID string }
	}
	if err := get(api+"/tree/"+*revision+"/models", &tree); err != nil {
		log.Fatal(err)
	}
	var list []struct {
		Languages []string
		Model     string
		Version   int
	}
	if err := get(repository+"/resolve/"+*revision+"/models.json", &list); err != nil {
		log.Fatal(err)
	}
	// A code is of the newest model that has it, the first of those.
	best := map[string]int{}
	for i, m := range list {
		for _, code := range m.Languages {
			if b, ok := best[code]; m.Version <= version && (!ok || m.Version > list[b].Version) {
				best[code] = i
			}
		}
	}
	var catalog speech.Catalog
	for i, m := range list {
		name := m.Model[strings.LastIndex(m.Model, "/")+1:]
		file := speech.File{Name: strings.TrimSuffix(name, ".gz")}
		for _, f := range tree {
			if f.Path == "models/"+name {
				file.URL, file.Size, file.SHA256 = repository+"/resolve/"+*revision+"/"+f.Path, f.Size, f.LFS.OID
			}
		}
		if file.SHA256 == "" {
			log.Fatalf("%s is not in the repository", name)
		}
		var codes []string
		for _, code := range m.Languages {
			if b, ok := best[code]; ok && b == i {
				codes = append(codes, code)
			}
		}
		switch {
		case len(codes) == 0:
		case codes[0] == "silero-vad":
			catalog.VAD = file
		case codes[0] == "tinypar":
			catalog.Paragraphs = file
		case codes[0] == "tinylid":
			catalog.Languages = file
		default:
			id, _, _ := strings.Cut(name, ".")
			catalog.Models = append(catalog.Models, speech.Model{ID: id, Languages: codes, File: file})
		}
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetIndent("", "\t")
	if err := e.Encode(catalog); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d models at %s", len(catalog.Models), *revision)
}
