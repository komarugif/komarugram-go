// Copyright 2021 The Oto Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

class OtoWorkletProcessor extends AudioWorkletProcessor {
	constructor({processorOptions}) {
		super();
		this.bufferSize_ = processorOptions.bufferSize;
		this.channelCount_ = processorOptions.channelCount;
		this.buf_ = new Float32Array();
		this.waitRecv_ = false;

		// Receive data from the main thread.
		this.port.onmessage = (event) => {
			const buf = event.data;
			const newBuf = new Float32Array(this.buf_.length + buf.length);
			newBuf.set(this.buf_);
			newBuf.set(buf, this.buf_.length);
			this.buf_ = newBuf;
			this.waitRecv_ = false;
		}
	}

	process(inputs, outputs, parameters) {
		const output = outputs[0];

		// If the buffer is too short, request more data and return silence.
		if (this.buf_.length < output[0].length*this.channelCount_) {
			if (!this.waitRecv_) {
				this.waitRecv_ = true;
				this.port.postMessage(null);
			}
			for (let i = 0; i < output.length; i++) {
				output[i].fill(0);
			}
			return true;
		}

		// If the buffer is short, request more data.
		if (this.buf_.length < this.bufferSize_*this.channelCount_ / 2 && !this.waitRecv_) {
			this.waitRecv_ = true;
			this.port.postMessage(null);
		}

		for (let i = 0; i < this.channelCount_; i++) {
			for (let j = 0; j < output[i].length; j++) {
				output[i][j] = this.buf_[j*this.channelCount_+i];
			}
		}
		this.buf_ = this.buf_.slice(output[0].length*this.channelCount_);
		return true;
	}
}
registerProcessor('oto-worklet-processor', OtoWorkletProcessor);

// The page sends interleaved stereo after resampling, stretching and fades.
// Count output frames for backpressure, but report source positions for
// the seek bar. A delayed start can play silence without advancing it.
class StereoProcessor extends AudioWorkletProcessor {
	constructor() {
		super();
		this.volume = 1;
		this.playing = false;
		this.reset(0, 0);
		this.port.onmessage = ({data}) => {
			if (data.close) {
				this.input?.close();
				this.closed = true;
				this.queue.length = 0;
			} else if (data.clear) {
				this.reset(data.generation, data.position);
			} else if ("volume" in data) {
				this.volume = data.volume;
			} else if ("playing" in data) {
				this.playing = data.playing;
				if (!this.playing && this.consumed !== this.reported) this.report();
			} else if (data.generation === this.generation) {
				if (data.input) {
					// The decoder worker sends mono Opus directly at 1×.
					this.input = data.input;
					let next = data.position;
					this.input.onmessage = ({data: samples}) => {
						if (this.closed || this.input !== data.input) return;
						const from = next;
						next += samples.length;
						this.queue.push({samples, from, to: next, mono: true});
						this.eof = next >= data.samples;
					};
				} else if (data.eof) {
					this.eof = true;
					if (!this.queue.length) this.report();
				} else {
					this.queue.push({samples: new Int16Array(data.pcm), from: data.from, to: data.to});
				}
			}
		};
	}

	reset(generation, position) {
		this.input?.close();
		this.input = null;
		this.generation = generation;
		this.position = position;
		this.queue = [];
		this.offset = this.consumed = this.reported = 0;
		this.eof = false;
	}

	report() {
		this.reported = this.consumed;
		this.port.postMessage([this.generation, this.position, this.consumed, this.eof && !this.queue.length]);
	}

	process(inputs, outputs) {
		if (this.closed) return false;
		if (!this.playing || !this.queue.length) return true;
		const [left, right] = outputs[0];
		const gain = this.volume / 32768;
		let i = 0;
		while (i < left.length && this.queue.length) {
			const {samples, from, to, mono} = this.queue[0];
			const frames = mono ? samples.length : samples.length / 2;
			const n = Math.min(left.length - i, frames - this.offset);
			for (let j = 0; j < n; j++, i++, this.offset++) {
				if (mono) {
					left[i] = right[i] = samples[this.offset] * gain;
				} else {
					left[i] = samples[2 * this.offset] * gain;
					right[i] = samples[2 * this.offset + 1] * gain;
				}
			}
			this.consumed += n;
			this.position = from + Math.floor((to - from) * this.offset / frames);
			if (this.offset === frames) {
				this.queue.shift();
				this.offset = 0;
			}
		}
		if (this.consumed - this.reported >= 1920 || !this.queue.length) this.report();
		return true;
	}
}
registerProcessor("komarugram-stereo", StereoProcessor);
