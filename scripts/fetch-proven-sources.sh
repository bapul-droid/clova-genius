#!/usr/bin/env bash
# Fetch & cryptographically verify ALL PROVEN upstream corresponding source archives
# for Clova Genius v1.5.1 Public Edition (GPL/LGPL/ISC/BSD components).
set -euo pipefail

OUT_DIR="${1:-./corresponding-source-bundle/sources}"
mkdir -p "$OUT_DIR"

fetch_check() {
  local name="$1" url="$2" want="$3"
  local dst="$OUT_DIR/$name"
  if [ ! -f "$dst" ]; then
    echo "Fetching $name ..."
    curl -fL --retry 3 "$url" -o "$dst"
  fi
  echo "${want}  ${dst}" | sha256sum -c -
}

echo "=== Verifying Proven Upstream Sources ==="
fetch_check "ffmpeg-7.1.2.tar.xz" \
  "https://ffmpeg.org/releases/ffmpeg-7.1.2.tar.xz" \
  "089bc60fb59d6aecc5d994ff530fd0dcb3ee39aa55867849a2bbc4e555f9c304"

fetch_check "libwdi-1.5.1.tar.gz" \
  "https://github.com/pbatard/libwdi/archive/refs/tags/v1.5.1.tar.gz" \
  "a695e93db0977dfdc5c6a99a4ea91b22f9027547d0177b2a0f3075078643c929"

fetch_check "linux-6.12.32.tar.xz" \
  "https://cdn.kernel.org/pub/linux/kernel/v6.x/linux-6.12.32.tar.xz" \
  "a9b020726c3a44a6266b460f50011068757d76f2a99923d13dc0d076c43e92ab"

fetch_check "armbian-build-v25.5.1.tar.gz" \
  "https://github.com/armbian/build/archive/refs/tags/v25.5.1.tar.gz" \
  "7f64b8dc90d16d3e72eb08a196dc95e0a817c980db956c60e10f863b81bb0880"

fetch_check "iptables-1.8.11.tar.xz" \
  "https://www.netfilter.org/pub/iptables/iptables-1.8.11.tar.xz" \
  "d87303d55ef8c92bcad4dd3f978b26d272013642b029425775f5bad1009fe7b2"

fetch_check "opus-1.5.2.tar.gz" \
  "https://downloads.xiph.org/releases/opus/opus-1.5.2.tar.gz" \
  "65c1d2f78b9f2fb20082c38cbe47c951ad5839345876e46941612ee87f9a7ce1"

fetch_check "iw-6.9.tar.xz" \
  "https://www.kernel.org/pub/software/network/iw/iw-6.9.tar.xz" \
  "3f2db22ad41c675242b98ae3942dbf3112548c60a42ff739210f2de4e98e4894"

echo "PASS: Core upstream tarballs verified. See firmware-src/PROVEN-ALPINE-3.21-LOCK.json and PROVEN-DEBIAN-BOOKWORM-ARM64-LOCK.json for Alpine/Debian source locks."
