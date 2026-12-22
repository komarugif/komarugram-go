// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import "syscall/js"

// demoInPage is the address of the demo beside the page.
func demoInPage() string {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return ""
	}
	return js.Global().Get("URL").New(DemoPath+"/app.html", doc.Get("baseURI")).Get("href").String()
}
