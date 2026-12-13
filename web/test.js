// SPDX-License-Identifier: Unlicense OR MIT

// Runs a Go test binary built for js/wasm in the page, on the file system in
// memory, as the client runs: test.html?bin=x.test.wasm&arg=-test.short.
// Each arg is one argument. The output goes to the console; window.goExit
// is the exit code once the binary has ended (docs/BUILD_WEB.md).
(async () => {
	"use strict";
	const query = new URLSearchParams(location.search);
	const go = new Go();
	go.argv = ["test", ...query.getAll("arg")];
	go.env = { HOME: "/home/web", TMPDIR: "/tmp" };
	await new Promise((done) => fs.mkdir("/tmp", 0o777, done));
	window.goExit = null;
	go.exit = (code) => { window.goExit = code; };
	const { instance } = await WebAssembly.instantiateStreaming(fetch(query.get("bin")), go.importObject);
	await go.run(instance);
})().catch((err) => {
	console.error("test page: " + err);
	window.goExit = -1;
});
