#!/usr/bin/env bash
# Reproducible GPL-2.0-or-later static ELF64 AArch64 build of opt/clova-wifi/bin/xtables-legacy-multi
# from official pinned iptables 1.8.11 release tarball.
set -euo pipefail

VER="1.8.11"
WANT_SHA="d87303d55ef8c92bcad4dd3f978b26d272013642b029425775f5bad1009fe7b2"
REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TARBALL="${1:-$REPO_ROOT/../clova-v151-public-corresponding-source/sources/iptables/iptables-${VER}.tar.xz}"
OUT_BIN="${2:-$REPO_ROOT/bin/xtables-legacy-multi}"
if [ -n "${SDK_BIN:-}" ]; then export PATH="${SDK_BIN}:${PATH}"; fi

echo "${WANT_SHA}  ${TARBALL}" | sha256sum -c -

WORK=$(mktemp -d /tmp/clova-iptables-build.XXXXXX)
trap 'rm -rf "$WORK"' EXIT
tar -xf "$TARBALL" -C "$WORK"
SRC="$WORK/iptables-${VER}"
cd "$SRC"

./configure \
  --host=aarch64-buildroot-linux-gnu \
  --enable-static \
  --disable-shared \
  --disable-nftables \
  --disable-connlabel \
  --disable-bpf-compiler \
  --disable-nfsynproxy \
  CFLAGS="-Os -mcpu=cortex-a53 -ffile-prefix-map=${SRC}=/src/iptables-${VER} -fdebug-prefix-map=${SRC}=/src/iptables-${VER}" \
  LDFLAGS="-static"

make -j"$(nproc)" AM_LDFLAGS="-all-static"
aarch64-buildroot-linux-gnu-strip --strip-all iptables/xtables-legacy-multi
mkdir -p "$(dirname "$OUT_BIN")"
cp -f iptables/xtables-legacy-multi "$OUT_BIN"
chmod 0755 "$OUT_BIN"

aarch64-buildroot-linux-gnu-readelf -h "$OUT_BIN" | grep -E "Class:|Data:|Type:|Machine:"
if aarch64-buildroot-linux-gnu-readelf -d "$OUT_BIN" 2>&1 | grep -q "NEEDED"; then
  echo "ERROR: xtables-legacy-multi is not statically linked!" >&2
  exit 1
fi
python3 -c 'import sys; b=open(sys.argv[1],"rb").read(); assert b"/home/" not in b and b"comment" in b and b"ip6tables" in b' "$OUT_BIN"
sha256sum "$OUT_BIN"
ls -lh "$OUT_BIN"
