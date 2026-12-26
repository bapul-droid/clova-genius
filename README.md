# Clova Genius v1.5.1 — New Year Edition (Genius Voice Fola)

## Maintenance Hotfix v1.5.1.1 (2026-12-26)
- **Perubahan:** Fixed Fresh Install compatibility with legacy Clova Genius firmware (`v1.0`, `v1.2.1` dengan `.welcome` legacy, `RC8`/`RC8.1`, `v1.3.0-hybrid`), disertai penguatan guard `PT_LOAD` ELF64 AArch64 + penanda runtime Go Clova Genius agar firmware asing tetap ditolak.
- **Payload Identik:** Runtime Fola, audio, APK, proteksi NAND/ECC, dan seluruh 59 berkas payload firmware tetap identik byte-for-byte dengan `v1.5.1` (`405f808`); hanya installer Windows x64 (`ClovaGenius-v1.5.1-Fola-Installer.exe`) yang diperbarui.
- **Status Pengujian:** Hotfix `v1.5.1.1` telah lulus seluruh regression test otomatis untuk seluruh baseline lama dan guard keamanan, tetapi **belum diuji fisik ulang**.
- **Pengguna v1.5.1 Existing:** Pengguna `v1.5.1` yang sudah berhasil instalasi **tidak perlu update ulang**.

> **Status Rilis:** **FINAL — ALL TESTS PASS** (`v1.5.1`, 26 Desember 2026)  
> **Catatan Lisensi Audio Fola:** Aset notifikasi suara Bahasa Indonesia **Genius Voice Fola** dihasilkan menggunakan Google AI Studio (Gemini 3.8 Flash TTS, suara bawaan `Fola`, tier gratis). Proyek ini **tidak mengklaim lisensi MIT, CC0, atau hak redistribusi open-source** atas berkas audio Fola; ketidakpastian lisensi redistribusi dicatat secara transparan di [AUDIO_NOTICE.md](AUDIO_NOTICE.md) dan watermark SynthID dipertahankan utuh. Jalur fallback tanpa aset Fola (menggunakan **Genius Chimes** sintetis original berlisensi MIT) tetap dipertahankan pada basis **Public Rev4 (`99c47da`)**.

## Ringkasan

**Clova Genius v1.5.1 — New Year Edition** adalah firmware Local-First dan aplikasi pendamping Android untuk speaker pintar berbasis Clova ON+ (`Amlogic A113X` / `ARM64`) yang berjalan mandiri tanpa server privat, sekaligus tetap mendukung backend Xiaozhi (`api.tenclass.net` / `xiaozhi.me`) yang dikonfigurasi langsung oleh pengguna.

## Fitur Utama

- **Genius Voice Fola (Bahasa Indonesia Offline):** Notifikasi startup (`chime + Fola`), mode Bluetooth fisik, Wi-Fi provisioning fisik + pembacaan 4 digit terakhir SSID `Clova-Setup-XXXX`, pembacaan kode aktivasi 6 digit, dan pemulihan PIN pairing Android 6 digit offline (tahan Tombol O >= 2 detik, dibacakan 2x) dengan portal AP `http://192.168.4.1` tetap tersedia sebagai alternatif. Respons percakapan & self-tools tetap menggunakan suara live Xiaozhi tanpa suara ganda; standby tetap menggunakan chime.
- **Audio Level Balancing Terverifikasi:** Mastering ITU-R BS.1770-4 LUFS (0 clipping) dengan embedded runtime `-14.0 LUFS` (`-1.0 dBFS` peak) dan Wi-Fi AP WAV `-20.0 LUFS` (`-3.0 dBFS` peak) + dynamic scaling mengikuti `/etc/xiaozhi/volume`.
- **Smart Hub Local-First:** Web Intelligence (Rust, proteksi SSRF), YouTube on-demand (Rust), 23 stasiun Radio Indonesia, Bluetooth Speaker + EQ LADSPA, Cuaca (Open-Meteo), Alarm/Timer/Pengingat persisten, Al-Qur'an 114 surah + 9 Radio Al-Qur'an 24 jam (MP3Quran.net), serta Jadwal Salat & Azan offline (`azan_regular.ogg`, CC0 1.0, auto-azan default OFF).
- **Windows GUI Installer (`ClovaGenius-v1.5.1-Fola-Installer.exe`):** Berbasis Public Rev4 (`99c47da`) dengan BusyBox 1.37.0, Fresh Install, Universal Update 4 gelombang atomik (`wifi-voice` -> `core-runtime` -> `wifi-binary` -> `helpers-release`) + hardlink rollback & proteksi ECC historis, menjaga seluruh `/etc/xiaozhi/*` utuh lintas update.
- **Android Controller (`ClovaGenius-v1.5.1-Public.apk`, vc6 signed):** HTTPS/TLS 1.2+ wajib dengan SHA-256 certificate pinning per perangkat, pairing fisik Tombol O & PIN suara 6 digit.

## Dokumen Penting

- [FINAL-RELEASE-CHECKPOINT.md](FINAL-RELEASE-CHECKPOINT.md) — Laporan pengujian fisik 26 Desember 2026, checksum SHA-256 artefak final, dan audit kapasitas NAND.
- [CHANGELOG-HISTORY.md](CHANGELOG-HISTORY.md) — Riwayat perubahan lintas versi.
- [AUDIO_NOTICE.md](AUDIO_NOTICE.md) & [voice-lab/AUDIO_PROVENANCE_MANIFEST.json](voice-lab/AUDIO_PROVENANCE_MANIFEST.json) — Provenansi, SynthID, dan transparansi ketidakpastian lisensi audio Fola.
- [CORRESPONDING-SOURCE-MANIFEST.md](CORRESPONDING-SOURCE-MANIFEST.md) & [CORRESPONDING-SOURCE-OFFER.md](CORRESPONDING-SOURCE-OFFER.md) — Kepatuhan GPL/LGPL & corresponding source + relink kit.
- [SECURITY-GATE-REPORT-REDACTED.md](SECURITY-GATE-REPORT-REDACTED.md) & [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) — Audit keamanan & matriks lisensi pihak ketiga.
