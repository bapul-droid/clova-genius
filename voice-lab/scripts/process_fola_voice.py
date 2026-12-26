#!/usr/bin/env python3
"""Automated Genius Voice (Gemini Fola) Audio Processing & NAND Budget Pipeline.

Zero-dependency Python 3 standard-library pipeline (no paid API, no ffmpeg required).
Standard DSP only (silence split, trim, RMS loudness normalization, soft peak limiting,
24kHz->48kHz linear resampling, mono->stereo duplication). Never attempts to strip SynthID.
"""

import argparse
import hashlib
import json
import math
import struct
import sys
import wave
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
VOICE_LAB = ROOT / "voice-lab"
RAW_DIR = VOICE_LAB / "raw"
PROC_DIR = VOICE_LAB / "processed"
MANIFEST_PATH = VOICE_LAB / "AUDIO_PROVENANCE_MANIFEST.json"

TARGET_RATE = 48000
TARGET_CH = 2
RUNTIME_TARGET_LUFS = -14.0   # +2 dB tuned to match live Xiaozhi TTS loudness on Clova #2
RUNTIME_PEAK_CEIL_DBFS = -1.0 # Transparent soft-knee ceiling (0 clipping)
WIFI_TARGET_LUFS = -20.0      # -6 dB below runtime (-14 LUFS); clova-wifi applies volume-matched +6 dB comp
WIFI_PEAK_CEIL_DBFS = -3.0    # Extra peak headroom for direct aplay path
TRIM_FLOOR = 260              # ~ -42 dBFS silence floor for trim
TRIM_PAD_MS = 25              # Preserve clean consonant attack/release

# ITU-R BS.1770-4 K-weighting biquad coefficients at 48 kHz
_K_S1_B = (1.53512485958697, -2.69169618940638, 1.19839281085285)
_K_S1_A = (1.0, -1.69065929318241, 0.73248077421585)
_K_S2_B = (1.0, -2.0, 1.0)
_K_S2_A = (1.0, -1.99004745483398, 0.99007225036621)

# Clip routing map: raw stem -> (output relative path, container format)
CLIP_MAP = {
    "welcome": ("startup/startup_chime_and_welcome.pcm", "startup_mix_pcm"),
    "bt_active": ("btvoice/bt_active.pcm", "pcm"),
    "bt_connected": ("btvoice/bt_connected.pcm", "pcm"),
    "bt_disconnected": ("btvoice/bt_disconnected.pcm", "pcm"),
    "bt_exit": ("btvoice/bt_exit.pcm", "pcm"),
    "act_lead": ("actvoice/lead.pcm", "pcm"),
    "pair_lead": ("actvoice/pair_lead.pcm", "pcm"),
    "pair_success": ("actvoice/pair_success.pcm", "pcm"),
    "wifi_start": ("wifi-voice/start.wav", "wav"),
    "wifi_retry": ("wifi-voice/retry.wav", "wav"),
    "wifi_testing": ("wifi-voice/testing.wav", "wav"),
    "wifi_saved": ("wifi-voice/saved.wav", "wav"),
    "wifi_timeout": ("wifi-voice/timeout.wav", "wav"),
    "wifi_cancel": ("wifi-voice/cancel.wav", "wav"),
    "greet": ("sounds/greet.raw", "pcm"),
    "goodbye": ("sounds/goodbye.raw", "pcm"),
}
for _d in range(10):
    CLIP_MAP[f"d{_d}"] = (f"actvoice/d{_d}.pcm", "digit_dual")


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def read_wav_mono_float(path: Path) -> tuple[list[float], int]:
    with wave.open(str(path), "rb") as w:
        ch = w.getnchannels()
        sw = w.getsampwidth()
        rate = w.getframerate()
        raw = w.readframes(w.getnframes())
    if sw != 2:
        raise ValueError(f"{path.name}: expected 16-bit WAV, got {sw * 8}-bit")
    ints = struct.unpack(f"<{len(raw) // 2}h", raw)
    if ch == 1:
        return [s / 32768.0 for s in ints], rate
    if ch == 2:
        return [((ints[i] + ints[i + 1]) * 0.5) / 32768.0 for i in range(0, len(ints), 2)], rate
    raise ValueError(f"{path.name}: unsupported channel count {ch}")


def resample_linear(samples: list[float], src_rate: int, dst_rate: int) -> list[float]:
    if src_rate == dst_rate or not samples:
        return samples
    ratio = src_rate / float(dst_rate)
    out_len = int(round(len(samples) * dst_rate / float(src_rate)))
    last_idx = len(samples) - 1
    out = [0.0] * out_len
    for i in range(out_len):
        pos = i * ratio
        idx = int(pos)
        frac = pos - idx
        s0 = samples[idx] if idx <= last_idx else samples[last_idx]
        s1 = samples[idx + 1] if (idx + 1) <= last_idx else s0
        out[i] = s0 + (s1 - s0) * frac
    return out


def trim_silence(samples: list[float], rate: int, floor_lin: float = TRIM_FLOOR / 32768.0) -> list[float]:
    first = next((i for i, s in enumerate(samples) if abs(s) > floor_lin), None)
    if first is None:
        return samples
    last = len(samples) - next(i for i, s in enumerate(reversed(samples)) if abs(s) > floor_lin)
    pad = int(rate * TRIM_PAD_MS / 1000)
    seg = list(samples[max(0, first - pad):min(len(samples), last + pad)])
    # Apply gentle 5ms anti-click fade-in/fade-out and guarantee >= 25ms head/tail silence
    fade = min(len(seg) // 4, int(rate * 0.005))
    for i in range(fade):
        w = i / float(max(1, fade))
        seg[i] *= w
        seg[-(i + 1)] *= w
    lead_pad = [0.0] * max(0, pad - first)
    tail_pad = [0.0] * max(0, pad - (len(samples) - last))
    return lead_pad + seg + tail_pad


def _biquad(samples: list[float], b: tuple[float, float, float], a: tuple[float, float, float]) -> list[float]:
    b0, b1, b2 = b
    _, a1, a2 = a
    x1 = x2 = y1 = y2 = 0.0
    out = [0.0] * len(samples)
    for i, x0 in enumerate(samples):
        y0 = b0 * x0 + b1 * x1 + b2 * x2 - a1 * y1 - a2 * y2
        out[i] = y0
        x2, x1 = x1, x0
        y2, y1 = y1, y0
    return out


def measure_lufs_48k(samples: list[float]) -> float:
    n = len(samples)
    if n == 0:
        return -99.0
    y = _biquad(_biquad(samples, _K_S1_B, _K_S1_A), _K_S2_B, _K_S2_A)
    block = int(TARGET_RATE * 0.400)
    step = int(TARGET_RATE * 0.100)
    if n < block:
        z = sum(s * s for s in y) / n
        return -0.691 + 10.0 * math.log10(max(2.0 * z, 1e-12))
    zs = []
    for i in range(0, n - block + 1, step):
        seg = y[i : i + block]
        z = sum(s * s for s in seg) / block
        if -0.691 + 10.0 * math.log10(max(2.0 * z, 1e-12)) > -70.0:
            zs.append(z)
    if not zs:
        return -99.0
    avg1 = sum(zs) / len(zs)
    rel = -0.691 + 10.0 * math.log10(max(2.0 * avg1, 1e-12)) - 10.0
    zs2 = [z for z in zs if (-0.691 + 10.0 * math.log10(max(2.0 * z, 1e-12))) > rel]
    avg2 = sum(zs2) / len(zs2) if zs2 else avg1
    return -0.691 + 10.0 * math.log10(max(2.0 * avg2, 1e-12))


def normalize_and_limit(
    samples: list[float],
    target_lufs: float = RUNTIME_TARGET_LUFS,
    peak_ceiling_dbfs: float = RUNTIME_PEAK_CEIL_DBFS,
) -> tuple[list[float], float, float, float]:
    if not samples:
        return samples, -99.0, -99.0, -99.0
    cur_lufs = measure_lufs_48k(samples)
    gain_db = max(-24.0, min(12.0, target_lufs - cur_lufs))
    gain = 10.0 ** (gain_db / 20.0)
    ceiling = 10.0 ** (peak_ceiling_dbfs / 20.0)
    knee = ceiling * 0.85

    out = []
    for s in samples:
        v = s * gain
        av = abs(v)
        if av > knee:
            # Smooth soft-knee ceiling (transparent below 85% of ceiling, never clips)
            excess = (av - knee) / max(ceiling - knee, 1e-6)
            v = math.copysign(knee + (ceiling - knee) * math.tanh(excess), v)
        out.append(max(-0.9999, min(0.9999, v)))

    out_lufs = measure_lufs_48k(out)
    out_rms = math.sqrt(sum(s * s for s in out) / len(out))
    out_peak = max(abs(s) for s in out)
    rms_db = 20 * math.log10(out_rms) if out_rms > 0 else -99.0
    peak_db = 20 * math.log10(out_peak) if out_peak > 0 else -99.0
    return out, round(out_lufs, 2), round(rms_db, 1), round(peak_db, 2)


def float_to_stereo_s16le(samples: list[float]) -> bytes:
    buf = bytearray(len(samples) * 4)
    pack_into = struct.pack_into
    for i, s in enumerate(samples):
        v = int(max(-32768, min(32767, round(s * 32767.0))))
        pack_into("<hh", buf, i * 4, v, v)
    return bytes(buf)


def render_mit_startup_chime() -> bytes:
    """Exact mirror of Public Rev4 genius_chimes.go chimeStartupPCM() (MIT, zero vendor audio)."""
    notes = [
        (0.00, 0.38, 523.25, 0.24, 5.2, 0.16),
        (0.12, 0.40, 659.25, 0.24, 5.2, 0.16),
        (0.24, 0.42, 783.99, 0.26, 5.0, 0.16),
        (0.38, 0.55, 1046.50, 0.28, 4.4, 0.14),
    ]
    total_samples = int(round(0.95 * TARGET_RATE))
    buf = bytearray(total_samples * 4)
    for i in range(total_samples):
        t = i / float(TARGET_RATE)
        mix = 0.0
        for start, dur, freq, amp, decay, harm2 in notes:
            dt = t - start
            if dt < 0.0 or dt > dur:
                continue
            env = math.exp(-dt * decay)
            if dt < 0.012:
                env *= dt / 0.012
            rem = dur - dt
            if rem < 0.025:
                env *= rem / 0.025
            wave_v = math.sin(2 * math.pi * freq * dt) + harm2 * math.sin(4 * math.pi * freq * dt)
            mix += amp * env * wave_v
        v = int(math.tanh(mix) * 16000.0)
        struct.pack_into("<hh", buf, i * 4, v, v)
    return bytes(buf)


def write_wav_stereo48k(path: Path, pcm: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with wave.open(str(path), "wb") as w:
        w.setnchannels(TARGET_CH)
        w.setsampwidth(2)
        w.setframerate(TARGET_RATE)
        w.writeframes(pcm)


def split_batch_wav(batch_path: Path, names: list[str], min_silence_ms: int = 450) -> None:
    samples, rate = read_wav_mono_float(batch_path)
    thresh = 0.012  # ~ -38 dBFS
    win = max(1, int(rate * 0.02))
    min_sil_frames = max(1, int(min_silence_ms / 20))
    speech = [max(abs(x) for x in samples[i:i + win]) > thresh for i in range(0, len(samples), win)]

    segs = []
    in_seg = False
    start = 0
    sil_run = 0
    for idx, active in enumerate(speech):
        if active:
            if not in_seg:
                start = idx * win
                in_seg = True
            sil_run = 0
        elif in_seg:
            sil_run += 1
            if sil_run >= min_sil_frames:
                end = (idx - sil_run + 1) * win
                if end - start > int(rate * 0.12):
                    segs.append((start, end))
                in_seg = False
    if in_seg:
        segs.append((start, len(samples)))

    if len(segs) != len(names):
        sys.exit(f"Batch split mismatch: detected {len(segs)} segments, expected {len(names)}. Adjust --min-silence-ms.")

    RAW_DIR.mkdir(parents=True, exist_ok=True)
    for name, (s0, s1) in zip(names, segs):
        pad = int(rate * 0.04)
        clip = samples[max(0, s0 - pad):min(len(samples), s1 + pad)]
        out_path = RAW_DIR / f"{name}.wav"
        with wave.open(str(out_path), "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(rate)
            raw = struct.pack(f"<{len(clip)}h", *[int(max(-32768, min(32767, round(x * 32767)))) for x in clip])
            w.writeframes(raw)
        print(f"[SPLIT] {batch_path.name} -> {out_path.name} ({len(clip)/rate:.2f}s)")


def process_all(verify_nand: bool) -> None:
    manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
    assets_meta = []
    embed_bytes = 0
    wifi_bytes = 0
    sounds_bytes = 0

    for stem, (rel_out, mode) in sorted(CLIP_MAP.items()):
        src = RAW_DIR / f"{stem}.wav"
        if not src.exists():
            continue
        samples, src_rate = read_wav_mono_float(src)
        samples = resample_linear(samples, src_rate, TARGET_RATE)
        samples = trim_silence(samples, TARGET_RATE)

        outputs = []
        if mode == "startup_mix_pcm":
            norm_rt, lufs, rms_db, peak_db = normalize_and_limit(samples, RUNTIME_TARGET_LUFS, RUNTIME_PEAK_CEIL_DBFS)
            pcm = float_to_stereo_s16le(norm_rt)
            gap = bytes(int(TARGET_RATE * 0.18) * 4)
            mixed = render_mit_startup_chime() + gap + pcm
            dst = PROC_DIR / rel_out
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(mixed)
            embed_bytes += len(mixed)
            outputs.append((dst, len(mixed)))
        elif mode == "digit_dual":
            digit = stem[1:]
            norm_rt, lufs, rms_db, peak_db = normalize_and_limit(samples, RUNTIME_TARGET_LUFS, RUNTIME_PEAK_CEIL_DBFS)
            pcm = float_to_stereo_s16le(norm_rt)
            dst_pcm = PROC_DIR / f"actvoice/d{digit}.pcm"
            dst_pcm.parent.mkdir(parents=True, exist_ok=True)
            dst_pcm.write_bytes(pcm)
            embed_bytes += len(pcm)
            norm_wf, _, _, _ = normalize_and_limit(samples, WIFI_TARGET_LUFS, WIFI_PEAK_CEIL_DBFS)
            pcm_wf = float_to_stereo_s16le(norm_wf)
            dst_wav = PROC_DIR / f"wifi-voice/{digit}.wav"
            write_wav_stereo48k(dst_wav, pcm_wf)
            wifi_bytes += dst_wav.stat().st_size
            outputs.extend([(dst_pcm, len(pcm)), (dst_wav, dst_wav.stat().st_size)])
        elif mode == "wav":
            norm_wf, lufs, rms_db, peak_db = normalize_and_limit(samples, WIFI_TARGET_LUFS, WIFI_PEAK_CEIL_DBFS)
            pcm = float_to_stereo_s16le(norm_wf)
            dst = PROC_DIR / rel_out
            write_wav_stereo48k(dst, pcm)
            wifi_bytes += dst.stat().st_size
            outputs.append((dst, dst.stat().st_size))
        else:
            norm_rt, lufs, rms_db, peak_db = normalize_and_limit(samples, RUNTIME_TARGET_LUFS, RUNTIME_PEAK_CEIL_DBFS)
            pcm = float_to_stereo_s16le(norm_rt)
            dst = PROC_DIR / rel_out
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(pcm)
            if rel_out.startswith("sounds/"):
                sounds_bytes += len(pcm)
            else:
                embed_bytes += len(pcm)
            outputs.append((dst, len(pcm)))

        dur_s = round(len(pcm) / (TARGET_RATE * TARGET_CH * 2), 3)
        assets_meta.append({
            "id": stem,
            "raw_file": str(src.relative_to(ROOT)),
            "raw_sha256": sha256_file(src),
            "src_sample_rate_hz": src_rate,
            "duration_s": dur_s,
            "lufs": lufs,
            "rms_dbfs": rms_db,
            "peak_dbfs": peak_db,
            "outputs": [
                {"path": str(p.relative_to(ROOT)), "bytes": sz, "sha256": sha256_file(p)}
                for p, sz in outputs
            ],
        })
        print(f"[OK] {stem}: {dur_s:.2f}s | {lufs} LUFS | RMS {rms_db} dBFS | Peak {peak_db} dBFS -> {[p.name for p, _ in outputs]}")

    manifest["generated_at_utc"] = datetime.now(timezone.utc).isoformat()
    manifest["assets"] = assets_meta
    manifest["measured_totals"] = {
        "embedded_pcm_bytes": embed_bytes,
        "wifi_wav_bytes": wifi_bytes,
        "sounds_raw_bytes": sounds_bytes,
        "total_uncompressed_bytes": embed_bytes + wifi_bytes + sounds_bytes,
    }
    MANIFEST_PATH.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")

    if verify_nand:
        b = manifest["nand_budget"]
        ok_e = embed_bytes <= b["max_embedded_pcm_bytes"]
        ok_w = wifi_bytes <= b["max_wifi_wav_bytes"]
        ok_s = sounds_bytes <= b["max_sounds_raw_bytes"]
        print("\n=== NAND BUDGET CHECK ===")
        print(f"Embedded PCM : {embed_bytes:,} / {b['max_embedded_pcm_bytes']:,} bytes ({'PASS' if ok_e else 'FAIL'})")
        print(f"Wi-Fi WAVs   : {wifi_bytes:,} / {b['max_wifi_wav_bytes']:,} bytes ({'PASS' if ok_w else 'FAIL'})")
        print(f"Sounds RAW   : {sounds_bytes:,} / {b['max_sounds_raw_bytes']:,} bytes ({'PASS' if ok_s else 'FAIL'})")
        if not (ok_e and ok_w and ok_s):
            sys.exit(1)


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--split-batch", type=Path, help="Optional multi-clip WAV to split by silence")
    ap.add_argument("--batch-names", type=str, help="Comma-separated output clip stems for --split-batch")
    ap.add_argument("--min-silence-ms", type=int, default=450, help="Silence threshold in ms for batch split")
    ap.add_argument("--verify-nand", action="store_true", help="Verify output sizes against Clova NAND budgets")
    args = ap.parse_args()

    if args.split_batch:
        if not args.batch_names:
            sys.exit("--batch-names is required with --split-batch")
        split_batch_wav(args.split_batch, [x.strip() for x in args.batch_names.split(",") if x.strip()], args.min_silence_ms)
    process_all(args.verify_nand)


if __name__ == "__main__":
    main()
