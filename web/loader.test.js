// SPDX-License-Identifier: Unlicense OR MIT

// node --test web/loader.test.js
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");

async function busyPage(language) {
	const elements = {};
	const document = {
		documentElement: { lang: "ru" },
		getElementById(id) {
			return elements[id] ??= { hidden: true, removeAttribute() {} };
		},
		createElement: () => ({ getContext: () => ({}) }),
	};
	vm.runInNewContext(readFileSync(join(__dirname, "loader.js"), "utf8"), {
		document, navigator: { language }, location: { search: "" }, URLSearchParams,
		komarugramOffline: { update: async () => false },
		komarugramStore: { async open() { throw Object.assign(new Error("locked"), { code: "EBUSY" }); } },
		fs: {},
	});
	await new Promise(setImmediate);
	return { elements, lang: document.documentElement.lang };
}

test("the loader explains a locked profile before the client can supply translations", async () => {
	const { elements, lang } = await busyPage("uk-UA");
	assert.equal(lang, "uk");
	assert.equal(elements["status-text"].textContent, "KomaruGram уже відкрито в іншій вкладці.");
	assert.match(elements["status-note"].textContent, /Закрийте іншу вкладку/);
	assert.equal(elements["status-action"].textContent, "Спробувати ще раз");
	const ru = await busyPage("ru-RU");
	assert.equal(ru.elements["status-action"].textContent, "Попробовать снова");
});
