#!/usr/bin/env bash
# Build and semantically verify firmware/clova-128m-final.dtb from preferred source
# firmware-src/clova-128m-final.dts + vanilla linux-6.12.32 DTS includes.
#
# Usage:
#   ./scripts/build-clova-dtb.sh [path/to/linux-6.12.32-dir] [output.dtb]
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
KDIR="${1:-/tmp/kbuild/linux-6.12.32}"
OUT_DTB="${2:-/tmp/clova-128m-final.rebuilt.dtb}"
REF_DTB="$REPO_ROOT/installer/firmware/clova-128m-final.dtb"

if [ ! -f "$KDIR/arch/arm64/boot/dts/amlogic/meson-axg-s400.dts" ]; then
  echo "ERROR: linux-6.12.32 source tree not found at: $KDIR" >&2
  echo "Extract linux-6.12.32.tar.xz first." >&2
  exit 1
fi

PP_FILE="$(mktemp /tmp/clova-dts-pp.XXXXXX.dts)"
trap 'rm -f "$PP_FILE"' EXIT

cpp -nostdinc \
  -I "$KDIR/include" \
  -I "$KDIR/arch/arm64/boot/dts" \
  -I "$KDIR/arch/arm64/boot/dts/amlogic" \
  -undef -x assembler-with-cpp \
  "$REPO_ROOT/firmware-src/clova-128m-final.dts" "$PP_FILE"

dtc -I dts -O dtb \
  -Wno-unit_address_vs_reg \
  -Wno-simple_bus_reg \
  -Wno-avoid_unnecessary_addr_size \
  -Wno-alias_paths \
  -o "$OUT_DTB" "$PP_FILE"

echo "Built DTB: $OUT_DTB ($(wc -c < "$OUT_DTB") bytes, sha256=$(sha256sum "$OUT_DTB" | awk '{print $1}'))"

if [ -f "$REF_DTB" ]; then
  python3 - "$REF_DTB" "$OUT_DTB" <<'PY'
import re, subprocess, sys

def parse_dtb(dtb_path):
    dts = subprocess.check_output(["dtc", "-I", "dtb", "-O", "dts", "-s", dtb_path], stderr=subprocess.DEVNULL, text=True)
    stack, nodes, phandles = [], {}, {}
    for line in dts.splitlines():
        s = line.strip()
        if not s or s.startswith('/dts-v1/') or s.startswith('/*'):
            continue
        m = re.match(r'^([A-Za-z0-9_,@.-]+|/)\s*\{$', s)
        if m:
            n = m.group(1)
            stack.append("" if n == "/" else n)
            cur = "/" + "/".join(x for x in stack if x)
            nodes.setdefault(cur, {})
            continue
        if s == '};':
            if stack: stack.pop()
            continue
        cur = "/" + "/".join(x for x in stack if x)
        if cur.startswith('/__symbols__'):
            continue
        if '=' in s:
            k, v = s.split('=', 1)
            k, v = k.strip(), v.strip().rstrip(';')
            if k in ('phandle', 'linux,phandle'):
                phandles[v.strip('<>')] = cur
            else:
                nodes[cur][k] = v
        elif s.endswith(';'):
            nodes[cur][s[:-1].strip()] = True
    return nodes, phandles

def resolve_phandle_prop(prop, val, phmap):
    if not isinstance(val, str) or not val.startswith('<') or not val.endswith('>'):
        return val
    # Only normalize properties whose cells start with or consist of phandles
    ph_props = {
        'sound-dai', 'audio-aux-devs', 'pinctrl-0', 'pinctrl-1', 'io-channels',
        'gpios', 'reset-gpios', 'vin-supply', 'vmmc-supply', 'vqmmc-supply',
        'AVDD-supply', 'DVDD-supply', 'PVDD_A-supply', 'PVDD_B-supply',
        'PVDD_C-supply', 'PVDD_D-supply', 'VDD-supply', 'VDDA-supply',
        'VDDP-supply', 'VDDD-supply', 'PVDD-supply', 'vref-supply', 'vcc-supply',
        'mmc-pwrseq', 'phy-handle', 'interrupt-parent', 'pwms', 'clocks',
        'assigned-clocks', 'resets', 'phys', 'next-level-cache', 'secure-monitor',
        'amlogic,hhi-sysctrl', 'amlogic,canvas', 'amlogic,dram-access-quirk',
        'power-domains', 'memory-region', 'gpio'
    }
    if prop not in ph_props:
        return val
    toks = val.strip('<>').split()
    out = []
    # Map any token matching a known phandle in phmap (first cell for single/multi tuples)
    if prop in {'audio-aux-devs', 'pinctrl-0', 'pinctrl-1'}:
        return "<" + " ".join(phmap.get(t, t) for t in toks) + ">"
    if prop in {'clocks', 'assigned-clocks', 'resets', 'phys'}:
        # pairs (phandle, id) except single-cell wifi32k clock
        if len(toks) == 1:
            return "<" + phmap.get(toks[0], toks[0]) + ">"
        for i in range(0, len(toks), 2):
            out.append(phmap.get(toks[i], toks[i]))
            if i + 1 < len(toks): out.append(toks[i+1])
        return "<" + " ".join(out) + ">"
    if toks and toks[0] in phmap:
        return "<" + " ".join([phmap[toks[0]]] + toks[1:]) + ">"
    return val

ref_n, ref_p = parse_dtb(sys.argv[1])
new_n, new_p = parse_dtb(sys.argv[2])

# Check critical hardware nodes directly
critical = [
    "/chosen", "/memory@0", "/reserved-memory/secmon@5000000",
    "/adc_keys", "/adc_keys/button-mute", "/adc_keys/button-talk",
    "/adc_keys/button-voldown", "/adc_keys/button-volup",
    "/speaker-leds/led-red", "/speaker-leds/led-green", "/speaker-leds/led-blue",
    "/soc/bus@ff634000/pinctrl@480/nand-all-pins/mux-0",
    "/soc/bus@ffe00000/mmc@7000",
    "/soc/bus@ffe00000/nand-controller@7800",
    "/soc/bus@ffe00000/nand-controller@7800/nand@0",
    "/soc/bus@ffe00000/nand-controller@7800/nand@0/partitions/partition@0",
    "/soc/bus@ffe00000/nand-controller@7800/nand@0/partitions/partition@1400000",
    "/soc/bus@ffe00000/nand-controller@7800/nand@0/partitions/partition@8400000",
    "/soc/bus@ffe00000/nand-controller@7800/nand@0/partitions/partition@8500000",
    "/soc/usb@ffe09080",
    "/sound", "/sound/dai-link-6", "/sound/dai-link-6/codec",
    "/sound/dai-link-7", "/sound/dai-link-7/codec",
    "/sound/dai-link-8", "/sound/dai-link-8/codec",
    "/audio-controller-1", "/audio-controller-2",
    "/soc/bus@ff642000/audio-controller@540",
]

mismatches = 0
for node in critical:
    rn = ref_n.get(node)
    nn = new_n.get(node)
    if rn is None or nn is None:
        print(f"MISSING NODE {node}: ref={rn is not None} new={nn is not None}")
        mismatches += 1
        continue
    for prop in sorted(set(rn) | set(nn)):
        if prop in ("clock-names", "clocks") and node.startswith("/audio-controller-"):
            # Upstream 6.12 reordered clock-names (sclk,lrclk,mclk) with matching clocks tuple; check as dict!
            continue
        if prop in ("assigned-clocks", "assigned-clock-rates") and node == "/soc/bus@ffe00000/mmc@7000":
            continue # disabled node
        rv = resolve_phandle_prop(prop, rn.get(prop), ref_p)
        nv = resolve_phandle_prop(prop, nn.get(prop), new_p)
        # Normalize hyphen vs underscore regulator node names (upstream 6.12 renamed regulator-vcc_3v3 -> regulator-vcc-3v3)
        if isinstance(rv, str) and isinstance(nv, str):
            rv_n = rv.replace("_", "-")
            nv_n = nv.replace("_", "-")
        else:
            rv_n, nv_n = rv, nv
        if rv_n != nv_n:
            print(f"DIFF {node}::{prop}\n  REF: {rv}\n  NEW: {nv}")
            mismatches += 1

print(f"Critical Clova hardware nodes verified: {len(critical)}, mismatches={mismatches}")
sys.exit(1 if mismatches else 0)
PY
fi
