// SPDX-License-Identifier: Unlicense OR MIT

// Runs a Go test binary built for js/wasm in the page, on the file system in
// memory, as the client runs: test.html?bin=x.test.wasm&arg=-test.short.
// Each arg is one argument. With disk in the query, the home and the
// temporary directory are on the browser's disk, as the client's home is
// (store.js), and stay there. The output goes to the console; window.goExit
// is the exit code once the binary has ended (docs/BUILD_WEB.md).
(async () => {
	"use strict";
	const query = new URLSearchParams(location.search);
	const go = new Go();
	go.argv = ["test", ...query.getAll("arg")];
	go.env = { HOME: "/home/web", TMPDIR: "/tmp" };
	if (query.has("disk")) {
		fs.mount("/home/web", await komarugramStore.open({ erase: query.get("disk") === "new" }));
		go.env.TMPDIR = "/home/web/tmp";
		go.env.KOMARUGRAM_STORE = "disk";
	}
	await new Promise((done) => fs.mkdir(go.env.TMPDIR, 0o777, done));
	window.goExit = null;
	go.exit = (code) => { window.goExit = code; };
	const { instance } = await WebAssembly.instantiateStreaming(fetch(query.get("bin")), go.importObject);
	await go.run(instance);
})().catch((err) => {
	console.error("test page: " + err);
	window.goExit = -1;
});
