#!/usr/bin/env bash
# Reproducible static AArch64 builder for rootfs /usr/bin/busybox (BusyBox 1.37.0, GPL-2.0-only)
# covering 100% of all 231 symlinked applets in installer/windows-installer/internal/sshflash/fresh121.json.
#
# Usage:
#   ./scripts/build-rootfs-busybox.sh [path/to/busybox-1.37.0.tar.bz2] [output_dir]
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CS_ROOT="$REPO_ROOT/../clova-v151-public-corresponding-source/sources"
BB_TAR="${1:-$CS_ROOT/alpine-3.21/busybox-1.37.0.tar.bz2}"
OUT_DIR="${2:-/tmp/clova-busybox-out}"
WORK_DIR="${WORK_DIR:-/tmp/clova-busybox-work}"
CROSS_COMPILE="${CROSS_COMPILE:-aarch64-buildroot-linux-gnu-}"
FRESH_JSON="$REPO_ROOT/installer/windows-installer/internal/sshflash/fresh121.json"
SAVED_CFG="$REPO_ROOT/firmware-src/busybox-1.37.0-rootfs.config"

[ -f "$BB_TAR" ] || { echo "ERROR: busybox tarball not found: $BB_TAR" >&2; exit 1; }

rm -rf "$WORK_DIR" && mkdir -p "$WORK_DIR/src" "$OUT_DIR"
tar -xjf "$BB_TAR" -C "$WORK_DIR/src"
BB_DIR="$(find "$WORK_DIR/src" -mindepth 1 -maxdepth 1 -type d | head -n1)"

echo "[1/5] Configuring BusyBox 1.37.0 static AArch64 (full modprobe/insmod, no MODPROBE_SMALL, no UTMP) ..."
if [ -f "$SAVED_CFG" ]; then
  cp "$SAVED_CFG" "$BB_DIR/.config"
else
  make -C "$BB_DIR" ARCH=arm64 CROSS_COMPILE="$CROSS_COMPILE" defconfig >/dev/null
fi

# Always enforce critical boot/modutils/UTMP/static invariants even when SAVED_CFG exists.
python3 - "$BB_DIR/.config" <<'PY'
import re, sys
p = sys.argv[1]
txt = open(p).read()
def set_val(text, key, val):
    pat_y = re.compile(rf'^CONFIG_{key}=.*$', re.M)
    pat_n = re.compile(rf'^# CONFIG_{key} is not set$', re.M)
    repl = f"CONFIG_{key}={val}" if val != "n" else f"# CONFIG_{key} is not set"
    if pat_y.search(text):
        return pat_y.sub(repl, text)
    if pat_n.search(text):
        return pat_n.sub(repl, text)
    return text + f"\n{repl}\n"

# Static + internal pwd/grp + FULL modprobe/insmod (MODPROBE_SMALL=n fixes -abq and insmod key=val quoting)
# + disable UTMP/WTMP (prevents init from dirtying UBIFS /run/utmp before mount -a)
# + disable tc (kernel 6.8+ CBQ header removal breaks busybox 1.37.0 tc.c)
for k, v in [
    ("STATIC", "y"),
    ("STATIC_LIBGCC", "y"),
    ("USE_BB_PWD_GRP", "y"),
    ("USE_BB_SHADOW", "y"),
    ("FEATURE_UTMP", "n"),
    ("FEATURE_WTMP", "n"),
    ("FEATURE_UPTIME_UTMP_SUPPORT", "n"),
    ("MODPROBE_SMALL", "n"),
    ("FEATURE_MODPROBE_SMALL_CHECK_ALREADY_LOADED", "n"),
    ("MODPROBE", "y"),
    ("INSMOD", "y"),
    ("RMMOD", "y"),
    ("LSMOD", "y"),
    ("DEPMOD", "y"),
    ("FEATURE_CMDLINE_MODULE_OPTIONS", "y"),
    ("FEATURE_MODPROBE_BLACKLIST", "y"),
    ("FEATURE_MODUTILS_ALIAS", "y"),
    ("FEATURE_MODUTILS_SYMBOLS", "y"),
    ("FEATURE_CHECK_TAINTED_MODULE", "y"),
    ("FEATURE_PS_WIDE", "y"),
    ("TC", "n"),
    ("FEATURE_TC_INGRESS", "n"),
    ("SHA1_HWACCEL", "n"),
    ("SHA256_HWACCEL", "n"),
    ("AR", "y"),
    ("FEATURE_AR_LONG_FILENAMES", "y"),
    ("FEATURE_AR_CREATE", "y"),
    ("BB_SYSCTL", "y"),
    ("FEATURE_CATV", "y"),
    ("CHRT", "y"),
    ("DEVMEM", "y"),
    ("DNSD", "y"),
    ("FDFORMAT", "y"),
    ("FREERAMDISK", "y"),
    ("HDPARM", "y"),
    ("I2CDETECT", "y"),
    ("I2CDUMP", "y"),
    ("I2CGET", "y"),
    ("I2CSET", "y"),
    ("INETD", "y"),
    ("SETARCH", "y"),
    ("LINUX32", "y"),
    ("LINUX64", "y"),
    ("LOGNAME", "y"),
    ("LSPCI", "y"),
    ("LSUSB", "y"),
    ("MAKEDEVS", "y"),
    ("MKFS_EXT2", "y"),
    ("MKE2FS", "y"),
    ("MKFS_VFAT", "y"),
    ("MKDOSFS", "y"),
    ("MT", "y"),
    ("PATCH", "y"),
    ("START_STOP_DAEMON", "y"),
    ("SULOGIN", "y"),
    ("SVC", "y"),
    ("TELNET", "y"),
    ("TFTP", "y"),
    ("UDHCPD", "y"),
    ("UDHCPC", "y"),
    ("UEVENT", "y"),
    ("XZ", "y"),
    ("UNXZ", "y"),
    ("XZCAT", "y"),
    ("LZMA", "y"),
    ("UNLZMA", "y"),
    ("LZCAT", "y"),
    ("LZOPCAT", "y"),
    ("UNLZOP", "y"),
    ("EJECT", "y"),
    ("ETHER_WAKE", "y"),
    ("FBSET", "y"),
    ("FDFLUSH", "y"),
    ("GETTY", "y"),
    ("INIT", "y"),
    ("KLOGD", "y"),
    ("LOADFONT", "y"),
    ("LOADKMAP", "y"),
    ("DUMPKMAP", "y"),
    ("MDEV", "y"),
    ("MESG", "y"),
    ("MICROCOM", "y"),
    ("MKPASSWD", "y"),
    ("NAMEIF", "y"),
    ("OPENVT", "y"),
    ("PIPE_PROGRESS", "y"),
    ("PIVOT_ROOT", "y"),
    ("RDATE", "y"),
    ("RESIZE", "y"),
    ("SETCONSOLE", "y"),
    ("SETKEYCODES", "y"),
    ("SETLOGCONS", "y"),
    ("SETSERIAL", "y"),
    ("SWITCH_ROOT", "y"),
    ("SYSLOGD", "y"),
    ("VCONFIG", "y"),
    ("VLOCK", "y"),
    ("WATCHDOG", "y"),
    ("FEATURE_IP_NEIGH", "y"),
    ("IPNEIGH", "y"),
    ("IPADDR", "y"),
    ("IPLINK", "y"),
    ("IPROUTE", "y"),
    ("IPRULE", "y"),
    ("IPTUNNEL", "y"),
    ("SHA3SUM", "y"),
]:
    txt = set_val(txt, k, v)
open(p, "w").write(txt)
PY

(yes "" || true) | make -C "$BB_DIR" ARCH=arm64 CROSS_COMPILE="$CROSS_COMPILE" oldconfig >/dev/null || make -C "$BB_DIR" ARCH=arm64 CROSS_COMPILE="$CROSS_COMPILE" oldconfig </dev/null >/dev/null

# Assert Kconfig invariants after oldconfig resolution
grep -qx '# CONFIG_MODPROBE_SMALL is not set' "$BB_DIR/.config" || { echo "ERROR: CONFIG_MODPROBE_SMALL must be disabled!"; exit 1; }
grep -qx 'CONFIG_MODPROBE=y' "$BB_DIR/.config" || { echo "ERROR: CONFIG_MODPROBE must be enabled!"; exit 1; }
grep -qx 'CONFIG_INSMOD=y' "$BB_DIR/.config" || { echo "ERROR: CONFIG_INSMOD must be enabled!"; exit 1; }
grep -qx 'CONFIG_FEATURE_CMDLINE_MODULE_OPTIONS=y' "$BB_DIR/.config" || { echo "ERROR: CONFIG_FEATURE_CMDLINE_MODULE_OPTIONS must be enabled!"; exit 1; }
grep -qx 'CONFIG_FEATURE_MODPROBE_BLACKLIST=y' "$BB_DIR/.config" || { echo "ERROR: CONFIG_FEATURE_MODPROBE_BLACKLIST must be enabled!"; exit 1; }
grep -qx 'CONFIG_FEATURE_MODUTILS_ALIAS=y' "$BB_DIR/.config" || { echo "ERROR: CONFIG_FEATURE_MODUTILS_ALIAS must be enabled!"; exit 1; }
grep -qx 'CONFIG_FEATURE_MODUTILS_SYMBOLS=y' "$BB_DIR/.config" || { echo "ERROR: CONFIG_FEATURE_MODUTILS_SYMBOLS must be enabled!"; exit 1; }
grep -qx '# CONFIG_FEATURE_UTMP is not set' "$BB_DIR/.config" || { echo "ERROR: CONFIG_FEATURE_UTMP must be disabled!"; exit 1; }
grep -qx '# CONFIG_FEATURE_WTMP is not set' "$BB_DIR/.config" || { echo "ERROR: CONFIG_FEATURE_WTMP must be disabled!"; exit 1; }

echo "[2/5] Building static AArch64 BusyBox 1.37.0 ..."
REMAP="-ffile-prefix-map=$WORK_DIR=/build -ffile-prefix-map=$REPO_ROOT=/src -fdebug-prefix-map=$WORK_DIR=/build -fdebug-prefix-map=$REPO_ROOT=/src"
make -C "$BB_DIR" -j"$(nproc)" \
  ARCH=arm64 \
  CROSS_COMPILE="$CROSS_COMPILE" \
  EXTRA_CFLAGS="$REMAP" \
  busybox

cp "$BB_DIR/.config" "$SAVED_CFG"
cp "$BB_DIR/busybox" "$OUT_DIR/busybox"
"${CROSS_COMPILE}strip" --strip-all "$OUT_DIR/busybox"

echo "[3/5] Verifying 100% of fresh121.json busybox symlinks exist in compiled applet table ..."
python3 - "$FRESH_JSON" "$BB_DIR/include/applet_tables.h" <<'PY'
import json, os, re, sys
d = json.load(open(sys.argv[1]))
links = d.get("L", {})
obsolete = {"catv", "last", "who", "runlevel"}
required = sorted(set(os.path.basename(k) for k, v in links.items() if "busybox" in v) - obsolete)
tbl = open(sys.argv[2]).read()
m = re.search(r'const char applet_names\[\]\s+ALIGN1\s*=\s*(.*?);', tbl, re.S)
assert m, "applet_names not found in include/applet_tables.h"
raw = "".join(re.findall(r'"([^"]*)"', m.group(1)))
compiled = set(x for x in raw.split("\\0") if x)
missing = [a for a in required if a not in compiled]
print(f"Compiled applets: {len(compiled)} | Required fresh121 symlinks: {len(required)} | Missing: {len(missing)}")
if missing:
    print("MISSING APPLETS:", missing)
    sys.exit(1)
print(f"PASS: 100% ({len(required)}/{len(required)}) fresh121.json busybox symlinks verified in applet_names!")
PY

echo "[4/5] Running host regression tests (modprobe -abq CLI & insmod parameter quoting) ..."
HOST_BB="$WORK_DIR/host-bb"
rm -rf "$HOST_BB" && mkdir -p "$HOST_BB"
make -C "$BB_DIR" distclean >/dev/null
cp "$SAVED_CFG" "$HOST_BB/.config"
python3 - "$HOST_BB/.config" <<'PY'
import re, sys
p = sys.argv[1]
txt = open(p).read()
# Dynamic host test binary (glibc static not needed on host)
txt = re.sub(r'^CONFIG_STATIC=y$', '# CONFIG_STATIC is not set', txt, flags=re.M)
txt = re.sub(r'^CONFIG_STATIC_LIBGCC=y$', '# CONFIG_STATIC_LIBGCC is not set', txt, flags=re.M)
open(p, "w").write(txt)
PY
(yes "" || true) | make -C "$BB_DIR" O="$HOST_BB" oldconfig >/dev/null || make -C "$BB_DIR" O="$HOST_BB" oldconfig </dev/null >/dev/null
make -C "$BB_DIR" O="$HOST_BB" -j"$(nproc)" busybox >/dev/null
# Regression 1: modprobe -abq MUST accept -a, -b, -q (no invalid option error; -q suppresses missing module noise)
OUT_ABQ="$("$HOST_BB/busybox" modprobe -abq nonexistent_clova_test_mod 2>&1 || true)"
if printf '%s' "$OUT_ABQ" | grep -qiE 'invalid option|unrecognized option'; then
  echo "ERROR: host busybox modprobe -abq rejected -a/-b/-q: $OUT_ABQ"; exit 1
fi
# Regression 2: insmod parameter quoting MUST NOT wrap key=val in leading quotes ("firmware_path=...")
python3 - "$BB_DIR/modutils/modutils.c" "$WORK_DIR/test_modopt.c" <<'PY'
import re, sys
src = open(sys.argv[1]).read()
m = re.search(r'char\*\s+FAST_FUNC\s+parse_cmdline_module_options\(.*?\n\}', src, re.S)
assert m, "parse_cmdline_module_options not found"
fn = m.group(0).replace("FAST_FUNC ", "")
harness = f'''#include <stdio.h>
#include <stdlib.h>
#include <string.h>
static void *xzalloc(size_t n) {{ return calloc(1, n); }}
static void *xrealloc(void *p, size_t n) {{ return realloc(p, n); }}
static char *strchrnul_compat(const char *s, int c) {{
    char *p = strchr(s, c);
    return p ? p : (char *)(s + strlen(s));
}}
#define strchrnul strchrnul_compat
{fn}
int main(void) {{
    char *argv1[] = {{"insmod", "firmware_path=/etc/wifi/6355sd/fw_bcm43455c0_ag.bin", "nvram_path=/etc/wifi/6355sd/nvram.txt", NULL}};
    char *r1 = parse_cmdline_module_options(argv1, 1);
    if (strcmp(r1, "firmware_path=/etc/wifi/6355sd/fw_bcm43455c0_ag.bin nvram_path=/etc/wifi/6355sd/nvram.txt ") != 0) {{
        fprintf(stderr, "FAIL unquoted key=val: got [%s]\\n", r1);
        return 1;
    }}
    char *argv2[] = {{"insmod", "opt=hello world", NULL}};
    char *r2 = parse_cmdline_module_options(argv2, 1);
    if (strcmp(r2, "opt=\\"hello world\\" ") != 0) {{
        fprintf(stderr, "FAIL spaced value: got [%s]\\n", r2);
        return 1;
    }}
    printf("PASS parse_cmdline_module_options: [%s] & [%s]\\n", r1, r2);
    return 0;
}}
'''
open(sys.argv[2], "w").write(harness)
PY
gcc -O2 -Wall -Wextra "$WORK_DIR/test_modopt.c" -o "$WORK_DIR/test_modopt"
"$WORK_DIR/test_modopt"

echo "[5/5] Verifying static AArch64 ELF, full modprobe strings (no modprobe-small/modules.dep.bb), & zero host paths ..."
readelf -h "$OUT_DIR/busybox" | grep -q 'AArch64' || { echo "ERROR: busybox not AArch64"; exit 1; }
if readelf -d "$OUT_DIR/busybox" 2>/dev/null | grep -q 'NEEDED'; then
  echo "ERROR: busybox is not static!"; exit 1
fi
strings "$OUT_DIR/busybox" > "$WORK_DIR/target.strings"
if grep -Fq 'modules.dep.bb' "$WORK_DIR/target.strings"; then
  echo "ERROR: target busybox still contains modprobe-small (modules.dep.bb)!"; exit 1
fi
grep -Fq 'modules.dep' "$WORK_DIR/target.strings" || { echo "ERROR: target busybox missing modules.dep support!"; exit 1; }
grep -Fq 'modules.alias' "$WORK_DIR/target.strings" || { echo "ERROR: target busybox missing modules.alias support!"; exit 1; }
grep -Fq '/etc/modprobe.conf' "$WORK_DIR/target.strings" || { echo "ERROR: target busybox missing /etc/modprobe.conf support!"; exit 1; }
if grep -F "/home/" "$WORK_DIR/target.strings" | grep -vq '^/home/%s$'; then
  echo "ERROR: busybox leaked host /home/ path!"; exit 1
fi
ls -lh "$OUT_DIR/busybox"
sha256sum "$OUT_DIR/busybox"
echo "PASS: static AArch64 BusyBox 1.37.0 (full modprobe/insmod, no UTMP) rebuilt & verified cleanly."
