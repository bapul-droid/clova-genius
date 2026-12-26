#!/usr/bin/env bash
# Reproducible builder & host roundtrip verifier for first-party MIT pcm2opus & opus2pcm
# statically linked against official pinned Xiph opus-1.5.2 (BSD-3-Clause).
#
# Usage:
#   ./scripts/build-opus-tools.sh [path/to/opus-1.5.2.tar.gz] [output_dir]
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OPUS_TAR="${1:-$REPO_ROOT/../clova-v151-public-corresponding-source/sources/thirdparty/opus-1.5.2.tar.gz}"
OUT_DIR="${2:-/tmp/clova-opus-out}"
WORK_DIR="${WORK_DIR:-/tmp/clova-opus-work}"
CC_TARGET="${CC_TARGET:-aarch64-buildroot-linux-gnu-gcc}"
STRIP_TARGET="${STRIP_TARGET:-aarch64-buildroot-linux-gnu-strip}"

[ -f "$OPUS_TAR" ] || { echo "ERROR: opus tarball not found: $OPUS_TAR" >&2; exit 1; }

rm -rf "$WORK_DIR" && mkdir -p "$WORK_DIR/src" "$WORK_DIR/host-prefix" "$WORK_DIR/target-prefix" "$OUT_DIR"
tar -xzf "$OPUS_TAR" -C "$WORK_DIR/src"
SRC_DIR="$(find "$WORK_DIR/src" -mindepth 1 -maxdepth 1 -type d | head -n1)"

echo "[1/4] Building host libopus.a & running host roundtrip self-test ..."
mkdir -p "$WORK_DIR/build-host"
(
  cd "$WORK_DIR/build-host"
  "$SRC_DIR/configure" --prefix="$WORK_DIR/host-prefix" --disable-shared --enable-static --disable-doc --disable-extra-programs >/dev/null
  make -j"$(nproc)" >/dev/null
  make install >/dev/null
)
gcc -O2 -Wall -Wextra -I"$WORK_DIR/host-prefix/include" "$REPO_ROOT/opus-tools-src/pcm2opus.c" "$WORK_DIR/host-prefix/lib/libopus.a" -lm -o "$WORK_DIR/pcm2opus.host"
gcc -O2 -Wall -Wextra -I"$WORK_DIR/host-prefix/include" "$REPO_ROOT/opus-tools-src/opus2pcm.c" "$WORK_DIR/host-prefix/lib/libopus.a" -lm -o "$WORK_DIR/opus2pcm.host"

python3 - "$WORK_DIR/pcm2opus.host" "$WORK_DIR/opus2pcm.host" <<'PY'
import math, struct, subprocess, sys
pcm_in = bytearray()
frames = 10
samples_per_frame = 960 # 60ms @ 16kHz
for i in range(frames * samples_per_frame):
    v = int(12000 * math.sin(2 * math.pi * 440.0 * i / 16000.0))
    pcm_in += struct.pack('<h', v)

enc = subprocess.run([sys.argv[1]], input=bytes(pcm_in), capture_output=True, check=True)
wire = enc.stdout
# Verify wire framing: exactly 10 length-prefixed packets
pos, pkt_count = 0, 0
while pos < len(wire):
    (plen,) = struct.unpack_from('<H', wire, pos)
    assert 1 <= plen <= 1500, f"bad packet len {plen}"
    pos += 2 + plen
    pkt_count += 1
assert pos == len(wire) and pkt_count == frames, f"wire framing mismatch: pos={pos}/{len(wire)} pkts={pkt_count}"

dec = subprocess.run([sys.argv[2]], input=wire, capture_output=True, check=True)
pcm_out = dec.stdout
# 10 frames * 60ms @ 48kHz stereo S16LE = 10 * 2880 * 4 = 115200 bytes
expected_bytes = frames * 2880 * 4
assert len(pcm_out) == expected_bytes, f"decoded bytes {len(pcm_out)} != {expected_bytes}"
# Verify L == R on every sample and strong non-zero RMS signal
energy = 0.0
for i in range(0, len(pcm_out), 4):
    l, r = struct.unpack_from('<hh', pcm_out, i)
    assert l == r, f"stereo mismatch at byte {i}: {l} != {r}"
    energy += l * l
rms = math.sqrt(energy / (len(pcm_out) // 4))
assert rms > 4000, f"decoded RMS too low: {rms}"
print(f"PASS host roundtrip: {pkt_count} Opus packets ({len(wire)} B) -> {len(pcm_out)} B 48kHz stereo PCM (L==R, RMS={rms:.1f})")
PY

echo "[2/4] Cross-compiling target AArch64 libopus.a ..."
mkdir -p "$WORK_DIR/build-target"
REMAP="-ffile-prefix-map=$WORK_DIR=/build -ffile-prefix-map=$REPO_ROOT=/src -fdebug-prefix-map=$WORK_DIR=/build -fdebug-prefix-map=$REPO_ROOT=/src"
(
  cd "$WORK_DIR/build-target"
  CC="$CC_TARGET" CFLAGS="-O2 $REMAP" \
    "$SRC_DIR/configure" --host=aarch64-linux-gnu --prefix="$WORK_DIR/target-prefix" \
      --disable-shared --enable-static --disable-doc --disable-extra-programs >/dev/null
  make -j"$(nproc)" >/dev/null
  make install >/dev/null
)

echo "[3/4] Cross-compiling static AArch64 pcm2opus & opus2pcm ..."
for bin in pcm2opus opus2pcm; do
  "$CC_TARGET" -O2 -static -Wall -Wextra $REMAP \
    -I"$WORK_DIR/target-prefix/include" \
    "$REPO_ROOT/opus-tools-src/$bin.c" \
    "$WORK_DIR/target-prefix/lib/libopus.a" -lm \
    -o "$OUT_DIR/$bin"
  "$STRIP_TARGET" --strip-all "$OUT_DIR/$bin"
done

echo "[4/4] Verifying target ELF binaries (static AArch64, 0 host paths) ..."
for bin in pcm2opus opus2pcm; do
  readelf -h "$OUT_DIR/$bin" | grep -q 'AArch64' || { echo "ERROR: $bin not AArch64"; exit 1; }
  if readelf -d "$OUT_DIR/$bin" 2>/dev/null | grep -q 'NEEDED'; then
    echo "ERROR: $bin is not static!"; exit 1
  fi
  if strings "$OUT_DIR/$bin" | grep -q '/home/'; then
    echo "ERROR: $bin leaked /home/ host path!"; exit 1
  fi
  ls -lh "$OUT_DIR/$bin"
  sha256sum "$OUT_DIR/$bin"
done
echo "PASS: pcm2opus & opus2pcm rebuilt cleanly."
