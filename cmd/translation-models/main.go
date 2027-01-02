// SPDX-License-Identifier: Unlicense OR MIT

// Command translation-models writes the catalog of the languages the client
// translates on the device, built into it:
//
//	go run ./cmd/translation-models [-revision COMMIT]
//
// It reads tinytranslate's list of languages on GitHub at a commit, the newest
// without one, and pins each file to it with its size and hash. GitHub tells no
// hash of a file's content that the client could check, so all of them are
// downloaded, some 1.5 GB, and none kept.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"komarugram/internal/messenger/translation"
)

const (
	raw = "https://raw.githubusercontent.com/dkaraush/tinytranslate/"
	api = "https://api.github.com/repos/dkaraush/tinytranslate/commits/"
)

// open answers the body of url, asked for again when the server would not.
func open(url string) (io.ReadCloser, error) {
	var last error
	for try := range 4 {
		time.Sleep(time.Duration(try) * 5 * time.Second)
		resp, err := http.Get(url)
		if err == nil && resp.StatusCode == http.StatusOK {
			return resp.Body, nil
		}
		if last = err; err == nil {
			resp.Body.Close()
			last = fmt.Errorf("%s: %s", url, resp.Status)
		}
	}
	return nil, last
}

func get(url string, v any) error {
	body, err := open(url)
	if err != nil {
		return err
	}
	defer body.Close()
	return json.NewDecoder(body).Decode(v)
}

func sum(url string) (translation.Sum, error) {
	body, err := open(url)
	if err != nil {
		return translation.Sum{}, err
	}
	defer body.Close()
	h := sha256.New()
	n, err := io.Copy(h, body)
	return translation.Sum{Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, err
}

func main() {
	log.SetFlags(0)
	revision := flag.String("revision", "", "the commit to pin; the newest by default")
	out := flag.String("o", "internal/messenger/translation/languages.json", "the file to write")
	flag.Parse()
	if *revision == "" {
		var head struct{ SHA string }
		if err := get(api+"HEAD", &head); err != nil {
			log.Fatal(err)
		}
		*revision = head.SHA
	}
	catalog := translation.Pinned{Base: raw + *revision + "/models"}
	var list []struct {
		Lang       []string
		File       string
		InputFile  string `json:"input_file"`
		OutputFile string `json:"output_file"`
	}
	if err := get(catalog.Base+"/models.json", &list); err != nil {
		log.Fatal(err)
	}
	type job struct {
		name string
		to   *translation.Sum
	}
	jobs := []job{{translation.CoreName, &catalog.Core}}
	for _, l := range list {
		if l.InputFile == "" {
			continue
		}
		code := l.Lang[0]
		words, in, out := translation.Names(code)
		const ext = translation.Extension + ".gz"
		if l.File != words+ext || l.InputFile != in+ext || l.OutputFile != out+ext {
			log.Fatalf("the files of %s are named otherwise: %s, %s, %s", code, l.File, l.InputFile, l.OutputFile)
		}
		catalog.Languages = append(catalog.Languages, translation.PinnedLanguage{Code: code})
	}
	for i := range catalog.Languages {
		l := &catalog.Languages[i]
		words, in, out := translation.Names(l.Code)
		jobs = append(jobs, job{words, &l.Words}, job{in, &l.In}, job{out, &l.Out})
	}
	queue := make(chan job)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for j := range queue {
				s, err := sum(catalog.Base + "/" + j.name + translation.Extension + ".gz")
				if err != nil {
					log.Fatalf("%s: %v", j.name, err)
				}
				*j.to = s
			}
		})
	}
	for i, j := range jobs {
		if i%25 == 0 {
			log.Printf("%d of %d files", i, len(jobs))
		}
		queue <- j
	}
	close(queue)
	workers.Wait()
	// A language a line: a newer catalog shows what changed in it.
	var b bytes.Buffer
	core, err := json.Marshal(catalog.Core)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(&b, "{\n\t\"base\": %q,\n\t\"core\": %s,\n\t\"languages\": [\n", catalog.Base, core)
	for i, l := range catalog.Languages {
		line, err := json.Marshal(l)
		if err != nil {
			log.Fatal(err)
		}
		end := ","
		if i == len(catalog.Languages)-1 {
			end = ""
		}
		fmt.Fprintf(&b, "\t\t%s%s\n", line, end)
	}
	b.WriteString("\t]\n}\n")
	if err := os.WriteFile(*out, b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d languages at %s: %s", len(catalog.Languages), *revision, strings.TrimSuffix(*out, "\n"))
}
