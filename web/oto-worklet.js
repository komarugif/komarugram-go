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

// A voice message at its original speed needs only mono to stereo and
// volume. The decoder owns the other end of the PCM port. The page sends
// controls and gets the number of frames actually played, including
// neither silence on underrun nor time paused.
class VoiceProcessor extends AudioWorkletProcessor {
	constructor() {
		super();
		this.volume = 1;
		this.playing = false;
		this.queue = [];
		this.port.onmessage = ({data}) => {
			if (data.close) {
				this.input?.close();
				this.closed = true;
			} else if (data.clear) {
				this.input?.close();
				this.input = null;
				this.queue = [];
			} else if (data.input) {
				this.input?.close();
				this.input = data.input;
				this.queue = [];
				this.offset = 0;
				this.generation = data.generation;
				this.position = this.reported = data.position;
				this.input.onmessage = e => {
					if (this.input === data.input) this.queue.push(e.data);
				};
			} else if ("volume" in data) {
				this.volume = data.volume;
			} else {
				this.playing = data.playing;
			}
		};
	}

	process(inputs, outputs) {
		if (this.closed) return false;
		if (!this.playing || !this.queue.length) return true;
		const [left, right] = outputs[0];
		const gain = this.volume / 32768;
		for (let i = 0; i < left.length && this.queue.length; i++) {
			const samples = this.queue[0];
			left[i] = right[i] = samples[this.offset++] * gain;
			this.position++;
			if (this.offset === samples.length) {
				this.queue.shift();
				this.offset = 0;
			}
		}
		if (this.position - this.reported >= 1920 || !this.queue.length) {
			this.reported = this.position;
			this.port.postMessage([this.generation, this.position]);
		}
		return true;
	}
}
registerProcessor("komarugram-voice", VoiceProcessor);
