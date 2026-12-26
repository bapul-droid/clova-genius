#!/usr/bin/env bash
# Reproducible static AArch64 builder for iw-6.9 (ISC) + libnl-3.11.0 (LGPL-2.1).
#
# Usage:
#   ./scripts/build-iw.sh [path/to/iw-6.9.tar.xz] [path/to/libnl-3.11.0.tar.gz] [output_dir]
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CS_ROOT="$REPO_ROOT/../clova-v151-public-corresponding-source/sources"
IW_TAR="${1:-$CS_ROOT/thirdparty/iw-6.9.tar.xz}"
LIBNL_TAR="${2:-$CS_ROOT/alpine-3.21/libnl-3.11.0.tar.gz}"
OUT_DIR="${3:-/tmp/clova-iw-out}"
WORK_DIR="${WORK_DIR:-/tmp/clova-iw-work}"
CC_TARGET="${CC_TARGET:-aarch64-buildroot-linux-gnu-gcc}"
AR_TARGET="${AR_TARGET:-aarch64-buildroot-linux-gnu-ar}"
RANLIB_TARGET="${RANLIB_TARGET:-aarch64-buildroot-linux-gnu-ranlib}"
STRIP_TARGET="${STRIP_TARGET:-aarch64-buildroot-linux-gnu-strip}"

[ -f "$IW_TAR" ] || { echo "ERROR: iw tarball not found: $IW_TAR" >&2; exit 1; }
[ -f "$LIBNL_TAR" ] || { echo "ERROR: libnl tarball not found: $LIBNL_TAR" >&2; exit 1; }

rm -rf "$WORK_DIR" && mkdir -p "$WORK_DIR/src" "$WORK_DIR/prefix" "$OUT_DIR"
tar -xzf "$LIBNL_TAR" -C "$WORK_DIR/src"
tar -xf "$IW_TAR" -C "$WORK_DIR/src"
LIBNL_DIR="$(find "$WORK_DIR/src" -mindepth 1 -maxdepth 1 -type d -name 'libnl-*' | head -n1)"
IW_DIR="$(find "$WORK_DIR/src" -mindepth 1 -maxdepth 1 -type d -name 'iw-*' | head -n1)"

REMAP="-ffile-prefix-map=$WORK_DIR=/build -ffile-prefix-map=$REPO_ROOT=/src -fdebug-prefix-map=$WORK_DIR=/build -fdebug-prefix-map=$REPO_ROOT=/src"

echo "[1/3] Cross-compiling static AArch64 libnl-3.11.0 ..."
mkdir -p "$WORK_DIR/build-libnl"
(
  cd "$WORK_DIR/build-libnl"
  CC="$CC_TARGET" AR="$AR_TARGET" RANLIB="$RANLIB_TARGET" CFLAGS="-O2 $REMAP" \
    "$LIBNL_DIR/configure" \
      --host=aarch64-linux-gnu \
      --prefix="$WORK_DIR/prefix" \
      --disable-shared --enable-static --disable-cli --disable-pthreads >/dev/null
  make -j"$(nproc)" >/dev/null
  make install >/dev/null
)

echo "[2/3] Cross-compiling static AArch64 iw-6.9 ..."
(
  cd "$IW_DIR"
  PKG_CONFIG_PATH="$WORK_DIR/prefix/lib/pkgconfig" \
  PKG_CONFIG="pkg-config --static" \
    make -j"$(nproc)" \
      CC="$CC_TARGET" \
      NO_PKG_CONFIG=1 \
      CFLAGS="-O2 -Wall -Wundef -Wstrict-prototypes -Wno-trigraphs -fno-strict-aliasing -fno-common $REMAP -I$WORK_DIR/prefix/include/libnl3 -DCONFIG_LIBNL30" \
      LIBS="-static -L$WORK_DIR/prefix/lib -lnl-genl-3 -lnl-3 -lm" \
      V=0
)

cp "$IW_DIR/iw" "$OUT_DIR/iw"
"$STRIP_TARGET" --strip-all "$OUT_DIR/iw"

echo "[3/3] Verifying static AArch64 iw binary ..."
readelf -h "$OUT_DIR/iw" | grep -q 'AArch64' || { echo "ERROR: iw not AArch64"; exit 1; }
if readelf -d "$OUT_DIR/iw" 2>/dev/null | grep -q 'NEEDED'; then
  echo "ERROR: iw is not static!"; exit 1
fi
if strings "$OUT_DIR/iw" | grep -q '/home/'; then
  echo "ERROR: iw leaked /home/ host path!"; exit 1
fi
strings "$OUT_DIR/iw" | grep -E '6\.9|set type|iw version' | head -n 10
ls -lh "$OUT_DIR/iw"
sha256sum "$OUT_DIR/iw"
echo "PASS: static AArch64 iw-6.9 rebuilt cleanly."
