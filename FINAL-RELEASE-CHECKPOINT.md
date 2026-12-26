# FINAL RELEASE CHECKPOINT — Clova Genius v1.5.1 New Year Edition (Genius Voice Fola)

- **Tanggal Final Freeze & Uji Fisik:** 26 Desember 2026
- **Tag Rilis:** `v1.5.1` (golden freeze lokal `v1.5.1-fola`, commit `405f808`)
- **Status Teknis:** **`FINAL — ALL TESTS PASS`**
- **Baseline Fallback Tanpa Aset Fola:** Public Rev4 (`99c47da`, Genius Chimes MIT) dipertahankan utuh sebagai fallback.

## 1. Hasil Pengujian Fisik (26 Desember 2026 — Perangkat Uji Clova ON+)

| Kategori Pengujian | Hasil | Ringkasan Verifikasi |
| :--- | :---: | :--- |
| **RAM-Only 9-Poin Fungsional** | **PASS** | Startup chime + Fola, Bluetooth aktif/terhubung/terputus/kembali Xiaozhi, wake word & percakapan Xiaozhi, self-tools tanpa suara ganda, tahan Tombol O >= 2s PIN dibacakan Fola 2x, pairing Android via PIN suara tanpa portal AP, Wi-Fi provisioning + 4 digit `Clova-Setup-XXXX`, Radio & YouTube, stabilitas RAM/CPU. |
| **Audio Level Balancing (`+2 dB` Final)** | **PASS** | Embedded runtime `-14.12 LUFS` (peak `-1.00 dBFS`), Wi-Fi AP WAV `-20.00 LUFS` (peak `-4.80 dBFS`) + dynamic scaling `/etc/xiaozhi/volume` (`0.0 dB` match ke runtime & setara percakapan Xiaozhi). Volume Xiaozhi, media, alarm, azan, EQ, wake word, dan mic tidak diubah. |
| **Universal Update (dari Public Rev4)** | **PASS** | 4 gelombang atomik (`wifi-voice` -> `core-runtime` -> `wifi-binary` -> `helpers-release`), rollback guard aktif, seluruh `/etc/xiaozhi/*` (Wi-Fi, identitas, TLS, pairing, playlist, volume) utuh. |
| **Fresh Install** | **PASS** | Berbasis Public Rev4 (`99c47da`) + overlay 25 berkas `hybrid-stage7/` Fola, BusyBox 1.37.0, proteksi ECC historis & profil revisi pabrik utuh. |
| **Cold Boot** | **PASS** | Boot dingin stabil dari NAND, `S99xiaozhi`, wake word `alexa.tflite`, audio startup Fola, dan seluruh fitur Local-First berjalan normal. |

## 2. Checksum SHA-256 Artefak Final (Golden Freeze, Tanpa Rebuild)

| Artefak | Ukuran | SHA-256 |
| :--- | ---: | :--- |
| `Public-v1.5.1-NewYear-Fola-Candidate.zip` | `71,962,715 B` | `90af119b04c692eece684511105f8ea10da651c5c261c5b3d2fb9d29b87fe1d3` |
| `ClovaGenius-v1.5.1-Fola-Installer.exe` | `8,595,456 B` | `c4229a25c230432d2eddc05a5acf8bd7c7c5dbb92fae9ef95dc81cae4a880c28` |
| `clova-xiaozhi-v2` (ARM64) | `11,927,704 B` | `4e03301d9660809a87c8ad3a674b733257451a35b2a370499adc4aaeb519be52` |
| `clova-wifi` (ARM64) | `7,340,184 B` | `5716e722c3d7fa2045811dc6310857aa306812fb3045bc5adb8e75dc7ae50108` |
| `ClovaGenius-v1.5.1-Public.apk` (vc6 signed) | `8,129,517 B` | `458da10ba80ce47101302cf3c747c2091feef8f9fe836bdb3da12c44bf9a38fb` |
| `ClovaGenius-v1.5.1-Corresponding-Source-GPL-LGPL.zip` | `431844547 B` | `d904332bff0299f59cde95b5309c7c31375dc49e24692756c44e05c47953353c` |

## 3. Audit Kapasitas NAND & Optimasi Staging

- Geometri UBIFS `/dev/ubi0_0`: `95,992 KiB` total usable (`853` reserved EBs, LEB `124 KiB`).
- **Fresh Install:** gate `65,666 KiB`, estimasi ruang bebas akhir `~55,972 KiB` (> `6,144 KiB` floor `verifyFresh`).
- **Universal Update (4 gelombang atomik):** `MaxWaveStage = 11,656 KiB` (turun dari `13,020 KiB` sebelum optimasi), `PostStageMin = 3,844 KiB` (31 LEB GC + overhead + commit), lulus untuk Public Rev4 (`22,196 KiB`), v1.5.0 (`15,500 KiB`), v1.2.1 (`15,500 KiB`), dan v1.0.0 (`15,748 KiB`, 3 gelombang).

## 4. Transparansi Lisensi Audio Fola & Kepatuhan GPL/LGPL

- **Aset Audio Fola:** Dihasilkan melalui Google AI Studio (Gemini 3.8 Flash TTS, suara bawaan `Fola`, tier gratis). Tidak ada klaim lisensi MIT/CC0 atas aset audio Fola; ketidakpastian izin redistribusi dicatat transparan di [AUDIO_NOTICE.md](AUDIO_NOTICE.md) dan SynthID dipertahankan utuh.
- **Fallback Publik:** Public Rev4 (`99c47da`) dengan Genius Chimes (MIT, tanpa aset Fola) tetap dipertahankan sebagai fallback.
- **Kepatuhan GPL/LGPL:** Corresponding source lengkap dan relink kit tersedia pada aset rilis `ClovaGenius-v1.5.1-Corresponding-Source-GPL-LGPL.zip` sesuai [CORRESPONDING-SOURCE-MANIFEST.md](CORRESPONDING-SOURCE-MANIFEST.md).
