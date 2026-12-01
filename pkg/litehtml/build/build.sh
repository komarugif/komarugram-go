#!/bin/sh
# Builds litehtml.wasm.zst: twidget, the renderer of Telegram's HTML widgets
# (https://github.com/TelegramMessenger/twidget, c42367b5, 2026-11-12: the
# commit Telegram Desktop pinned with widget-sandbox v0.6.5), behind
# twlshim.cpp, as a WebAssembly reactor module. That is TwidgetCore, its
# fork of litehtml (with gumbo, litehtml's HTML parser), and the gesture
# policy and JSON helper of widget-sandbox
# (https://github.com/TelegramMessenger/widget-sandbox, v0.6.5).
#
# Needs zstd, which compresses the module, Go, which writes the profile's UA
# style sheet out of widget-sandbox for the renderer (uacss.go) and runs the
# tests, clang and clang++ with a wasm32 backend, wasm-ld, and the WASI
# sysroot with libc++ plus the wasm32 compiler-rt builtins from
# https://github.com/WebAssembly/wasi-sdk (see ../../vp9/build/build.sh),
# and both sources:
#
#   WASI_SYSROOT=/path/to/wasi-sysroot RESOURCE_DIR=/path/to/resource-dir \
#     TWIDGET=/path/to/twidget WIDGET_SANDBOX=/path/to/widget-sandbox ./build.sh
#
# The module embedded was built with wasi-sdk 34 (CLANG its bin/clang,
# WASI_SYSROOT its share/wasi-sysroot, RESOURCE_DIR its lib/clang/23), on
# Windows in Git's sh.
#
# TESTS=1 builds twidget's own tests as WASI commands instead, and runs them
# under wazero (runwasi.go): core_tests, and the paint policy's against
# widget-sandbox's shared fixture.
#
# A release of twidget is a new commit: build from it, and change the commit
# here, in ../litehtml.go and in docs/THIRD_PARTY_LICENSES.md.
#
# twidget reports one failure by a C++ exception, litehtml's when it
# prescans a document's bytes for a <meta> charset, and wazero runs
# exceptions only translated and many times slower (docs/HTML_WIDGETS.md).
# twidget.patch makes the prescan return its abort, and the renderer's
# fallback say UTF-8 as certain; the build is -fno-exceptions, where
# anything else that would throw aborts, a trap that ends the instance. The
# patch goes into a copy of the sources: the checkout is left as it is.
#
# No threads: litehtml's caches take a std::mutex, which wasi-libc's
# pthreads keep without a second thread, and nothing starts one.
#
# The stack is 2 MB, below the data, so that running over it is a trap and
# not a write into the heap. twidget lays documents out to 128 levels and
# widget-sandbox's validator stops one at 1024.
#
# twidget and litehtml are under the BSD 3-Clause license, gumbo under the
# Apache License 2.0 (../LICENSE.twidget, ../LICENSE.litehtml,
# ../LICENSE.gumbo), so the module is embedded in the binary.
set -eu

: "${CLANG:=clang-22}"
: "${CLANGXX:=${CLANG%clang*}clang++${CLANG#*clang}}"
: "${WASI_SYSROOT:?set WASI_SYSROOT}"
: "${RESOURCE_DIR:?set RESOURCE_DIR}"
: "${TWIDGET:?set TWIDGET to the twidget checkout}"
: "${WIDGET_SANDBOX:?set WIDGET_SANDBOX to the widget-sandbox checkout}"
: "${TESTS:=0}"

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../.." && pwd)
jobs=$( (nproc || sysctl -n hw.ncpu) 2>/dev/null || echo 4)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The sources are compiled from a copy with their lines' ends made plain:
# a checkout on Windows may have them as CR LF, which the patch does not
# apply to. The patch goes into the copy.
src="$tmp/src"
mkdir -p "$src" "$tmp/gen" "$tmp/obj"
copy() {
  (cd "$1" && find $3 -type f \( -name '*.c' -o -name '*.cpp' -o -name '*.h' \)) | while read -r f; do
    mkdir -p "$src/$2/$(dirname "$f")"
    tr -d '\r' <"$1/$f" >"$src/$2/$f"
  done
}
copy "$TWIDGET" twidget "litehtml core tests apple"
copy "$WIDGET_SANDBOX" widget-sandbox "packages/desktop/sandbox/include packages/desktop/sandbox/src/gesture_policy.cpp"
tr -d '\r' <"$here/twlshim.cpp" >"$src/twlshim.cpp"
tr -d '\r' <"$here/twidget.patch" | (cd "$src/twidget" && patch -s -p1)
tw="$src/twidget"
ws="$src/widget-sandbox"

(cd "$repo" && GOWORK=off go run ./pkg/litehtml/build/uacss.go "$WIDGET_SANDBOX/packages/core/profile.json") >"$tmp/gen/tw_ua_stylesheet.h"

target="--target=wasm32-wasip1 --sysroot=$WASI_SYSROOT -resource-dir $RESOURCE_DIR"
# Paths are left out of the module, so that it is the same wherever it is built.
common="$target -O2 -DNDEBUG -ffunction-sections -fdata-sections -ffile-prefix-map=$tmp=build"
includes="-I$tw/litehtml/include -I$tw/litehtml/include/litehtml -I$tw/litehtml/gumbo-include   -I$tw/litehtml/src -I$tw/core/src -I$tw/core/include -I$ws/packages/desktop/sandbox/include -I$tmp/gen"
cxx="-std=c++20 -fno-exceptions -DTW_LITEHTML_TWIDGET"

# Every source, as "kind object source", in an order of its own: the
# linker places what it is given in that order.
{
  for f in "$tw"/litehtml/src/gumbo/*.c; do echo "c gumbo_$(basename "$f" .c) $f"; done
  for f in "$tw"/litehtml/src/*.cpp; do echo "lh litehtml_$(basename "$f" .cpp) $f"; done
  for f in "$tw"/core/src/*.cpp; do echo "core core_$(basename "$f" .cpp) $f"; done
  echo "core core_gesture_policy $ws/packages/desktop/sandbox/src/gesture_policy.cpp"
} | LC_ALL=C sort -k2 >"$tmp/sources"

# litehtml and gumbo are compiled as they come, without their warnings, as
# twidget's CMakeLists.txt has them.
compile() {
  case "$1" in
    c) "$CLANG" $common $includes -w -c "$3" -o "$tmp/obj/$2.o" ;;
    lh) "$CLANGXX" $common $includes $cxx -w -c "$3" -o "$tmp/obj/$2.o" ;;
    core) "$CLANGXX" $common $includes $cxx -Wall -Wextra -Wno-unused-parameter -Wno-missing-field-initializers -c "$3" -o "$tmp/obj/$2.o" ;;
  esac
}
n=0
while read -r kind obj file; do
  { compile "$kind" "$obj" "$file" || touch "$tmp/failed"; } &
  n=$((n + 1))
  if [ $((n % jobs)) -eq 0 ]; then wait; fi
done <"$tmp/sources"
wait
if [ -e "$tmp/failed" ]; then
  echo "build.sh: a source did not compile" >&2
  exit 1
fi
objects=$(cut -d' ' -f2 "$tmp/sources" | sed "s|.*|$tmp/obj/&.o|")

if [ "$TESTS" = 1 ]; then
  # twidget's tests, each a WASI command; the paint policy's reads its
  # fixture from widget-sandbox's fixtures, which runwasi mounts as the
  # root (-dir).
  fail=0
  for t in core_tests paint_policy_tests local_paint_key_tests alpha_bounds_tests paint_exclusion_cache_tests paint_exclusion_rules_tests; do
    "$CLANGXX" $common $includes $cxx -w -Wl,--gc-sections -Wl,-z,stack-size=8388608 -Wl,--stack-first \
      -DTW_PAINT_POLICY_FIXTURE='"paint-policy.json"' \
      "$tw/tests/$t.cpp" $objects -o "$tmp/$t.wasm" || {
      echo "== $t did not compile"
      fail=1
      continue
    }
    echo "== $t"
    (cd "$repo" && GOWORK=off go run ./pkg/litehtml/build/runwasi.go \
      -dir "$WIDGET_SANDBOX/packages/core/tests/fixtures" "$tmp/$t.wasm") >"$tmp/$t.out" 2>&1 || {
      fail=1
      tail -5 "$tmp/$t.out"
    }
    # The suite's own count, the line before runwasi's, and the checks it
    # names PASS and FAIL.
    printf '%s passed, %s failed; %s\n' "$(grep -c '^PASS' "$tmp/$t.out" || true)" "$(grep -c '^FAIL' "$tmp/$t.out" || true)" \
      "$(tail -2 "$tmp/$t.out" | tr '\n' ' ')"
    grep '^FAIL' "$tmp/$t.out" || true
  done
  exit $fail
fi

"$CLANGXX" $common $includes $cxx -mexec-model=reactor -Wl,--strip-all -Wl,--gc-sections \
  -Wl,-z,stack-size=2097152 -Wl,--stack-first \
  "$src/twlshim.cpp" $objects -o "$here/litehtml.wasm"
# Embedded zstd-compressed at its highest level, from the file, so that
# the frame tells its size (pkg/unpack checks it); zstd writes no name or
# time, and the same build gives the same bytes.
zstd --ultra -22 -q -f "$here/litehtml.wasm" -o "$here/../litehtml.wasm.zst"
chmod 644 "$here/../litehtml.wasm.zst"
rm "$here/litehtml.wasm"
echo "built $(cd "$here/.." && pwd)/litehtml.wasm.zst"
