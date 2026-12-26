// SPDX-License-Identifier: Unlicense OR MIT

// The camera and the microphone of voice and video messages, for Go
// (pkg/voice, pkg/roundvideo). Each recording is told of by report, whose
// last call has the op "done" or "error"; one cancelled reports no more.
globalThis.mediaRecording = (() => {
	"use strict";
	const camera = {width: {ideal: 640}, height: {ideal: 480}, frameRate: {ideal: 30}};

	function problem(reason, message) {
		return Object.assign(new Error(message || reason), {reason});
	}

	// ask is getUserMedia with its errors told apart.
	async function ask(constraints) {
		try {
			return await navigator.mediaDevices.getUserMedia(constraints);
		} catch (error) {
			let reason = {NotAllowedError: "access", SecurityError: "access", NotReadableError: "busy", AbortError: "busy"}[error.name] || "device";
			if (error.name === "NotFoundError") {
				const kinds = (await navigator.mediaDevices.enumerateDevices().catch(() => [])).map(d => d.kind);
				reason = constraints.video && !kinds.includes("videoinput") ? "camera" : "microphone";
			}
			throw problem(reason, error.name + ": " + error.message);
		}
	}

	class Session {
		#undo = [];
		over = false;
		constructor(report) {
			this.report = data => {
				if (!this.over) report(data);
			};
		}
		// after is done once the recording is over, or now if it is.
		after(undo) {
			if (this.over) undo();
			else this.#undo.push(undo);
		}
		cancel() {
			this.over = true;
			for (const undo of this.#undo.splice(0)) undo();
		}
		last(data) {
			if (this.over) return;
			this.report(data);
			this.cancel();
		}
		fail(error) {
			this.last({op: "error", reason: error?.reason || "device", message: String(error?.message || error)});
		}
		// keep has the devices of stream let go at the end, and tells when
		// one is gone before.
		keep(stream) {
			for (const track of stream.getTracks()) {
				this.after(() => track.stop());
				track.addEventListener("ended", () => this.fail(problem("device", track.kind + " ended")));
			}
			return stream;
		}
		// hear sends the sound of stream to port, and gives what ends it: the
		// last of the sound is followed by null.
		async hear(stream, context, port) {
			await context.audioWorklet.addModule("recorder-worklet.js");
			if (this.over) return () => {};
			const node = new AudioWorkletNode(context, "komarugram-microphone", {numberOfOutputs: 0});
			context.createMediaStreamSource(stream).connect(node);
			node.port.postMessage({to: port}, [port]);
			// A context made without a click waits for one.
			context.resume().catch(() => {});
			return () => node.port.postMessage({flush: true});
		}
		// listen opens an audio context for the microphone, at 48 kHz where
		// the browser converts to it.
		listen(stream) {
			let context;
			try {
				context = new AudioContext({sampleRate: 48000});
				context.createMediaStreamSource(stream);
			} catch {
				context?.close();
				context = new AudioContext();
			}
			this.after(() => context.close());
			return context;
		}
		worker() {
			const worker = new Worker("recorder-worker.js");
			this.after(() => worker.terminate());
			worker.onerror = event => this.fail(problem("device", event.message || "recorder-worker.js does not start"));
			return worker;
		}
	}

	// run starts what, and gives what Go holds of it.
	function run(report, what) {
		const session = new Session(report);
		const controls = {cancel: () => session.cancel(), finish() {}, flip() {}};
		what(session, controls).catch(error => session.fail(error));
		return controls;
	}

	return {
		// supported tells what the browser has for it: a page has devices
		// over HTTPS and on localhost only.
		supported(video) {
			return !!(navigator.mediaDevices?.getUserMedia && globalThis.AudioWorkletNode && globalThis.AudioEncoder && globalThis.Worker &&
				(!video || globalThis.VideoEncoder && globalThis.OffscreenCanvas && HTMLVideoElement.prototype.requestVideoFrameCallback));
		},

		// voice reports the sound of the microphone, {op: "sound", bytes,
		// rate}, bytes being of 32-bit floats.
		voice: report => run(report, async (session, controls) => {
			let stop = null, stopped = false;
			controls.finish = () => {
				stopped = true;
				if (!stop) return session.last({op: "done"});
				stop();
				// The context may be asleep.
				setTimeout(() => session.last({op: "done"}), 500);
			};
			const stream = session.keep(await ask({audio: true}));
			if (session.over) return;
			const context = session.listen(stream);
			const {port1, port2} = new MessageChannel();
			port1.onmessage = ({data}) => {
				if (data) session.report({op: "sound", bytes: new Uint8Array(data.buffer), rate: context.sampleRate});
				else session.last({op: "done"});
			};
			stop = await session.hear(stream, context, port2);
			if (stopped) stop();
		}),

		// encode makes Opus of samples, the bytes of 16-bit ones: {op:
		// "done", packets}.
		encode: (samples, rate, report) => run(report, async session => {
			const worker = session.worker();
			worker.onmessage = ({data}) => data.op === "voice" ? session.last({op: "done", packets: data}) : session.fail(data);
			worker.postMessage({op: "voice", samples: samples.buffer, rate}, [samples.buffer]);
		}),

		// round records a video message. It reports {op: "camera", stream,
		// mirror, multiple} for each camera, {op: "level", level, duration},
		// and {op: "done"} with the packets.
		round: report => run(report, async (session, controls) => {
			const worker = session.worker();
			let codecs;
			const tried = new Promise(resolve => codecs = resolve);
			worker.onmessage = ({data}) => {
				if (data.op === "codecs") codecs(data);
				else if (data.op === "done") session.last(data);
				else if (data.op === "error") session.fail(data);
				else session.report(data);
			};
			const stream = session.keep(await ask({audio: true, video: {...camera, facingMode: "user"}}));
			if (session.over) return;
			const context = session.listen(stream), rate = context.sampleRate;
			worker.postMessage({op: "codecs", rate});
			const {video, audio} = await tried;
			if (session.over) return;
			if (!video || !audio) throw problem("encoder", "no encoder: video " + video + ", audio " + audio);

			let cameras = (await navigator.mediaDevices.enumerateDevices()).filter(d => d.kind === "videoinput");
			let track, unfollow = () => {};
			const use = next => {
				unfollow();
				track = next;
				// Seen as in a mirror, but for the camera on a phone's back.
				const mirror = track.getSettings().facingMode !== "environment";
				session.report({op: "camera", stream: new MediaStream([track]), mirror, multiple: cameras.length > 1});
				unfollow = follow(worker, track, mirror);
			};
			session.after(() => unfollow());
			const {port1, port2} = new MessageChannel();
			worker.postMessage({op: "round", video, audio, rate, microphone: port1}, [port1]);
			use(stream.getVideoTracks()[0]);
			const stop = await session.hear(new MediaStream(stream.getAudioTracks()), context, port2);
			controls.finish = stop;

			let flipping = false;
			controls.flip = async () => {
				if (flipping || session.over || cameras.length < 2) return;
				flipping = true;
				try {
					const at = cameras.findIndex(d => d.deviceId === track.getSettings().deviceId);
					// A phone opens one camera at a time.
					track.stop();
					let next, error;
					for (let i = 1; i <= cameras.length && !next && !session.over; i++) {
						const deviceId = {exact: cameras[(at + i) % cameras.length].deviceId};
						next = await ask({video: {...camera, deviceId}}).catch(e => void (error = e));
					}
					if (!next) throw error;
					session.keep(next);
					if (!session.over) use(next.getVideoTracks()[0]);
				} catch (error) {
					session.fail(error);
				} finally {
					flipping = false;
				}
			};
		}),
	};

	// follow sends the pictures of track to the worker, and gives what stops
	// it. Where the browser hands out the track's pictures, they do not pass
	// this thread.
	function follow(worker, track, mirror) {
		if (globalThis.MediaStreamTrackProcessor) {
			const {readable} = new MediaStreamTrackProcessor({track});
			worker.postMessage({op: "frames", readable, mirror}, [readable]);
			return () => {};
		}
		const video = document.createElement("video");
		let going = true;
		const next = () => {
			if (!going) return;
			const frame = new VideoFrame(video, {timestamp: 0});
			worker.postMessage({op: "frame", frame, at: performance.timeOrigin + performance.now(), mirror}, [frame]);
			video.requestVideoFrameCallback(next);
		};
		video.muted = video.playsInline = true;
		video.srcObject = new MediaStream([track]);
		video.requestVideoFrameCallback(next);
		video.play().catch(() => {});
		return () => {
			going = false;
			video.srcObject = null;
		};
	}
})();
