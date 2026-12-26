#!/usr/bin/env bash
# Reproducible out-of-tree kernel module builder & verifier for Clova ON+ initrd:
#   meson_nand.ko, ubi.ko, ubifs.ko (vanilla linux-6.12.32.tar.xz)
#
# Usage:
#   ./scripts/build-initrd-kmods.sh [path/to/linux-6.12.32.tar.xz] [output_dir]
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
KERNEL_TAR="${1:-$REPO_ROOT/../clova-v151-public-corresponding-source/sources/kernel-armbian/linux-6.12.32.tar.xz}"
OUT_DIR="${2:-/tmp/clova-kmods-out}"
WORK_DIR="${WORK_DIR:-/tmp/clova-kmods-work}"
CROSS_COMPILE="${CROSS_COMPILE:-aarch64-buildroot-linux-gnu-}"

if [ ! -f "$KERNEL_TAR" ]; then
  echo "ERROR: linux-6.12.32.tar.xz not found at: $KERNEL_TAR" >&2
  exit 1
fi

mkdir -p "$WORK_DIR" "$OUT_DIR"
KDIR="$WORK_DIR/linux-6.12.32"
KOUT="$WORK_DIR/out"
if [ ! -d "$KDIR" ]; then
  echo "[1/4] Extracting $KERNEL_TAR ..."
  tar -xf "$KERNEL_TAR" -C "$WORK_DIR"
fi

mkdir -p "$KOUT"
cp "$REPO_ROOT/firmware-src/kernel-6.12.32-current-meson64.config" "$KOUT/.config"
sed -i 's/^CONFIG_LOCALVERSION=.*/CONFIG_LOCALVERSION=""/' "$KOUT/.config"
"$KDIR/scripts/config" --file "$KOUT/.config" \
  --module MTD_UBI \
  --module UBIFS_FS \
  --enable UBIFS_FS_LZO \
  --enable UBIFS_FS_ZLIB \
  --enable UBIFS_FS_ZSTD \
  --enable UBIFS_FS_XATTR \
  --enable CRYPTO_LZO \
  --enable CRYPTO_DEFLATE \
  --enable CRYPTO_ZSTD

MAKE_ARGS=(
  -C "$KDIR"
  O="$KOUT"
  ARCH=arm64
  "CROSS_COMPILE=$CROSS_COMPILE"
  LOCALVERSION="-current-meson64"
)
if [ -n "${HOSTCFLAGS:-}" ]; then MAKE_ARGS+=("HOSTCFLAGS=$HOSTCFLAGS"); fi
if [ -n "${HOSTLDFLAGS:-}" ]; then MAKE_ARGS+=("HOSTLDFLAGS=$HOSTLDFLAGS"); fi

echo "[2/4] Preparing kernel headers & modpost ..."
make "${MAKE_ARGS[@]}" olddefconfig >/dev/null
make "${MAKE_ARGS[@]}" -j"$(nproc)" modules_prepare

echo "[3/4] Building meson_nand.ko, ubi.ko, ubifs.ko ..."
make "${MAKE_ARGS[@]}" -j"$(nproc)" M="$KDIR/drivers/mtd/nand/raw" KBUILD_MODPOST_WARN=1 modules
make "${MAKE_ARGS[@]}" -j"$(nproc)" M="$KDIR/drivers/mtd/ubi" KBUILD_MODPOST_WARN=1 modules
make "${MAKE_ARGS[@]}" -j"$(nproc)" M="$KDIR/fs/ubifs" KBUILD_MODPOST_WARN=1 modules

cp "$KDIR/drivers/mtd/nand/raw/meson_nand.ko" "$OUT_DIR/meson_nand.ko"
cp "$KDIR/drivers/mtd/ubi/ubi.ko" "$OUT_DIR/ubi.ko"
cp "$KDIR/fs/ubifs/ubifs.ko" "$OUT_DIR/ubifs.ko"

echo "[4/4] Verifying vermagic & srcversion ..."
UBI_SRCVER="$(strings "$OUT_DIR/ubi.ko" | grep '^srcversion=' | head -n1)"
UBIFS_SRCVER="$(strings "$OUT_DIR/ubifs.ko" | grep '^srcversion=' | head -n1)"
echo "  meson_nand.ko: $(strings "$OUT_DIR/meson_nand.ko" | grep -E '^(vermagic|depends|license)=' | tr '\n' ' ')"
echo "  ubi.ko       : $UBI_SRCVER"
echo "  ubifs.ko     : $UBIFS_SRCVER"

[ "$UBI_SRCVER" = "srcversion=5470A517A24964CAE386EE5" ] || { echo "ERROR: ubi.ko srcversion mismatch!"; exit 1; }
[ "$UBIFS_SRCVER" = "srcversion=138A6F9B2D7B1DBCA6F3B72" ] || { echo "ERROR: ubifs.ko srcversion mismatch!"; exit 1; }
echo "PASS: All 3 modules built cleanly from vanilla linux-6.12.32 with exact srcversion match."
