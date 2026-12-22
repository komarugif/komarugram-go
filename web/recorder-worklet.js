// SPDX-License-Identifier: Unlicense OR MIT

// The microphone, a block at a time, in one channel. The blocks go to the
// port given, past the page's thread, which Go may be holding.
class Microphone extends AudioWorkletProcessor {
	constructor() {
		super();
		this.block = new Float32Array(1024);
		this.filled = 0;
		this.heard = false;
		this.port.onmessage = ({data}) => {
			if (data.to) {
				this.to = data.to;
			} else if (data.flush && this.to) {
				this.send();
				this.to.postMessage(null);
				this.to = null;
			}
		};
	}

	send() {
		if (!this.filled) return;
		const block = this.block.slice(0, this.filled);
		this.filled = 0;
		this.to.postMessage(block, [block.buffer]);
	}

	process([channels]) {
		if (!this.to) return true;
		// A microphone muted by the system gives no channels: it is silent,
		// and the time goes on.
		this.heard ||= channels.length > 0;
		if (!this.heard) return true;
		const n = channels[0]?.length ?? 128;
		for (let i = 0; i < n; i++) {
			let sum = 0;
			for (const channel of channels) sum += channel[i];
			this.block[this.filled++] = channels.length ? sum / channels.length : 0;
			if (this.filled === this.block.length) this.send();
		}
		return true;
	}
}
registerProcessor("komarugram-microphone", Microphone);
