#!/bin/sh
# Builds quickjs.wasm.zst: Telegram's fork of QuickJS-ng, the JavaScript
# engine its clients run HTML widgets with
# (https://github.com/TelegramMessenger/quickjs, b526a817, 2026-11-10: the
# commit widget-sandbox v0.6.5 pins; QuickJS-ng 0.17 with Telegram's fixes),
# behind qjshim.c, as a WebAssembly reactor module.
#
# Needs zstd, which compresses the module, and
# clang with a wasm32 backend, wasm-ld, and the WASI sysroot plus the
# wasm32 compiler-rt builtins from https://github.com/WebAssembly/wasi-sdk
# (see ../../vp9/build/build.sh), and the fork's source:
#
#   WASI_SYSROOT=/path/to/wasi-sysroot RESOURCE_DIR=/path/to/resource-dir \
#     QUICKJS=/path/to/quickjs ./build.sh
#
# The module embedded was built with wasi-sdk 34 (CLANG its bin/clang,
# WASI_SYSROOT its share/wasi-sysroot, RESOURCE_DIR its lib/clang/23).
#
# A security release of widget-sandbox is a new commit of the fork: build
# from it, and change the commit here, in ../quickjs.go and in
# docs/THIRD_PARTY_LICENSES.md.
#
# The engine is built as the fork builds itself (QUICKJS_NG_BUILD, unsigned
# char), with no interrupts of wazero's and nothing of the system's: the
# module imports WASI for its clock and random numbers only, and the three
# functions of qjshim.c.
#
# The stack is 2 MB, below the data, so that running over it is a trap and
# not a write into the heap. QuickJS counts only this stack, of what C
# keeps in memory; pkg/quickjs gives it a limit below it (Limits.Stack).
#
# The fork is under the MIT license (../LICENSE.quickjs), so the module is
# embedded in the binary.
set -eu

: "${CLANG:=clang-22}"
: "${WASI_SYSROOT:?set WASI_SYSROOT}"
: "${RESOURCE_DIR:?set RESOURCE_DIR}"
: "${QUICKJS:?set QUICKJS to the fork of QuickJS-ng}"

here=$(cd "$(dirname "$0")" && pwd)

"$CLANG" --target=wasm32-wasip1 --sysroot="$WASI_SYSROOT" -resource-dir "$RESOURCE_DIR" \
	-O2 -mexec-model=reactor -Wl,--strip-all -Wl,--gc-sections \
	-Wl,-z,stack-size=2097152 -Wl,--stack-first \
	-ffunction-sections -fdata-sections -funsigned-char -Wall -Wno-unused-parameter \
	-DQUICKJS_NG_BUILD -D_GNU_SOURCE -D_WASI_EMULATED_SIGNAL -D_WASI_EMULATED_PROCESS_CLOCKS \
	-I"$QUICKJS" \
	"$QUICKJS/dtoa.c" "$QUICKJS/libregexp.c" "$QUICKJS/libunicode.c" "$QUICKJS/quickjs.c" \
	"$here/qjshim.c" -lwasi-emulated-signal -lwasi-emulated-process-clocks \
	-o "$here/quickjs.wasm"
# Embedded zstd-compressed at its highest level, from the file, so that
# the frame tells its size (pkg/unpack checks it); zstd writes no name or
# time, and the same build gives the same bytes.
zstd --ultra -22 -q -f "$here/quickjs.wasm" -o "$here/../quickjs.wasm.zst"
chmod 644 "$here/../quickjs.wasm.zst"
rm "$here/quickjs.wasm"
echo "built $(cd "$here/.." && pwd)/quickjs.wasm.zst"
