// SPDX-License-Identifier: Unlicense OR MIT

// The encoders of voice and video messages, of the browser's own (WebCodecs).
// Pictures and sound come here past the page's thread. What is made are the
// packets: Go puts them in a file.
"use strict";

const side = 400, fps = 30, limit = 60;
// In the order of what every client of Telegram plays. A browser may say it
// has an encoder which then does not start, so each is tried.
// The browser's own encoders go before the graphics card's: pictures this small
// cost the processor little, and a driver that fails takes the browser's GPU
// process down, the window with it. A phone may have the hardware's alone.
const h264 = ["avc1.64001f", "avc1.42e01f"];
const videoCodecs = [
	...h264.map(codec => ({codec, hardwareAcceleration: "prefer-software"})),
	...h264.map(codec => ({codec})),
	{codec: "vp09.00.21.08"},
];
const audioCodecs = ["mp4a.40.2", "opus"];

const now = () => performance.timeOrigin + performance.now();

function videoConfig({codec, ...encoder}) {
	const config = {...encoder, codec, width: side, height: side, bitrate: 1_000_000, framerate: fps, latencyMode: "realtime"};
	if (codec.startsWith("avc1")) config.avc = {format: "avc"};
	return config;
}

function audioConfig(codec, rate, bitrate) {
	const config = {codec, sampleRate: rate, numberOfChannels: 1, bitrate};
	if (codec === "opus") config.opus = {application: "voip", signal: "voice"};
	return config;
}

function sound(samples, rate, at) {
	return new AudioData({
		format: samples instanceof Int16Array ? "s16" : "f32", sampleRate: rate, numberOfChannels: 1,
		numberOfFrames: samples.length, timestamp: Math.round(at / rate * 1e6), data: samples,
	});
}

function canvas() {
	const canvas = new OffscreenCanvas(side, side);
	// In memory, not on the graphics card: the encoder reads each picture.
	return {canvas, context: canvas.getContext("2d", {alpha: false, willReadFrequently: true})};
}

// first is the first of codecs that encodes what feed gives it, in its order:
// a file made here has none but that, and Firefox reorders pictures of H.264's
// High profile in real time too.
async function first(Encoder, codecs, config, feed) {
	for (const codec of codecs) {
		let packets = 0, last = -1, ordered = true, encoder;
		try {
			if (!(await Encoder.isConfigSupported(config(codec))).supported) continue;
			const output = chunk => {
				packets++;
				ordered &&= chunk.timestamp > last;
				last = chunk.timestamp;
			};
			encoder = new Encoder({output, error() {}});
			encoder.configure(config(codec));
			feed(encoder);
			await encoder.flush();
		} catch {
			packets = 0;
		}
		if (encoder && encoder.state !== "closed") encoder.close();
		if (packets && ordered) return codec;
	}
	return null;
}

const videoCodec = () => first(VideoEncoder, videoCodecs, videoConfig, encoder => {
	const picture = canvas();
	for (let i = 0; i < 8; i++) {
		picture.context.fillStyle = `hsl(${i * 45} 50% 50%)`;
		picture.context.fillRect(i * 20, 0, side / 2, side);
		const frame = new VideoFrame(picture.canvas, {timestamp: Math.round(i * 1e6 / fps)});
		encoder.encode(frame, {keyFrame: i === 0});
		frame.close();
	}
});

const audioCodec = rate => first(AudioEncoder, audioCodecs, codec => audioConfig(codec, rate, 64000), encoder => {
	const data = sound(new Float32Array(rate / 10), rate, 0);
	encoder.encode(data);
	data.close();
});

// Packets are what an encoder put out.
class Packets {
	constructor(codec) {
		this.codec = codec;
		this.all = [];
		this.config = null;
	}

	add(chunk, metadata) {
		const description = metadata?.decoderConfig?.description;
		if (description && !this.config) {
			this.config = ArrayBuffer.isView(description)
				? new Uint8Array(description.buffer, description.byteOffset, description.byteLength).slice()
				: new Uint8Array(description).slice();
		}
		const data = new Uint8Array(chunk.byteLength);
		chunk.copyTo(data);
		this.all.push({data, at: chunk.timestamp, long: chunk.duration ?? 0, key: chunk.type === "key"});
	}

	message() {
		const data = new Uint8Array(this.all.reduce((n, p) => n + p.data.length, 0));
		let at = 0;
		for (const p of this.all) {
			data.set(p.data, at);
			at += p.data.length;
		}
		return {
			codec: this.codec, config: this.config, data,
			sizes: bytes(Uint32Array, this.all.map(p => p.data.length)),
			times: bytes(Float64Array, this.all.map(p => p.at)),
			lengths: bytes(Float64Array, this.all.map(p => p.long)),
			keys: Uint8Array.from(this.all, p => p.key ? 1 : 0),
		};
	}
}

const bytes = (Type, values) => new Uint8Array(Type.from(values).buffer);

// Round records a video message. Its time starts at the first picture that
// comes once there is sound, and is that of the sound.
class Round {
	constructor({video, audio, rate}) {
		this.rate = rate;
		this.video = new Packets(video.codec);
		this.audio = new Packets(audio);
		const fail = error => postMessage({op: "error", reason: "device", message: String(error)});
		this.pictures = new VideoEncoder({output: (c, m) => this.video.add(c, m), error: fail});
		this.pictures.configure(videoConfig(video));
		this.sounds = new AudioEncoder({output: (c, m) => this.audio.add(c, m), error: fail});
		this.sounds.configure(audioConfig(audio, rate, 64000));
		Object.assign(this, canvas());
		this.sent = 0;
		this.shown = -Infinity;
		this.keyed = -Infinity;
		this.told = 0;
		this.peak = 0;
	}

	hear(block) {
		if (this.ended) return;
		if (!block) return this.end(false);
		if (this.heardFrom === undefined) {
			this.heardFrom = now() - block.length / this.rate * 1000;
			this.heard = 0;
		}
		let start = 0;
		if (this.from !== undefined && !this.sent) {
			start = Math.max(0, Math.round((this.from - this.heardFrom) * this.rate / 1000) - this.heard);
		}
		this.heard += block.length;
		if (this.from === undefined || start >= block.length) return;
		block = block.slice(start, start + limit * this.rate - this.sent);
		const data = sound(block, this.rate, this.sent);
		this.sounds.encode(data);
		data.close();
		this.sent += block.length;
		for (const v of block) this.peak = Math.max(this.peak, Math.abs(v));
		const time = this.sent / this.rate;
		if (time - this.told >= 1 / 20) {
			postMessage({op: "level", level: Math.min(1, this.peak), duration: time});
			this.told = time;
			this.peak = 0;
		}
		if (this.sent >= limit * this.rate) this.end(true);
	}

	// see takes a picture shown at wall, in milliseconds.
	see(frame, wall, mirror) {
		if (this.ended || this.heardFrom === undefined) return;
		this.from ??= wall;
		const at = Math.max(0, wall - this.from);
		// A camera may give more pictures than are wanted, and a slow
		// computer may fall behind.
		if (at - this.shown < 600 / fps || this.pictures.encodeQueueSize > 4) return;
		const w = frame.displayWidth, h = frame.displayHeight, s = Math.min(w, h);
		const c = this.context;
		if (mirror) c.setTransform(-1, 0, 0, 1, side, 0);
		else c.resetTransform();
		c.drawImage(frame, (w - s) / 2, (h - s) / 2, s, s, 0, 0, side, side);
		const picture = new VideoFrame(this.canvas, {timestamp: Math.round(at * 1000)});
		const key = at - this.keyed >= 2000;
		this.pictures.encode(picture, {keyFrame: key});
		picture.close();
		this.shown = at;
		if (key) this.keyed = at;
		// The camera's exposure has settled a little later.
		if (!this.thumbnail || !this.settled) {
			this.settled = at >= 400;
			this.thumbnail = this.still();
		}
	}

	still() {
		const small = new OffscreenCanvas(240, 240);
		small.getContext("2d", {alpha: false, willReadFrequently: true}).drawImage(this.canvas, 0, 0, 240, 240);
		return small;
	}

	async end(full) {
		if (this.ended) return;
		this.ended = true;
		if (!this.sent || !this.thumbnail) return postMessage({op: "error", reason: "short", message: "nothing was recorded"});
		try {
			await Promise.all([this.pictures.flush(), this.sounds.flush()]);
			const blob = await this.thumbnail.convertToBlob({type: "image/jpeg", quality: 0.8});
			postMessage({
				op: "done", full, rate: this.rate, samples: this.sent, side,
				video: this.video.message(), audio: this.audio.message(),
				thumbnail: new Uint8Array(await blob.arrayBuffer()),
			});
		} catch (error) {
			postMessage({op: "error", reason: "device", message: String(error)});
		}
	}
}

let round, source = 0;

// follow reads the pictures of a camera until the next one's come.
async function follow(readable, mirror) {
	const mine = ++source, reader = readable.getReader();
	// The camera's clock is its own: the least time a picture took to get
	// here tells it from the clock here.
	let ahead = Infinity;
	for (;;) {
		const {done, value: frame} = await reader.read();
		if (done) return;
		if (mine !== source) {
			frame.close();
			reader.cancel();
			return;
		}
		ahead = Math.min(ahead, now() - frame.timestamp / 1000);
		round.see(frame, frame.timestamp / 1000 + ahead, mirror);
		frame.close();
	}
}

// voice encodes the samples of a voice message.
async function voice(samples, rate) {
	const packets = new Packets("opus");
	let failed;
	const encoder = new AudioEncoder({output: (c, m) => packets.add(c, m), error: e => failed = e});
	encoder.configure(audioConfig("opus", rate, 32000));
	for (let at = 0; at < samples.length && !failed; at += rate) {
		const data = sound(samples.subarray(at, at + rate), rate, at);
		encoder.encode(data);
		data.close();
		while (encoder.encodeQueueSize > 16) await new Promise(done => setTimeout(done, 2));
	}
	if (!failed) await encoder.flush();
	if (failed) throw failed;
	return packets.message();
}

const operations = {
	async codecs({rate}) {
		const [video, audio] = await Promise.all([videoCodec(), audioCodec(rate)]);
		postMessage({op: "codecs", video, audio});
	},
	round(options) {
		round = new Round(options);
		options.microphone.onmessage = ({data}) => round.hear(data);
	},
	frames: ({readable, mirror}) => follow(readable, mirror),
	// The page takes the pictures where the camera's own are not to be had.
	frame({frame, at, mirror}) {
		round.see(frame, at, mirror);
		frame.close();
	},
	async voice({samples, rate}) {
		postMessage({op: "voice", ...await voice(new Int16Array(samples), rate)});
	},
};

onmessage = async ({data}) => {
	try {
		await operations[data.op](data);
	} catch (error) {
		postMessage({op: "error", reason: "device", message: String(error)});
	}
};
