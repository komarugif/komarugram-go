// SPDX-License-Identifier: Unlicense OR MIT

// A file system in memory for Go's js/wasm port. Go's os package calls
// globalThis.fs as Node's fs module, with callbacks; wasm_exec.js puts a
// stub there that fails every call. This one keeps files and directories in
// the page's memory, so that the client's settings, accounts and SQLite
// databases live where they do on the desktop. Everything is gone when the
// page is. Explicit downloads hand a snapshot to the browser.
//
// It must be loaded before wasm_exec.js, which keeps a globalThis.fs it
// finds.
(() => {
	"use strict";

	const S_IFMT = 0o170000, S_IFDIR = 0o040000, S_IFREG = 0o100000;
	// Linux's values; Go reads them from constants and passes them back.
	const constants = {
		O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2, O_CREAT: 0o100, O_EXCL: 0o200,
		O_TRUNC: 0o1000, O_APPEND: 0o2000, O_DIRECTORY: 0o200000,
	};

	const fail = (code, what) => {
		const err = new Error(code + ": " + what);
		err.code = code;
		return err;
	};

	let nextIno = 1;
	const now = () => Date.now();
	const newNode = (mode) => {
		const t = now();
		return {
			ino: nextIno++, mode, atimeMs: t, mtimeMs: t, ctimeMs: t,
			// A directory's entries, or a file's bytes and their length.
			entries: (mode & S_IFMT) === S_IFDIR ? new Map() : null,
			data: new Uint8Array(0), size: 0,
		};
	};
	const isDir = (node) => (node.mode & S_IFMT) === S_IFDIR;
	const root = newNode(S_IFDIR | 0o755);

	// The working directory is the root: the page has no other.
	const split = (path) => {
		const parts = [];
		for (const part of String(path).split("/")) {
			if (part === "" || part === ".") continue;
			if (part === "..") parts.pop();
			else parts.push(part);
		}
		return parts;
	};
	const lookup = (path) => {
		let node = root;
		for (const part of split(path)) {
			if (!isDir(node)) throw fail("ENOTDIR", path);
			node = node.entries.get(part);
			if (!node) throw fail("ENOENT", path);
		}
		return node;
	};
	// parentOf returns the directory a path is in and its last name.
	const parentOf = (path) => {
		const parts = split(path);
		if (parts.length === 0) throw fail("EEXIST", path);
		const name = parts.pop();
		const dir = lookup("/" + parts.join("/"));
		if (!isDir(dir)) throw fail("ENOTDIR", path);
		return [dir, name];
	};

	const grow = (node, size) => {
		if (size > node.data.length) {
			const data = new Uint8Array(Math.max(size, node.data.length * 2, 4096));
			data.set(node.data.subarray(0, node.size));
			node.data = data;
		}
	};
	const resize = (node, size) => {
		if (size < 0) throw fail("EINVAL", "size");
		grow(node, size);
		if (size < node.size) node.data.fill(0, size, node.size);
		node.size = size;
		node.mtimeMs = node.ctimeMs = now();
	};

	const fds = new Map();
	let nextFD = 3;
	const fileOf = (fd) => {
		const f = fds.get(fd);
		if (!f) throw fail("EBADF", "fd " + fd);
		return f;
	};

	const stat = (node) => ({
		dev: 1, ino: node.ino, mode: node.mode, nlink: 1, uid: 0, gid: 0, rdev: 0,
		size: isDir(node) ? 4096 : node.size, blksize: 4096,
		blocks: Math.ceil((isDir(node) ? 4096 : node.size) / 512),
		atimeMs: node.atimeMs, mtimeMs: node.mtimeMs, ctimeMs: node.ctimeMs,
		isDirectory() { return isDir(node); },
	});

	// Standard output and error go to the console, a line at a time.
	const decoders = { 1: new TextDecoder(), 2: new TextDecoder() };
	const lines = { 1: "", 2: "" };
	const writeConsole = (fd, buf) => {
		const text = decoders[fd].decode(buf, { stream: true });
		if (fd === 2) fs.onStderr?.(buf);
		lines[fd] += text;
		const nl = lines[fd].lastIndexOf("\n");
		if (nl !== -1) {
			(fd === 2 ? console.warn : console.log)(lines[fd].substring(0, nl));
			lines[fd] = lines[fd].substring(nl + 1);
		}
		return buf.length;
	};

	// sync runs an operation at once and hands its result to a Node-style
	// callback later, in a microtask, as Node does. Called back from inside
	// the call, Go would run its other goroutines until all of them wait
	// before the call could return (runtime.handleEvent): one that never
	// waits, polling for what the caller is about to do, would hang both.
	const sync = (op) => (...args) => {
		const callback = args.pop();
		let err = null, result;
		try {
			result = op(...args);
		} catch (e) {
			if (!e.code) throw e;
			err = e;
		}
		queueMicrotask(() => callback(err, result));
	};

	const fs = {
		constants,
		// Snapshot just the written bytes, without copying a large attachment
		// back through Wasm. Never navigate to untrusted content on our origin.
		download(path, name) {
			const node = lookup(path);
			if (isDir(node)) throw fail("EISDIR", path);
			const blob = new Blob([node.data.subarray(0, node.size)], { type: "application/octet-stream" });
			const a = document.createElement("a");
			a.download = name;
			const url = URL.createObjectURL(blob);
			try {
				a.href = url;
				document.body.appendChild(a);
				a.click();
			} finally {
				a.remove();
				// Give the browser time to consume the URL after the click.
				setTimeout(() => URL.revokeObjectURL(url), 60000);
			}
		},
		writeSync(fd, buf) {
			if (fd === 1 || fd === 2) return writeConsole(fd, buf);
			return fs._write(fd, buf, 0, buf.length, null);
		},
		_write(fd, buf, offset, length, position) {
			if (fd === 1 || fd === 2) return writeConsole(fd, buf.subarray(offset, offset + length));
			const f = fileOf(fd);
			if (!f.write) throw fail("EBADF", "not open for writing");
			const node = f.node;
			let at = position === null || position === undefined ? f.pos : position;
			if (f.append) at = node.size;
			const end = at + length;
			grow(node, end);
			node.data.set(buf.subarray(offset, offset + length), at);
			if (end > node.size) node.size = end;
			node.mtimeMs = node.ctimeMs = now();
			if (position === null || position === undefined) f.pos = end;
			return length;
		},
		open: sync((path, flags, mode) => {
			const access = flags & 3;
			let node;
			try {
				node = lookup(path);
				if (flags & constants.O_CREAT && flags & constants.O_EXCL) throw fail("EEXIST", path);
			} catch (err) {
				if (err.code !== "ENOENT" || !(flags & constants.O_CREAT)) throw err;
				const [dir, name] = parentOf(path);
				node = newNode(S_IFREG | (mode & 0o777));
				dir.entries.set(name, node);
				dir.mtimeMs = now();
			}
			if (flags & constants.O_DIRECTORY && !isDir(node)) throw fail("ENOTDIR", path);
			if (isDir(node) && access !== constants.O_RDONLY) throw fail("EISDIR", path);
			if (flags & constants.O_TRUNC && access !== constants.O_RDONLY) resize(node, 0);
			const fd = nextFD++;
			fds.set(fd, {
				node, pos: 0, append: !!(flags & constants.O_APPEND),
				read: access !== constants.O_WRONLY, write: access !== constants.O_RDONLY,
			});
			return fd;
		}),
		close: sync((fd) => {
			fileOf(fd);
			fds.delete(fd);
		}),
		read: sync((fd, buf, offset, length, position) => {
			const f = fileOf(fd);
			if (!f.read) throw fail("EBADF", "not open for reading");
			if (isDir(f.node)) throw fail("EISDIR", "read");
			const at = position === null || position === undefined ? f.pos : position;
			const n = Math.max(0, Math.min(length, f.node.size - at));
			buf.set(f.node.data.subarray(at, at + n), offset);
			if (position === null || position === undefined) f.pos = at + n;
			return n;
		}),
		write: sync((fd, buf, offset, length, position) => fs._write(fd, buf, offset, length, position)),
		fstat: sync((fd) => stat(fileOf(fd).node)),
		stat: sync((path) => stat(lookup(path))),
		lstat: sync((path) => stat(lookup(path))),
		fsync: sync((fd) => { fileOf(fd); }),
		ftruncate: sync((fd, length) => {
			const f = fileOf(fd);
			if (!f.write) throw fail("EINVAL", "not open for writing");
			resize(f.node, length);
		}),
		truncate: sync((path, length) => {
			const node = lookup(path);
			if (isDir(node)) throw fail("EISDIR", path);
			resize(node, length);
		}),
		mkdir: sync((path, perm) => {
			const [dir, name] = parentOf(path);
			if (dir.entries.has(name)) throw fail("EEXIST", path);
			dir.entries.set(name, newNode(S_IFDIR | (perm & 0o777)));
			dir.mtimeMs = now();
		}),
		readdir: sync((path) => {
			const node = lookup(path);
			if (!isDir(node)) throw fail("ENOTDIR", path);
			return [...node.entries.keys()];
		}),
		rename: sync((from, to) => {
			const [fromDir, fromName] = parentOf(from);
			const node = fromDir.entries.get(fromName);
			if (!node) throw fail("ENOENT", from);
			const [toDir, toName] = parentOf(to);
			// A directory cannot go inside itself.
			if (("/" + split(to).join("/") + "/").startsWith("/" + split(from).join("/") + "/") && split(to).length > split(from).length) {
				throw fail("EINVAL", to);
			}
			const old = toDir.entries.get(toName);
			if (old === node) return;
			if (old) {
				if (isDir(node) !== isDir(old)) throw fail(isDir(old) ? "EISDIR" : "ENOTDIR", to);
				if (isDir(old) && old.entries.size > 0) throw fail("ENOTEMPTY", to);
			}
			fromDir.entries.delete(fromName);
			toDir.entries.set(toName, node);
			fromDir.mtimeMs = toDir.mtimeMs = node.ctimeMs = now();
		}),
		unlink: sync((path) => {
			const [dir, name] = parentOf(path);
			const node = dir.entries.get(name);
			if (!node) throw fail("ENOENT", path);
			if (isDir(node)) throw fail("EISDIR", path);
			dir.entries.delete(name);
			dir.mtimeMs = now();
		}),
		rmdir: sync((path) => {
			const [dir, name] = parentOf(path);
			const node = dir.entries.get(name);
			if (!node) throw fail("ENOENT", path);
			if (!isDir(node)) throw fail("ENOTDIR", path);
			if (node.entries.size > 0) throw fail("ENOTEMPTY", path);
			dir.entries.delete(name);
			dir.mtimeMs = now();
		}),
		utimes: sync((path, atime, mtime) => {
			const node = lookup(path);
			node.atimeMs = atime * 1000;
			node.mtimeMs = mtime * 1000;
		}),
		chmod: sync((path, mode) => {
			const node = lookup(path);
			node.mode = (node.mode & S_IFMT) | (mode & 0o7777);
		}),
		fchmod: sync((fd, mode) => {
			const node = fileOf(fd).node;
			node.mode = (node.mode & S_IFMT) | (mode & 0o7777);
		}),
		chown: sync((path) => { lookup(path); }),
		fchown: sync((fd) => { fileOf(fd); }),
		lchown: sync((path) => { lookup(path); }),
		readlink: sync((path) => { lookup(path); throw fail("EINVAL", path); }),
		symlink: sync((path) => { throw fail("ENOSYS", "symlink"); }),
		link: sync((path) => { throw fail("ENOSYS", "link"); }),
	};

	globalThis.fs = fs;
	if (!globalThis.process) {
		globalThis.process = {
			getuid() { return 0; },
			getgid() { return 0; },
			geteuid() { return 0; },
			getegid() { return 0; },
			getgroups() { return []; },
			pid: 1,
			ppid: 0,
			umask() { return 0o022; },
			cwd() { return "/"; },
			chdir() { throw fail("ENOSYS", "chdir"); },
		};
	}
	if (!globalThis.path) {
		globalThis.path = {
			resolve(...segments) {
				let path = "";
				for (const s of segments) path = String(s).startsWith("/") ? s : path + "/" + s;
				return "/" + split(path).join("/");
			},
		};
	}
})();
