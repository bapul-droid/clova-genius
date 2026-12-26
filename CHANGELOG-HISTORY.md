# Changelog History — Clova Genius

## v1.5.1.1 (2026-12-26) — Maintenance Hotfix
- Fixed Fresh Install compatibility with legacy Clova Genius firmware.
- Memperbaiki kegagalan `GAGAL BUKTI-GENIUS` pada 82% Fresh Install dari firmware Clova Genius lama (`v1.0`, `v1.2.1` dengan `.welcome` legacy `92887f5c...`, `RC8`/`RC8.1`, dan `v1.3.0-hybrid` pra-`CLOVA_STAGE`).
- Memperketat guard `isValidGeniusHybridClient()` dengan verifikasi struktur segmen `PT_LOAD` ELF64 AArch64 dan penanda biner runtime Go Clova Genius agar firmware asing yang hanya menyerupai metadata tetap ditolak.
- Runtime Fola, audio, APK, dan seluruh 59 berkas payload firmware dipertahankan identik byte-for-byte dengan golden freeze `405f808`.
- **Status Pengujian:** Hotfix `v1.5.1.1` telah lulus seluruh regression test otomatis (`go vet` & `go test -count=1 ./...`) untuk baseline lama dan guard keamanan, tetapi **belum diuji fisik ulang** atas keputusan owner (payload runtime/firmware identik 100% dengan `v1.5.1` yang telah lulus uji fisik).
- **Catatan Pengguna:** Pengguna **v1.5.1** yang sudah berhasil instalasi **tidak perlu update ulang**.

---

## v1.5.1-fola (2026-12-26) — New Year Edition: Genius Voice Fola
**Status Teknis:** `FINAL — ALL TESTS PASS` | **Status Distribusi:** `INTERNAL_LAB_ONLY_PENDING_LICENSE_AUDIT`

- **Integrasi Genius Voice Fola (Gemini 3.8 Flash TTS, tier gratis):**
  - Menambahkan 24 klip audio Fola Bahasa Indonesia (8 sistem/Bluetooth/aktivasi/pairing, 6 Wi-Fi provisioning, 10 angka `0–9`) dari 3 master WAV asli tanpa menghilangkan SynthID.
  - Memulihkan pembacaan PIN pairing Android 6 digit offline melalui tahan Tombol O ≥ 2 detik (dibacakan 2x + konfirmasi `pair_success`), dengan portal AP `http://192.168.4.1` tetap tersedia.
  - Mengaktifkan pembacaan 4 digit terakhir SSID hotspot `Clova-Setup-XXXX` saat Wi-Fi provisioning fisik.
  - Mempertahankan Xiaozhi live TTS untuk wake acknowledgement dan self-tools tanpa suara ganda, serta standby chime (`chimeGoodbyePCM()`).
- **Audio Level Balancing (Disetujui Owner pada Uji Fisik):**
  - Upgrading pipeline `process_fola_voice.py` ke ITU-R BS.1770-4 K-weighted integrated LUFS + soft-knee limiter (0 clipping): embedded runtime `-14.0 LUFS` (`-1.0 dBFS` peak), Wi-Fi AP WAV `-20.0 LUFS` (`-3.0 dBFS` peak).
  - Menambahkan `wifiVoiceVolumeScale()` pada `cmd/clova-wifi/radio.go` yang membaca `/etc/xiaozhi/volume` secara read-only agar volume Fola di mode Wi-Fi AP setara (`0.0 dB`) dengan notifikasi runtime dan percakapan Xiaozhi.
- **Installer Windows x64 (`1.5.1-fola`) & Optimasi Staging 4 Gelombang:**
  - Berbasis penuh pada Public Rev4 (`99c47da`) dengan seluruh perbaikan BusyBox 1.37.0, Fresh Install, Universal Update, dan proteksi ECC historis.
  - Memecah staging Universal Update menjadi 4 gelombang atomik (`wifi-voice` → `core-runtime` → `wifi-binary` → `helpers-release`) tanpa mengurangi kualitas audio, menurunkan puncak staging dari `13,020 KiB` ke `11,656 KiB` sambil mempertahankan floor UBIFS GC + overhead ≥ `3,720–3,844 KiB` (30–31 LEB).
  - Mempertahankan 100% konfigurasi pengguna `/etc/xiaozhi/*` lintas update (Wi-Fi, identitas, TLS, pairing, playlist, volume, wake word).
- **Verifikasi Fisik (Clova #2, 26 Desember 2026):**
  - Lulus RAM-only (9 poin uji + balancing `+2 dB`), **Universal Update**, **Fresh Install**, dan **Cold Boot**.

---

## v1.5.1-public Rev4 (`99c47da`, 2026-12-25) — Public Edition Fallback Baseline
- BusyBox 1.37.0 full `modprobe`/`insmod` (`MODPROBE_SMALL=n`, `UTMP=n`), regression tests, Genius Chimes sintetis original (MIT, bebas aset vendor/TTS pihak ketiga).
- Lulus Fresh Install dan Cold Boot fisik Clova #2. Dipertahankan utuh tanpa modifikasi sebagai fallback rilis publik tanpa aset Fola.

---

## v1.5.0-hybrid-private (`69506e5` / `def5605`, 2026-12-23) — Hybrid Standalone Private Edition
- Standalone Local-First (Cuaca Open-Meteo, Alarm/Timer/Pengingat, Al-Qur'an 114 surah + Radio 24 jam, Jadwal Salat & Azan CC0 offline, Web Intelligence Rust, YouTube Rust, BT Speaker + EQ LADSPA, Android Controller HTTPS TLS pinning).
- Menggunakan aset suara Dewi (Private Edition internal). Dipertahankan utuh sebagai arsip Private.

---

## v1.4.0 & v1.2.1 Universal RC8.1 (2026-12-22)
- Universal Installer Windows x64 dengan backup penuh ECC + RAW+OOB, multi-wave UBIFS staging, validasi microWakeWord, dan proteksi rollback.
