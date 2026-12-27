#!/bin/sh
# Builds opusdec.wasm.zst: libopus's decoder as a WebAssembly reactor module;
# KIND=call builds opuscall.wasm.zst, the encoder and the decoder of calls.
#
# Needs zstd, which compresses the module, and
# clang with a wasm32 backend, wasm-ld, and the WASI sysroot plus the
# wasm32 compiler-rt builtins from https://github.com/WebAssembly/wasi-sdk
# (see ../../vp9/build/build.sh), and libopus's sources
# (https://github.com/xiph/opus, v1.6.1):
#
#   WASI_SYSROOT=/path/to/wasi-sysroot RESOURCE_DIR=/path/to/resource-dir \
#     OPUS=/path/to/opus [KIND=call] ./build.sh
#
# opuscall was built with the clang 19 of Android's NDK r28c, the sysroot and
# the builtins of wasi-sdk 35, and compressed by klauspost/compress at its
# best level.
#
# libopus is BSD-licensed, so the module is embedded in the binary. Its
# sources are compiled as they are, float build, without the optional
# neural network parts (deep PLC, DRED, OSCE); the linker keeps what the
# decoder uses.
set -eu

: "${CLANG:=clang-22}"
: "${WASI_SYSROOT:?set WASI_SYSROOT}"
: "${RESOURCE_DIR:?set RESOURCE_DIR}"
: "${OPUS:?set OPUS to libopus's sources}"

here=$(cd "$(dirname "$0")" && pwd)
case "${KIND:=decoder}" in
  decoder) shim=opusshim.c name=opusdec ;;
  call) shim=opuscallshim.c name=opuscall ;;
  *) echo "KIND is decoder or call" >&2; exit 1 ;;
esac
cd "$OPUS"

# The source lists of libopus's own makefiles.
sources() {
	for var in "$@"; do
		awk -v v="$var" '
			$1 == v && $2 == "=" { on = 1; next }
			on { line = $0; sub(/\\$/, "", line); n = split(line, f); for (i = 1; i <= n; i++) print f[i]; if ($0 !~ /\\$/) on = 0 }
		' opus_sources.mk celt_sources.mk silk_sources.mk
	done
}

"$CLANG" --target=wasm32-wasip1 --sysroot="$WASI_SYSROOT" -resource-dir "$RESOURCE_DIR" \
	-O2 -msimd128 -mexec-model=reactor -Wl,--strip-all \
	-DOPUS_BUILD -DVAR_ARRAYS -DHAVE_LRINT -DHAVE_LRINTF \
	-Iinclude -Icelt -Isilk -Isilk/float -Isrc \
	$(sources OPUS_SOURCES OPUS_SOURCES_FLOAT CELT_SOURCES SILK_SOURCES SILK_SOURCES_FLOAT) \
	"$here/$shim" \
	-o "$here/$name.wasm"
# Embedded zstd-compressed at its highest level, from the file, so that
# the frame tells its size (pkg/unpack checks it); zstd writes no name or
# time, and the same build gives the same bytes.
zstd --ultra -22 -q -f "$here/$name.wasm" -o "$here/../$name.wasm.zst"
rm "$here/$name.wasm"

echo "built $(cd "$here/.." && pwd)/$name.wasm.zst"
