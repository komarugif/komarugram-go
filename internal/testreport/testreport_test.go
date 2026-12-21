// SPDX-License-Identifier: Unlicense OR MIT

package testreport

import (
	"strings"
	"testing"
)

// A failed subtest is told with its own output, its parent by name; a
// package that panicked outside its tests with what it printed; a build
// that failed with the compiler's words; and nothing of what passed.
func TestReport(t *testing.T) {
	stream := strings.Join([]string{
		`{"Action":"run","Package":"a","Test":"TestOK"}`,
		`{"Action":"output","Package":"a","Test":"TestOK","Output":"quiet\n"}`,
		`{"Action":"pass","Package":"a","Test":"TestOK"}`,
		`{"Action":"pass","Package":"a"}`,
		`{"Action":"output","Package":"b","Test":"TestParent","Output":"=== RUN TestParent\n"}`,
		`{"Action":"output","Package":"b","Test":"TestParent/child","Output":"child.go:9: 1 attempts lost\n"}`,
		`{"Action":"fail","Package":"b","Test":"TestParent/child"}`,
		`{"Action":"fail","Package":"b","Test":"TestParent"}`,
		`{"Action":"fail","Package":"b"}`,
		`{"Action":"run","Package":"c","Test":"TestBoom"}`,
		`{"Action":"output","Package":"c","Test":"TestBoom","Output":"panic: boom\n"}`,
		`{"Action":"output","Package":"c","Output":"FAIL\tc\t0.01s\n"}`,
		`{"Action":"fail","Package":"c"}`,
		`{"ImportPath":"d","Action":"build-output","Output":"d.go:1: undefined: x\n"}`,
		`{"ImportPath":"d","Action":"build-fail"}`,
		`go: no such tool`,
	}, "\n")
	var raw strings.Builder
	rep, err := Read(strings.NewReader(stream), &raw)
	if err != nil {
		t.Fatal(err)
	}
	if raw.String() != stream+"\n" {
		t.Fatal("the stream was not kept whole")
	}
	var out strings.Builder
	if !rep.Write(&out) {
		t.Fatal("nothing failed")
	}
	got := out.String()
	for _, want := range []string{
		"=== b TestParent/child failed\nchild.go:9: 1 attempts lost\n",
		"=== b TestParent failed\n",
		"=== c failed outside its tests\n--- running TestBoom\npanic: boom\nFAIL\tc\t0.01s\n",
		"=== build of d failed\nd.go:1: undefined: x\n",
		"go: no such tool\n",
		"1 packages passed, 2 failed, 1 did not build\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"quiet", "=== RUN TestParent"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("%q in\n%s", unwanted, got)
		}
	}
}
