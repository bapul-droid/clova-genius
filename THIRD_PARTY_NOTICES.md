# Third-Party Notices, Provenance & Licensing Audit — Clova Genius v1.5.1 Public Edition

Tanggal Audit: 25 Desember 2026 (Revisi Final Audio — Genius Chimes Sintetis, 0 Audio Vendor & 0 Rekaman TTS Pihak Ketiga)
Prinsip: **Tidak ada izin redistribusi maupun kepatuhan GPL/LGPL yang diklaim tanpa bukti.** Seluruh rincian versi biner & corresponding source tersedia di [CORRESPONDING-SOURCE-MANIFEST.md](CORRESPONDING-SOURCE-MANIFEST.md).

---

## 1. Komponen First-Party (Kode Sumber Tersedia Lengkap di Repo Ini)

| Komponen | Lokasi Sumber | Catatan Lisensi & Atribusi | Status |
| --- | --- | --- | --- |
| **Clova Runtime Go (`clova-xiaozhi-v2`, `clova-wifi`) & Genius Chimes** | `runtime-src/` (`genius_chimes.go`, `cmd/clova-wifi/`) | MIT (`LICENSE` di root repo), termasuk adaptasi native dari **PR #2 oleh DZAKYALR (Dzaky Al Ridho)**. Seluruh prompt sistem menggunakan 10 nada harmonik sintetis original (`Genius Chimes`) — **0 byte audio vendor & 0 byte rekaman voice prompt pihak ketiga**. | **CLEAR** |
| **Windows GUI Installer** | `installer/windows-installer/` | MIT (`LICENSE` di root repo); merakit rootfs `fresh121.gz` dengan Genius Chimes sintetis original tanpa mendistribusikan audio vendor maupun rekaman TTS pihak ketiga. | **CLEAR** |
| **Android Controller (`com.clovagenius.app`)** | `android-app/` | MIT (`LICENSE`) + AndroidX / Compose / Kotlin (Apache-2.0). Sudah ditandatangani release oleh owner (`clova-genius`, RSA 4096, v2=true, `debuggable=false`, SHA-256 `3b931132...`). | **CLEAR** |
| **Opus Streaming Helpers (`pcm2opus`, `opus2pcm`)** | `opus-tools-src/` | MIT (`LICENSE`), statically linked terhadap `opus-1.5.2.tar.gz` (BSD-3-Clause). | **CLEAR** |
| **KWS Wrapper (`kws_stdin`)** | `kws-src/kws_stdin.cpp` | MIT (`LICENSE`), wrapper TFLite C API. | **CLEAR** |
| **Web Intelligence Rust (`clova-web-rust`)** | `web-intel-rust/` | Dibangun dengan `--remap-path-prefix` (`0` path host). | **CLEAR** (dengan atribusi crate Bagian 2) |
| **YouTube Extractor Rust (`clova-yt-rust`)** | `clova-yt-rust/` | Dibangun dengan `--remap-path-prefix` (`0` path host). | **CLEAR** (dengan atribusi crate Bagian 2) |
| **LADSPA Shared EQ (`clova_bt_eq.so`)** | `ladspa-src/clova_bt_eq_shared.c` | Kode C mandiri (352 baris, 0 dependensi GPL eksternal). | **CLEAR** |

---

## 2. Dependensi Open-Source & Aset Terverifikasi

| Komponen | Lisensi Terverifikasi | Sumber / Referensi | Status |
| --- | --- | --- | --- |
| **Offline Azan Audio (`azan_regular.ogg`)** | **CC0 1.0 Universal** | Wikimedia Commons — *File:Beautiful adhan.ogg* oleh Adam-synagda (`AZAN_AUDIO_LICENSE.txt`) | **CLEAR** |
| **Mozilla CA Bundle (`ca-certificates.crt`)** | **MPL-2.0** | Mozilla NSS / Debian `ca-certificates` | **CLEAR** (atribusi MPL-2.0) |
| **Go Stdlib & Modules** (`golang.org/x/crypto`, `golang.org/x/sys`, `gorilla/websocket`) | **BSD-3-Clause** / **BSD-2-Clause** | `licenses/GO-LICENSE.txt`, `go.mod` | **CLEAR** |
| **Rust Crates** (`ureq`, `rustls`, `rustls-rustcrypto`, `serde`, `serde_json`, `webpki-roots`, `flate2`) | **MIT** / **Apache-2.0** / **ISC** / **MPL-2.0** (`webpki-roots`) | `Cargo.toml` / `Cargo.lock` | **CLEAR** (atribusi MPL-2.0 & Apache-2.0) |
| **AndroidX, Jetpack Compose, Material3, Kotlin** | **Apache-2.0** | Google Maven / Maven Central | **CLEAR** |
| **Dropbear SSH (`2024.86`)**, **BlueALSA (`v4.0.0`)**, **`libopus` (`1.5.2`)**, **OpenSSL 3**, **`iw`** | **MIT** / **BSD-3-Clause** / **Apache-2.0** / **ISC** | Upstream masing-masing | **CLEAR** |
| **microWakeWord & TensorFlow Lite C (`2.17.1`)** | **Apache-2.0** | `kahrendt/microWakeWord`, TensorFlow Lite | **CLEAR** (verifikasi NOTICE Apache-2.0) |
| **API & Stream Publik Pihak Ketiga (URL metadata saja)** | Open-Meteo (**CC-BY 4.0** non-komersial), MP3Quran.net / `qurango.net`, QuranicAudio.com, 23 Radio Indonesia, Xiaozhi/Tenclass | Diakses on-demand oleh speaker pengguna | Wajib cantumkan atribusi Open-Meteo (CC-BY 4.0), MP3Quran.net, QuranicAudio.com |

---

## 3. Ringkasan Status Blocker Lisensi & Corresponding Source

Lihat tabel bukti lengkap di [CORRESPONDING-SOURCE-MANIFEST.md](CORRESPONDING-SOURCE-MANIFEST.md):
- **BLOCKER #3A (Audio Boot Pabrik Vendor):** **DITUTUP / RESOLVED** — `original_startup.pcm`, `b_bootUp.mp3`, dan `startup_chime_and_welcome.pcm` dihapus total (`0` byte di repo, riwayat Git, `clova-xiaozhi-v2`, dan `fresh121.gz`), diganti Genius Chimes sintetis original (MIT).
- **BLOCKER #3B (Rekaman Voice Prompt Pihak Ketiga / TTS):** **DITUTUP / RESOLVED** — Seluruh rekaman voice prompt pihak ketiga (`startup_welcome.pcm`, `actvoice/*.pcm`, `btvoice/*.pcm`, `opt/clova-wifi/voice/{0..9,start,retry,testing,saved,timeout,cancel}.wav`, `.welcome`, serta `opt/xiaozhi/sounds/{greet,goodbye}.raw`) dihapus total dari paket publik, biner, rootfs `fresh121.gz`, dan riwayat Git bersih, lalu diganti **Genius Chimes sintetis original (MIT)**. Audio azan offline (`azan_regular.ogg`, CC0 1.0) dan respons AI live tetap utuh 100%.
- **BLOCKER #3C (`clova-media-dec` / FFmpeg statis):** **DITUTUP / RESOLVED** — Dibangun ulang bersih dari tarball rilis resmi terpin **`ffmpeg-7.1.2.tar.xz`** (`SHA-256: 089bc60f...`, strict **LGPL-2.1-or-later**, `0` `--enable-gpl`, `0` `--enable-nonfree`, `0` host path, fitur 12 decoder/6 parser/8 demuxer setara penuh) memakai `scripts/build-clova-media-dec.sh`; tarball source + **LGPL-2.1 §6 Relink Kit** (`fftools/*.o` + `libav*.a` + `RELINK.sh`) + `licenses/LGPL-2.1` sudah dibundel.
- **BLOCKER #3D (Biner GPL/LGPL di `firmware/` & `drivers/`):** **100% DITUTUP & DIBUNDEL (OFFLINE PROVEN)** — Seluruh komponen GPL/LGPL/pihak ketiga kini memiliki sumber upstream terverifikasi SHA-256 atau rebuild bersih yang reprodusibel: `drivers/zadig-2.9.exe` (`libwdi-1.5.1.tar.gz`), `vmlinuz-6.12.32-current-meson64` + 4 `.ko` Armbian `25.5.1` (`linux-6.12.32.tar.xz` + `armbian-build-v25.5.1.tar.gz` + `.config`), 3 `.ko` `initrd` (`meson_nand.ko`, `ubi.ko`, `ubifs.ko` terbukti matematis 100% vanilla `linux-6.12.32.tar.xz` via exact MD4 `srcversion` + `.rodata`/ECC/relocation identity), `clova-128m-final.dtb` (dikompilasi ulang dari sumber preferred `firmware-src/clova-128m-final.dts`, `0` mismatch pada 30 node hardware kritis), `30/30` ELF userspace `initrd` Alpine 3.21 `aarch64`, `9/9` paket Alpine 3.21 `armv7`, `49/49` ELF Debian 12 `bookworm` `arm64` (`101/101` berkas `deb-src`), `xtables-legacy-multi` (`iptables 1.8.11` statis), `usr/bin/busybox` (`BusyBox 1.37.0` statis AArch64, `230/230` applet), `usr/sbin/iw` (`iw 6.9` + `libnl 3.11.0` statis AArch64), `pcm2opus`/`opus2pcm` (MIT + `opus 1.5.2` statis AArch64), dan `bt-src/brcm_hci_attach.go`. Menunggu verifikasi RAM-Boot Read-Only & uji fisik Clova2 sebelum publikasi. Rincian lengkap di [CORRESPONDING-SOURCE-MANIFEST.md](CORRESPONDING-SOURCE-MANIFEST.md).
