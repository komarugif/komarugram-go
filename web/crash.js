// SPDX-License-Identifier: Unlicense OR MIT

// Keep recent stderr even when DevTools discards the first console entries.
// Once Go starts a dump, reserve at least 64 KiB for the lead-up and keep
// the beginning of the dump even if it runs to thousands of goroutines.
class CrashLog {
	#bytes = new Uint8Array(2 * 1024 * 1024);
	#written = 0;
	#end = Infinity;
	#tail = "\n";
	#truncated = false;

	write(buf) {
		// Limit each scan so the prefix can also be at the end of a large write.
		for (let i = 0; i < buf.length; i += 8192) {
			if (this.#written === this.#end) {
				this.#truncated = true;
				break;
			}
			this.#append(buf.subarray(i, i + 8192));
		}
	}

	#decoder = new TextDecoder();
	#append(buf) {
		const capacity = this.#bytes.length;
		if (this.#end === Infinity) {
			// runtime.wasmWrite can split even the panic prefix across writes.
			const part = this.#tail + this.#decoder.decode(buf, { stream: true });
			if (/\n(?:panic:|fatal error:|runtime stack:)/.test(part)) {
				this.#end = this.#written + capacity - 65536;
			}
			this.#tail = part.slice(-16);
		}
		const n = Math.min(buf.length, this.#end - this.#written);
		if (n < buf.length) this.#truncated = true;
		// Copy now. Go can reuse the slice or grow its memory on the next call.
		const pos = this.#written % capacity;
		const split = Math.min(n, capacity - pos);
		this.#bytes.set(buf.subarray(0, split), pos);
		this.#bytes.set(buf.subarray(split, n));
		this.#written += n;
	}

	report(reason, memory) {
		const parts = [
			"KomaruGram js/wasm\n", new Date().toISOString(), "\n",
			reason, "\nWASM linear memory (bytes): ", String(memory), "\n\nGo stderr\n",
		];
		const pos = this.#written % this.#bytes.length;
		if (this.#written >= this.#bytes.length) {
			if (this.#written > this.#bytes.length) parts.push("[earlier output omitted]\n");
			parts.push(this.#bytes.subarray(pos));
		}
		parts.push(this.#bytes.subarray(0, pos));
		if (this.#truncated) parts.push("\n[dump truncated]\n");
		return new Blob(parts, { type: "text/plain;charset=utf-8" });
	}
}

// wasm_exec.js resumes Go from timers and event callbacks outside the
// go.run promise. Catch traps in both paths and stop only this instance.
async function runClient(go, instance, onExit) {
	const log = new CrashLog();
	fs.onStderr = buf => log.write(buf);
	let stopped = false;
	const finish = (code, error) => {
		if (stopped) return;
		stopped = true;
		// wasm_exec.js retries a missed timer until its id is gone.
		// A no-op resume alone would leave that loop spinning forever.
		for (const timer of go._scheduledTimeouts.values()) clearTimeout(timer);
		go._scheduledTimeouts.clear();
		delete fs.onStderr;
		if (code === 0) {
			onExit(0);
			return;
		}
		const reason = code === null ? String(error?.stack || error) : "Go exit code: " + code;
		onExit(code, log.report(reason, instance.exports.mem.buffer.byteLength));
	};
	go.exit = code => finish(code);
	const resume = go._resume.bind(go);
	go._resume = () => {
		if (stopped) return;
		try {
			resume();
		} catch (err) {
			finish(null, err);
			console.error(err);
		}
	};
	try {
		await go.run(instance);
	} catch (err) {
		finish(null, err);
		console.error(err);
	}
}
