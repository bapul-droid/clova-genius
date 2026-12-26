#!/usr/bin/env bash
# Reproducible LGPL-2.1-or-later build of firmware/hybrid-stage7/clova-media-dec
# from official pinned FFmpeg 7.1.2 release source tarball.
# Produces:
#   1. Stripped static ELF64 AArch64 binary: clova-media-dec (zero host paths, zero GPL/nonfree)
#   2. LGPL-2.1 §6 relink kit (relinkable object files + static libraries + config.mak/config.h)
set -euo pipefail

FFMPEG_VER="7.1.2"
FFMPEG_SHA256="089bc60fb59d6aecc5d994ff530fd0dcb3ee39aa55867849a2bbc4e555f9c304"

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TARBALL="${1:-$REPO_ROOT/../clova-v151-public-corresponding-source/sources/ffmpeg-${FFMPEG_VER}.tar.xz}"
OUT_BIN="${2:-$REPO_ROOT/installer/firmware/hybrid-stage7/clova-media-dec}"
RELINK_OUT="${3:-$REPO_ROOT/../clova-v151-public-corresponding-source/relink/clova-media-dec-ffmpeg-${FFMPEG_VER}-lgpl-relink-kit.tar.xz}"
if [ -n "${SDK_BIN:-}" ]; then export PATH="${SDK_BIN}:${PATH}"; fi
CROSS_PREFIX="${CROSS_PREFIX:-aarch64-buildroot-linux-gnu-}"

if [ ! -f "$TARBALL" ]; then
  echo "ERROR: FFmpeg tarball missing: $TARBALL" >&2
  exit 1
fi
GOT_SHA=$(sha256sum "$TARBALL" | awk '{print $1}')
if [ "$GOT_SHA" != "$FFMPEG_SHA256" ]; then
  echo "ERROR: SHA-256 mismatch for $TARBALL: got=$GOT_SHA want=$FFMPEG_SHA256" >&2
  exit 1
fi

WORK=$(mktemp -d /tmp/clova-ffmpeg-build.XXXXXX)
trap 'rm -rf "$WORK"' EXIT

echo "=== Extracting pinned ffmpeg-${FFMPEG_VER}.tar.xz ==="
tar -xf "$TARBALL" -C "$WORK"
SRC="$WORK/ffmpeg-${FFMPEG_VER}"
cd "$SRC"

echo "=== Configuring FFmpeg ${FFMPEG_VER} (strict LGPL-2.1-or-later, 0 GPL/nonfree) ==="
./configure \
  --arch=aarch64 \
  --cpu=cortex-a53 \
  --target-os=linux \
  --enable-cross-compile \
  --cross-prefix="${CROSS_PREFIX}" \
  --pkg-config=false \
  --disable-gpl \
  --disable-nonfree \
  --enable-small \
  --enable-static \
  --disable-shared \
  --disable-doc \
  --disable-debug \
  --disable-ffplay \
  --disable-ffprobe \
  --disable-everything \
  --disable-autodetect \
  --disable-avdevice \
  --disable-swscale \
  --enable-avcodec \
  --enable-avformat \
  --enable-avutil \
  --enable-swresample \
  --enable-avfilter \
  --enable-ffmpeg \
  --enable-neon \
  --enable-asm \
  --enable-decoder=mp3,mp3float,aac,aac_latm,flac,vorbis,opus,pcm_s16le,pcm_s16be,pcm_s24le,pcm_f32le,pcm_u8 \
  --enable-parser=mpegaudio,aac,aac_latm,flac,vorbis,opus \
  --enable-demuxer=mp3,aac,mov,ogg,flac,wav,matroska,mpegts \
  --enable-muxer=pcm_s16le \
  --enable-encoder=pcm_s16le \
  --enable-filter=aresample,aformat,anull \
  --enable-protocol=pipe,file \
  --disable-network \
  --extra-cflags="-Os -mcpu=cortex-a53 -ffunction-sections -fdata-sections -ffile-prefix-map=${SRC}=/src/ffmpeg-${FFMPEG_VER} -fdebug-prefix-map=${SRC}=/src/ffmpeg-${FFMPEG_VER}" \
  --extra-ldflags="-static -Wl,--gc-sections"

echo "=== Building FFmpeg ${FFMPEG_VER} (-j$(nproc)) ==="
make -j"$(nproc)" ffmpeg

mkdir -p "$(dirname "$OUT_BIN")" "$(dirname "$RELINK_OUT")"
cp -f ffmpeg_g "$WORK/ffmpeg_stripped"
"${CROSS_PREFIX}strip" --strip-all "$WORK/ffmpeg_stripped"
cp -f "$WORK/ffmpeg_stripped" "$OUT_BIN"
chmod 0755 "$OUT_BIN"

echo "=== Packaging LGPL-2.1 §6 relink kit ==="
RELINK_STAGE="$WORK/relink-kit"
mkdir -p "$RELINK_STAGE/fftools" "$RELINK_STAGE/libs"
cp -f config.h config.mak ffbuild/config.mak "$RELINK_STAGE/" 2>/dev/null || cp -f config.h ffbuild/config.mak "$RELINK_STAGE/"
cp -f fftools/*.o "$RELINK_STAGE/fftools/"
cp -f libavcodec/libavcodec.a libavformat/libavformat.a libavutil/libavutil.a libswresample/libswresample.a libavfilter/libavfilter.a "$RELINK_STAGE/libs/"
cat > "$RELINK_STAGE/RELINK.sh" <<'EOF'
#!/usr/bin/env bash
# LGPL-2.1 §6 relink helper: relink clova-media-dec with user-modified FFmpeg static libraries.
# Place modified libav*.a in ./libs/ and run: CROSS_PREFIX=aarch64-linux-gnu- ./RELINK.sh
set -euo pipefail
CROSS_PREFIX="${CROSS_PREFIX:-aarch64-buildroot-linux-gnu-}"
"${CROSS_PREFIX}gcc" -static -Wl,--gc-sections \
  fftools/*.o \
  libs/libavfilter.a libs/libavformat.a libs/libavcodec.a libs/libswresample.a libs/libavutil.a \
  -lm -lpthread -o clova-media-dec-relinked
"${CROSS_PREFIX}strip" --strip-all clova-media-dec-relinked
echo "Relinked: $(ls -lh clova-media-dec-relinked)"
EOF
chmod +x "$RELINK_STAGE/RELINK.sh"
tar -C "$WORK" -cJf "$RELINK_OUT" relink-kit

echo "=== Verifying built clova-media-dec ==="
"${CROSS_PREFIX}readelf" -h "$OUT_BIN" | grep -E "Class:|Data:|Type:|Machine:"
if "${CROSS_PREFIX}readelf" -d "$OUT_BIN" 2>&1 | grep -q "NEEDED"; then
  echo "ERROR: clova-media-dec has dynamic NEEDED dependencies!" >&2
  exit 1
fi
if python3 -c 'import sys; d=open(sys.argv[1],"rb").read(); sys.exit(0 if b"/home/" in d else 1)' "$OUT_BIN"; then
  echo "ERROR: Host path leaked into clova-media-dec!" >&2
  exit 1
fi
if strings "$OUT_BIN" | grep -qE -- "--enable-gpl|--enable-nonfree"; then
  echo "ERROR: GPL/nonfree flag found in clova-media-dec!" >&2
  exit 1
fi
echo "OK: $(ls -lh "$OUT_BIN")"
sha256sum "$OUT_BIN" "$RELINK_OUT"
