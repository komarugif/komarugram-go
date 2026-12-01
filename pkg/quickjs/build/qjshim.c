// SPDX-License-Identifier: Unlicense OR MIT

// qjshim is Telegram's fork of QuickJS-ng as a WebAssembly reactor for
// pkg/quickjs: one runtime and one context per instance, set up the way
// Telegram's clients set theirs up (JS_SetMemoryLimit, JS_SetMaxStackSize,
// no module loader), with what their glue asks of an engine: scripts and
// precompiled bundles evaluated, global functions kept and called with
// strings, the job queue run a job at a time, and functions of the host's
// put on the global object.
//
// Whether a script has run long enough is the host's to say: the engine's
// interrupt handler asks it at every poll.
//
// What comes in is written by the host into the buffer qj_in gives; what
// goes out is read from qj_out. A call answers with an int64: the kind of
// its result above, the result's length in out below.
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "quickjs.h"

#define IMPORT(name) __attribute__((import_module("host"), import_name(#name)))
#define EXPORT(name) __attribute__((export_name(#name)))

// The kinds of a value that crosses, either way. The last three are only
// answers of a call from the host: a script's exception, described in out;
// a call the host interrupted; one that ran out of the heap's limit.
enum {
	KIND_UNDEFINED = 0,
	KIND_NULL,
	KIND_STRING,
	KIND_NUMBER, // 8 bytes, a little-endian double
	KIND_BYTES,
	KIND_ERROR,
	KIND_INTERRUPTED,
	KIND_MEMORY,
};

// interrupt asks whether the script must stop now.
IMPORT(interrupt) int host_interrupt(void);
// call calls the host's function fn with args, which are a count and then
// each argument, a length and its bytes, all 32 bits little-endian. It
// answers as calls from the host are answered, with the value kept by the
// host until take copies it out.
IMPORT(call) int64_t host_call(int fn, const uint8_t *args, int args_len);
IMPORT(take) void host_take(uint8_t *dst);

static JSRuntime *rt;
static JSContext *ctx;
static int interrupted;

static uint8_t *in;
static uint8_t *out;
static size_t out_cap;

// The functions kept by qj_capture, by name.
struct captured {
	char *name;
	JSValue fn;
};
static struct captured *kept;
static int kept_len;

static int64_t answer(int kind, size_t len) { return ((int64_t)kind << 32) | (int64_t)(uint32_t)len; }

// qj_in gives a buffer of n bytes for what the next call reads, in place
// of the one before; of none, it lets the buffer go.
EXPORT(qj_in) uint8_t *qj_in(uint32_t n) {
	free(in);
	in = n ? malloc(n) : NULL;
	return in;
}

EXPORT(qj_out) uint8_t *qj_out(void) { return out; }

// reserve_out makes out hold n bytes.
static int reserve_out(size_t n) {
	if (n <= out_cap) return 1;
	uint8_t *grown = realloc(out, n);
	if (!grown) return 0;
	out = grown;
	out_cap = n;
	return 1;
}

// set_out copies n bytes into out.
static int set_out(const void *p, size_t n) {
	if (!reserve_out(n)) return 0;
	if (n) memcpy(out, p, n);
	return 1;
}

static int64_t text(int kind, const char *s) {
	size_t n = strlen(s);
	return set_out(s, n) ? answer(kind, n) : answer(KIND_MEMORY, 0);
}

static int interrupt(JSContext *c, void *opaque) {
	if (!host_interrupt()) return 0;
	interrupted = 1;
	return 1;
}

// begin starts a call from the host. QuickJS measures its stack from where
// it was made: the exports are entered at one depth, and it is told again.
static void begin(void) {
	interrupted = 0;
	JS_UpdateStackTop(rt);
}

// property reads a property of an exception as text, NULL where it has
// none. Reading it may run the script's code, and throw.
static const char *property(JSContext *c, JSValueConst e, const char *name, size_t *len) {
	JSValue v = JS_GetPropertyStr(c, e, name);
	const char *s = NULL;
	if (!JS_IsException(v) && !JS_IsUndefined(v) && !JS_IsNull(v)) s = JS_ToCStringLen(c, len, v);
	JS_FreeValue(c, v);
	return s;
}

// failed answers a call with the exception pending in c: "name: message",
// and the stack on the lines after, as Telegram's clients describe one.
static int64_t failed(JSContext *c) {
	JSValue e = JS_GetException(c);
	if (interrupted) {
		JS_FreeValue(c, e);
		return answer(KIND_INTERRUPTED, 0);
	}
	if (JS_IsUninitialized(e)) return text(KIND_ERROR, "Error: unknown error");
	// Out of memory is an InternalError script cannot catch, or null where
	// the engine could not make even that.
	if (JS_IsNull(e)) return answer(KIND_MEMORY, 0);
	if (JS_IsUncatchableError(e)) {
		size_t n = 0;
		const char *message = property(c, e, "message", &n);
		int memory = !message || strcmp(message, "out of memory") == 0;
		if (message) JS_FreeCString(c, message);
		if (memory) {
			JS_FreeValue(c, e);
			JS_FreeValue(c, JS_GetException(c));
			return answer(KIND_MEMORY, 0);
		}
	}
	int64_t r;
	if (JS_IsObject(e)) {
		size_t nl = 0, ml = 0, sl = 0;
		const char *name = property(c, e, "name", &nl);
		const char *message = property(c, e, "message", &ml);
		const char *stack = property(c, e, "stack", &sl);
		if (!name) nl = 5;
		size_t n = nl + 2 + ml + (stack ? 1 + sl : 0);
		char *d = malloc(n ? n : 1);
		if (d) {
			char *p = d;
			memcpy(p, name ? name : "Error", nl), p += nl;
			memcpy(p, ": ", 2), p += 2;
			if (message) memcpy(p, message, ml), p += ml;
			if (stack) *p++ = '\n', memcpy(p, stack, sl);
			r = set_out(d, n) ? answer(KIND_ERROR, n) : answer(KIND_MEMORY, 0);
			free(d);
		} else {
			r = answer(KIND_MEMORY, 0);
		}
		if (name) JS_FreeCString(c, name);
		if (message) JS_FreeCString(c, message);
		if (stack) JS_FreeCString(c, stack);
	} else {
		size_t n = 0;
		const char *s = JS_ToCStringLen(c, &n, e);
		r = s ? (set_out(s, n) ? answer(KIND_ERROR, n) : answer(KIND_MEMORY, 0)) : text(KIND_ERROR, "unknown error");
		if (s) JS_FreeCString(c, s);
	}
	JS_FreeValue(c, e);
	// Describing it may have thrown again: nothing stays pending.
	JS_FreeValue(c, JS_GetException(c));
	return r;
}

// result answers a call with its value, which it frees: a string, a number
// or nothing, as Telegram's clients read one.
static int64_t result(JSValue v) {
	if (JS_IsException(v)) return failed(ctx);
	int64_t r = answer(KIND_UNDEFINED, 0);
	if (JS_IsString(v)) {
		size_t n = 0;
		const char *s = JS_ToCStringLen(ctx, &n, v);
		if (!s) {
			JS_FreeValue(ctx, v);
			return failed(ctx);
		}
		r = set_out(s, n) ? answer(KIND_STRING, n) : answer(KIND_MEMORY, 0);
		JS_FreeCString(ctx, s);
	} else if (JS_IsNumber(v)) {
		double d = 0;
		JS_ToFloat64(ctx, &d, v);
		r = set_out(&d, sizeof d) ? answer(KIND_NUMBER, sizeof d) : answer(KIND_MEMORY, 0);
	}
	JS_FreeValue(ctx, v);
	return r;
}

static uint32_t get32(const uint8_t *p) { return p[0] | p[1] << 8 | p[2] << 16 | (uint32_t)p[3] << 24; }
static void put32(uint8_t *p, uint32_t v) {
	for (int i = 0; i < 4; i++) p[i] = (uint8_t)(v >> (8 * i));
}

// The most arguments of a call that reach the host; those after are dropped.
#define MAX_ARGS 16

// host_function is every function of the host's, told apart by magic. Its
// arguments go as text: strings as they are, numbers written as Telegram's
// clients write them (whole ones without a fraction), the rest empty.
static JSValue host_function(JSContext *c, JSValueConst this, int argc, JSValueConst *argv, int magic) {
	const char *strings[MAX_ARGS];
	char numbers[MAX_ARGS][32];
	const char *texts[MAX_ARGS];
	size_t lens[MAX_ARGS];
	if (argc > MAX_ARGS) argc = MAX_ARGS;
	size_t total = 4;
	for (int i = 0; i < argc; i++) {
		strings[i] = NULL;
		texts[i] = "";
		lens[i] = 0;
		if (JS_IsString(argv[i])) {
			strings[i] = JS_ToCStringLen(c, &lens[i], argv[i]);
			if (!strings[i]) {
				while (i--) {
					if (strings[i]) JS_FreeCString(c, strings[i]);
				}
				return JS_EXCEPTION;
			}
			texts[i] = strings[i];
		} else if (JS_IsNumber(argv[i])) {
			double d = 0;
			JS_ToFloat64(c, &d, argv[i]);
			if (d == floor(d) && fabs(d) < 1e15)
				lens[i] = snprintf(numbers[i], sizeof numbers[i], "%lld", (long long)d);
			else
				lens[i] = snprintf(numbers[i], sizeof numbers[i], "%.17g", d);
			texts[i] = numbers[i];
		}
		total += 4 + lens[i];
	}
	uint8_t *args = malloc(total);
	if (args) {
		uint8_t *p = args;
		put32(p, argc), p += 4;
		for (int i = 0; i < argc; i++) {
			put32(p, lens[i]), p += 4;
			memcpy(p, texts[i], lens[i]), p += lens[i];
		}
	}
	for (int i = 0; i < argc; i++) {
		if (strings[i]) JS_FreeCString(c, strings[i]);
	}
	if (!args) return JS_ThrowOutOfMemory(c);
	int64_t r = host_call(magic, args, (int)total);
	free(args);
	int kind = (int)(r >> 32);
	size_t n = (uint32_t)r;
	uint8_t *value = malloc(n + 1);
	if (!value) return JS_ThrowOutOfMemory(c);
	if (n) host_take(value);
	value[n] = 0;
	JSValue v = JS_UNDEFINED;
	switch (kind) {
	case KIND_NULL:
		v = JS_NULL;
		break;
	case KIND_STRING:
		v = JS_NewStringLen(c, (const char *)value, n);
		break;
	case KIND_NUMBER: {
		double d = 0;
		if (n == sizeof d) memcpy(&d, value, sizeof d);
		v = JS_NewFloat64(c, d);
		break;
	}
	case KIND_BYTES:
		v = JS_NewArrayBufferCopy(c, value, n);
		break;
	case KIND_ERROR:
		v = JS_ThrowTypeError(c, "%s", (const char *)value);
		break;
	}
	free(value);
	return v;
}

// qj_new makes the runtime and its context: a heap of at most heap bytes,
// and a stack of at most stack bytes, which must be less than the module's
// own (build.sh).
EXPORT(qj_new) int qj_new(uint32_t heap, uint32_t stack) {
	rt = JS_NewRuntime();
	if (!rt) return -1;
	JS_SetMemoryLimit(rt, heap);
	JS_SetMaxStackSize(rt, stack);
	ctx = JS_NewContext(rt);
	if (!ctx) return -1;
	JS_SetInterruptHandler(rt, interrupt, NULL);
	return 0;
}

// qj_register puts the host's function fn on the global object under the
// name in the buffer, which ends in a zero.
EXPORT(qj_register) int qj_register(const char *name, int fn) {
	begin();
	JSValue f = JS_NewCFunctionMagic(ctx, host_function, name, 2, JS_CFUNC_generic_magic, fn);
	JSValue global = JS_GetGlobalObject(ctx);
	int r = JS_SetPropertyStr(ctx, global, name, f);
	JS_FreeValue(ctx, global);
	if (r < 0) JS_FreeValue(ctx, JS_GetException(ctx));
	return r < 0 ? -1 : 0;
}

// qj_eval evaluates code, which ends in a zero after its len bytes, as a
// script of the global scope or as a module, file naming it in stack
// traces.
EXPORT(qj_eval) int64_t qj_eval(const char *code, uint32_t len, const char *file, int module) {
	begin();
	return result(JS_Eval(ctx, code, len, file, module ? JS_EVAL_TYPE_MODULE : JS_EVAL_TYPE_GLOBAL));
}

// A bundle precompiled is the container Telegram ships beside each of its
// bundles (.qbc): "TWQB", the container's version, the source's length and
// its hash of 64 bits (FNV-1a from a basis of Telegram's), then the engine's bytecode of the script.
#define QBC_HEADER 24
#define QBC_FORMAT 1

static uint64_t fnv1a(const uint8_t *p, size_t n) {
	// Not the offset basis of FNV-1a: the one the containers were made with.
	uint64_t h = 1469598103934665603ULL;
	while (n--) h = (h ^ *p++) * 1099511628211ULL;
	return h;
}

// qj_eval_bytecode runs a bundle from its bytecode, once the container is
// found made from this source. The bytecode itself is not checked by the
// engine: it is the host's own, never a stranger's.
EXPORT(qj_eval_bytecode) int64_t qj_eval_bytecode(const uint8_t *blob, uint32_t len, const uint8_t *source, uint32_t source_len) {
	begin();
	if (len < QBC_HEADER || memcmp(blob, "TWQB", 4) != 0) return text(KIND_ERROR, "TypeError: bytecode: not a TWQB container");
	if (get32(blob + 4) != QBC_FORMAT) return text(KIND_ERROR, "TypeError: bytecode: a container of another version");
	uint64_t h = fnv1a(source, source_len);
	if (get32(blob + 8) != source_len || get32(blob + 12) != 0 || get32(blob + 16) != (uint32_t)h || get32(blob + 20) != (uint32_t)(h >> 32))
		return text(KIND_ERROR, "TypeError: bytecode: compiled from another source");
	JSValue fn = JS_ReadObject(ctx, blob + QBC_HEADER, len - QBC_HEADER, JS_READ_OBJ_BYTECODE);
	if (JS_IsException(fn)) return failed(ctx);
	return result(JS_EvalFunction(ctx, fn));
}

// qj_compile compiles code, as qj_eval is given it, into such a container
// in out: the source dropped, the lines of stack traces kept.
EXPORT(qj_compile) int64_t qj_compile(const char *code, uint32_t len, const char *file) {
	begin();
	JSValue fn = JS_Eval(ctx, code, len, file, JS_EVAL_TYPE_GLOBAL | JS_EVAL_FLAG_COMPILE_ONLY);
	if (JS_IsException(fn)) return failed(ctx);
	size_t n = 0;
	uint8_t *bytecode = JS_WriteObject(ctx, &n, fn, JS_WRITE_OBJ_BYTECODE | JS_WRITE_OBJ_STRIP_SOURCE);
	JS_FreeValue(ctx, fn);
	if (!bytecode) return failed(ctx);
	uint8_t header[QBC_HEADER] = "TWQB";
	uint64_t h = fnv1a((const uint8_t *)code, len);
	put32(header + 4, QBC_FORMAT);
	put32(header + 8, len);
	put32(header + 12, 0);
	put32(header + 16, (uint32_t)h);
	put32(header + 20, (uint32_t)(h >> 32));
	int64_t r = answer(KIND_MEMORY, 0);
	if (n <= UINT32_MAX - QBC_HEADER && reserve_out(QBC_HEADER + n)) {
		memcpy(out, header, QBC_HEADER);
		memcpy(out + QBC_HEADER, bytecode, n);
		r = answer(KIND_BYTES, QBC_HEADER + n);
	}
	js_free(ctx, bytecode);
	return r;
}

static JSValue global_property(const char *name) {
	JSValue global = JS_GetGlobalObject(ctx);
	JSValue v = JS_GetPropertyStr(ctx, global, name);
	JS_FreeValue(ctx, global);
	return v;
}

// qj_capture keeps the global function of this name, for qj_call to call
// even after the script's global object has lost it. It answers 1, or 0
// where there is no such function.
EXPORT(qj_capture) int qj_capture(const char *name) {
	begin();
	JSValue fn = global_property(name);
	if (!JS_IsFunction(ctx, fn)) {
		JS_FreeValue(ctx, fn);
		JS_FreeValue(ctx, JS_GetException(ctx));
		return 0;
	}
	for (int i = 0; i < kept_len; i++) {
		if (strcmp(kept[i].name, name) == 0) {
			JS_FreeValue(ctx, kept[i].fn);
			kept[i].fn = fn;
			return 1;
		}
	}
	struct captured *grown = realloc(kept, (kept_len + 1) * sizeof *kept);
	char *copy = strdup(name);
	if (grown) kept = grown;
	if (!grown || !copy) {
		free(copy);
		JS_FreeValue(ctx, fn);
		return 0;
	}
	kept[kept_len].name = copy;
	kept[kept_len].fn = fn;
	kept_len++;
	return 1;
}

// qj_call calls the function of this name, a kept one or else a global
// one, with the strings of args, written as the host's functions are
// given theirs.
EXPORT(qj_call) int64_t qj_call(const char *name, const uint8_t *args, uint32_t args_len) {
	begin();
	JSValue fn = JS_UNDEFINED;
	for (int i = 0; i < kept_len; i++) {
		if (strcmp(kept[i].name, name) == 0) fn = JS_DupValue(ctx, kept[i].fn);
	}
	if (JS_IsUndefined(fn)) fn = global_property(name);
	if (!JS_IsFunction(ctx, fn)) {
		JS_FreeValue(ctx, fn);
		JS_FreeValue(ctx, JS_GetException(ctx));
		return text(KIND_ERROR, "TypeError: not a function");
	}
	JSValue argv[MAX_ARGS];
	uint32_t argc = args_len >= 4 ? get32(args) : 0;
	if (argc > MAX_ARGS) argc = MAX_ARGS;
	const uint8_t *p = args + 4, *end = args + args_len;
	uint32_t made = 0;
	int bad = 0;
	for (; made < argc; made++) {
		if (end - p < 4) break;
		uint32_t n = get32(p);
		p += 4;
		if ((size_t)(end - p) < n) break;
		argv[made] = JS_NewStringLen(ctx, (const char *)p, n);
		p += n;
		if (JS_IsException(argv[made])) {
			bad = 1;
			break;
		}
	}
	JSValue v = bad ? JS_EXCEPTION : JS_Call(ctx, fn, JS_UNDEFINED, (int)made, argv);
	for (uint32_t i = 0; i < made; i++) JS_FreeValue(ctx, argv[i]);
	JS_FreeValue(ctx, fn);
	return result(v);
}

// qj_job runs one job of the queue, a promise's reaction: it answers null
// where the queue is empty, undefined for a job run, or the job's failure.
EXPORT(qj_job) int64_t qj_job(void) {
	begin();
	JSContext *c = ctx;
	int r = JS_ExecutePendingJob(rt, &c);
	if (r < 0) return failed(c ? c : ctx);
	return answer(r ? KIND_UNDEFINED : KIND_NULL, 0);
}

EXPORT(qj_job_pending) int qj_job_pending(void) { return JS_IsJobPending(rt); }

// qj_memory is what the script's heap holds, in bytes, as the heap's limit
// counts it.
EXPORT(qj_memory) uint32_t qj_memory(void) {
	JSMemoryUsage u;
	JS_ComputeMemoryUsage(rt, &u);
	return (uint32_t)u.malloc_size;
}
