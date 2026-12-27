#!/bin/sh
# Builds vp8.wasm.zst: libvpx's VP8 encoder and decoder, those of calls, as a
# WebAssembly reactor module.
#
# What it needs is what ../../vp9/build/build.sh needs, whose headers it takes:
# clang with a wasm32 backend, wasm-ld, the WASI sysroot and builtins of
# wasi-sdk, make, perl, zstd, and SIMDe, through which libvpx's NEON intrinsics
# become WebAssembly SIMD.
#
#   WASI_SYSROOT=/path/to/wasi-sysroot RESOURCE_DIR=/path/to/resource-dir \
#     LIBVPX=/path/to/libvpx SIMDE=/path/to/simde ./build.sh
#
# Built from libvpx v1.17.0 and SIMDe v0.8.2 with the clang 19 and the make of
# Android's NDK r28c, the sysroot and the builtins of wasi-sdk 35, and
# compressed by klauspost/compress at its best level.
set -eu

: "${CLANG:=clang}"
: "${AR:=llvm-ar}"
: "${RANLIB:=llvm-ranlib}"
: "${NM:=llvm-nm}"
: "${MAKE:=make}"
: "${WASI_SYSROOT:?set WASI_SYSROOT}"
: "${RESOURCE_DIR:?set RESOURCE_DIR}"
: "${LIBVPX:?set LIBVPX to libvpx's sources}"
: "${SIMDE:?set SIMDE to SIMDe's sources}"

here=$(cd "$(dirname "$0")" && pwd)
headers="$here/../../vp9/build"
flags="--target=wasm32-wasip1 --sysroot=$WASI_SYSROOT -resource-dir $RESOURCE_DIR"
simd="-msimd128 -I$SIMDE -I$headers"

build="$LIBVPX/build-wasm-vp8"
mkdir -p "$build"
cd "$build"

# configure enables NEON when the compiler takes -march=armv8-a, which wasm32
# does not; the wrapper drops -march and passes the rest on.
cat >cc <<EOF
#!/bin/sh
for arg; do
  shift
  case "\$arg" in -march=*) ;; *) set -- "\$@" "\$arg" ;; esac
done
exec "$CLANG" "\$@"
EOF
chmod +x cc

CC="$PWD/cc" CXX="$PWD/cc" AR="$AR" RANLIB="$RANLIB" NM="$NM" LD="$PWD/cc" \
CFLAGS="$flags $simd -O3 -fno-strict-aliasing" CXXFLAGS="$flags $simd -O3" LDFLAGS="$flags" \
../configure --target=arm64-linux-gcc \
  --disable-neon-dotprod --disable-neon-i8mm --disable-sve --disable-sve2 \
  --disable-multithread --disable-runtime-cpu-detect \
  --disable-vp9 --enable-vp8-encoder --enable-vp8-decoder \
  --disable-examples --disable-tools --disable-docs --disable-unit-tests \
  --disable-webm-io --disable-libyuv --disable-postproc \
  --enable-static --disable-shared
grep -q '^#define HAVE_NEON 1' vpx_config.h || { echo "NEON was not enabled" >&2; exit 1; }
"$MAKE" -j"$(nproc)" libvpx.a

"$CLANG" $flags $simd -O3 -mexec-model=reactor -Wl,--strip-all \
  -I"$LIBVPX" -I"$build" \
  "$here/vp8shim.c" "$build/libvpx.a" \
  -o "$here/vp8.wasm"
zstd --ultra -22 -q -f "$here/vp8.wasm" -o "$here/../vp8.wasm.zst"
rm "$here/vp8.wasm"

echo "built $(cd "$here/.." && pwd)/vp8.wasm.zst"
