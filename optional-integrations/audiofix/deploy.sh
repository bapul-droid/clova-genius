#!/usr/bin/env bash
# Deploy / inspect / roll back clova-audiofix on a Clova ON+ over SSH (LAN).
# Usage: ./deploy.sh <clova-ip> install|status|log|rollback   [KEY=~/.ssh/id_ed25519]
set -euo pipefail
IP="${1:?clova ip}"; CMD="${2:-status}"
KEY="${KEY:-$HOME/.ssh/id_ed25519}"
HERE="$(cd "$(dirname "$0")" && pwd)"
SSH=(ssh -i "$KEY" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=25 -o ConnectionAttempts=3 -o ServerAliveInterval=10
     -o StrictHostKeyChecking=accept-new "root@$IP")

case "$CMD" in
install)
  tr -d '\r' < "$HERE/aplay" | "${SSH[@]}" 'cat > /tmp/aplay.audiofix'
  if [ -f "$HERE/pcmfill/pcmfill-arm64" ]; then
    "${SSH[@]}" 'cat > /tmp/pcmfill.new' < "$HERE/pcmfill/pcmfill-arm64"
  fi
  "${SSH[@]}" 'sh -s' <<'REMOTE'
set -e
W=/usr/bin/aplay
head -c 200 /tmp/aplay.audiofix | grep -q "clova-audiofix" || { echo "upload corrupt"; exit 1; }
if ! touch /usr/bin/.rwtest 2>/dev/null; then mount -o remount,rw / ; fi
rm -f /usr/bin/.rwtest
if ! grep -q clova-audiofix "$W"; then
  cp -p "$W" /usr/bin/aplay.orig-wrapper
  echo "backup: /usr/bin/aplay.orig-wrapper"
fi
cp /tmp/aplay.audiofix /usr/bin/aplay.new
chmod 755 /usr/bin/aplay.new
sh -n /usr/bin/aplay.new
mv /usr/bin/aplay.new "$W"
if [ -s /tmp/pcmfill.new ]; then
  chmod 755 /tmp/pcmfill.new
  /tmp/pcmfill.new true || { echo "pcmfill does not run on this device"; exit 1; }
  mv /tmp/pcmfill.new /usr/bin/pcmfill
  echo "pcmfill installed"
fi
rm -f /etc/xiaozhi/audiofix.off
sync
echo "installed: $(grep -m1 clova-audiofix $W)"
echo "takes effect on the next sound (no restart needed)"
REMOTE
  ;;
status)
  "${SSH[@]}" 'grep -m1 clova-audiofix /usr/bin/aplay || echo "audiofix NOT installed";
    [ -f /etc/xiaozhi/audiofix.off ] && echo "disabled (audiofix.off)";
    cat /etc/xiaozhi/audiofix.conf 2>/dev/null; ls -la /usr/bin/aplay*;
    echo "underruns logged: $(grep -c underrun /tmp/aplay-audiofix.log 2>/dev/null || echo 0)";
    grep pcmfill: /tmp/aplay-audiofix.log 2>/dev/null | tail -3' ;;
log)
  "${SSH[@]}" 'tail -n 40 /tmp/aplay-audiofix.log 2>/dev/null || echo "no log yet"' ;;
rollback)
  "${SSH[@]}" 'set -e; [ -f /usr/bin/aplay.orig-wrapper ] || { echo "no backup"; exit 1; };
    touch /usr/bin/.rwtest 2>/dev/null || mount -o remount,rw /; rm -f /usr/bin/.rwtest;
    cp -p /usr/bin/aplay.orig-wrapper /usr/bin/aplay; rm -f /usr/bin/pcmfill; sync; echo "rolled back to original wrapper"' ;;
*) echo "unknown command: $CMD"; exit 2 ;;
esac
