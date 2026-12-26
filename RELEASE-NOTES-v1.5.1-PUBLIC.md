# Release Notes — Clova Genius v1.5.1 Public Edition (Kandidat Tahun Baru)

Tanggal Kandidat: 25 Desember 2026
Cabang Staging Lokal: `public/v1.5.1-newyear-candidate` (Clean Export, 0 remote, belum diunggah)

> **Catatan Pra-Rilis:** Ini adalah **Kandidat Rilis (Release Candidate Staging)** yang disiapkan untuk uji fisik perangkat dan persetujuan owner. Belum dirilis secara publik sebelum seluruh item pada bagian **Blocker Pra-Publikasi** di [SECURITY-GATE-REPORT-REDACTED.md](SECURITY-GATE-REPORT-REDACTED.md) diselesaikan.

## Apa yang Baru di v1.5.1 Public Edition

### 1. Pengalaman Multi-Perangkat Android yang Diperbarui
- **Susunan Layar Perangkat Baru**: Perangkat Tersimpan tampil paling atas, diikuti Penemuan LAN (mDNS/UDP) di tengah, dan form Pairing Manual IP di bagian bawah (tanpa IP hardcoded; pengguna memasukkan IP speaker masing-masing).
- **Rename Lokal per Device ID**: Nama tampilan tiap speaker dapat diubah secara lokal di aplikasi Android tanpa mengubah konfigurasi speaker.
- **Quick Switch Header di Semua Tab**: Beralih antar speaker dengan cepat dari tab mana pun disertai isolasi ketat token, TLS pin, dan state (antrean, media, cuaca, alarm, jadwal salat, Al-Qur'an) dengan proteksi race-condition (`deviceSwitchGen`).

### 2. Pemutar Media, Antrean, & Smart Hub
- **Volume & EQ Satu Baris**: Kontrol volume dan pilihan preset EQ di layar Pemutar kini terbaca rapi dalam satu baris.
- **Drag-and-Drop Reorder Antrean**: Urutkan ulang antrean langsung dengan drag handle (`POST /api/v1/queue/reorder`), persisten di speaker **tanpa memutus lagu/stream yang sedang aktif**.
- **Label Tab Lengkap**: Tab Smart Hub menampilkan label penuh **`Al-Quran`** dan **`Shalat`**.
- **Riwayat Terdeduplikasi Urut Terbaru**: Riwayat pemutaran di speaker maupun Android otomatis menggabungkan duplikat dengan entri terbaru di paling atas **tanpa menghapus atau mengubah Favorit asli**.
- **Default Lokasi Netral**: Lokasi bawaan cuaca/jadwal salat diatur ke **Jakarta** dan sepenuhnya dapat diubah pengguna melalui suara maupun Android Controller.

### 3. Radio Al-Qur'an 24 Jam
- **9 Stasiun Legal Publik (MP3Quran.net / `qurango.net`)**: Multi Qari, Mishary Rashid Alafasy, Abdul Basit (Murattal & Mujawwad), Maher Al-Muaiqly, Saad Al-Ghamdi, Mahmoud Khalil Al-Husary, Mohammed Siddiq Al-Minshawi, dan Tarateel — seluruh stream diverifikasi aktif HTTP 200 `audio/mpeg`.
- **Akses Suara & Aplikasi**: Mendukung perintah suara MCP (`self.quran.play_radio`, `self.quran.control`, serta fallback dari `self.media.play_radio`), API lokal (`GET /api/v1/quran/radios`, `POST /api/v1/quran/radio/play`), dan menu khusus di tab **Al-Quran**.
- **Efisien Tanpa Daemon Baru**: Menggunakan ulang decoder media existing (`clova-media-dec`) dengan `+0 B` tambahan ukuran binary runtime dibanding v1.5.0.

### 4. Fondasi Fitur v1.5.0 yang Tetap Lengkap (100% Parity)
- Weather Intelligence mandiri (`clova-web-rust` + Open-Meteo), Alarm/Timer/Pengingat lokal persisten offline, Katalog 114 Surah Al-Qur'an multi-qari, Jadwal Salat lokal 6 metode (default Kemenag RI) + Azan offline tunggal (`azan_regular.ogg`, auto-azan default OFF), Audio Studio EQ 5-band + Bluetooth LADSPA, serta Windows GUI Installer lengkap (Backup, Fresh Install, Universal Update, Restore/Rollback).

### 5. Genius Chimes Sintetis Original & Pembersihan Edisi Publik
- **Genius Chimes (100% Sintetis Original, MIT)**: Seluruh prompt sistem pada Edisi Publik menggunakan 10 nada harmonik pendek yang berbeda (startup, pairing ready, sukses, gagal, Bluetooth aktif/terhubung/terputus/keluar, wake-ack, goodbye, serta Wi-Fi provisioning) — **0 byte audio vendor dan 0 byte rekaman voice prompt pihak ketiga** di repo, biner, rootfs `fresh121.gz`, maupun riwayat Git (`fresh121.gz` juga lebih hemat `5,46 MB`). Audio azan offline (`azan_regular.ogg`, CC0 1.0) dan respons AI Xiaozhi tetap utuh 100%.
- **Zero-Lockout Access (Tanpa Voice Prompt)**: Kode aktivasi Xiaozhi 6 digit, PIN pairing 6 digit, dan identitas hotspot `Clova-Setup-xxxx` tersedia penuh di **Setup Portal offline `http://192.168.4.1`** (tanpa aplikasi/SSH), **pairing fisik Tombol O** di Android Controller, tab **Pengaturan** Android (`pending_activation_code`), dan **Windows Installer** ("Cek Status & Aktivasi").
- **Pembersihan & Pengerasan Edisi Publik**:
  - Ekspor bersih pada riwayat Git baru (`0` riwayat lab privat, `0` skrip deploy pribadi, `0` log/backup pribadi, `0` blob audio vendor/TTS pihak ketiga).
  - Pembersihan `etc/wpa_supplicant/wpa.conf` sisa dari `initrd-clova-installer.cpio.gz` (`0` kredensial Wi-Fi tersisa).
  - Build ulang `clova-web-rust` & `clova-yt-rust` dengan `--remap-path-prefix` (`0` path host pribadi di seluruh biner).
  - Penghapusan seluruh IP/MAC pribadi hardcoded di aplikasi Android, test, dan konfigurasi default.

## Ringkasan Pengujian Terotomatisasi (Kandidat Public)
- Go Runtime (`runtime-src`): `go test -race -count=1 ./...` -> **PASS** (4/4 package, 0 data race).
- Rust Web Intelligence (`web-intel-rust`): `cargo test --offline` -> **10/10 PASS**.
- Windows Installer (`installer/windows-installer`): `go test -count=1 ./...` (9/9 package) & `GOOS=windows GOARCH=amd64 go vet ./...` -> **PASS**.
- Android Controller (`android-app`): Gradle `testDebugUnitTest assembleDebug lintVitalRelease assembleRelease` -> **PASS**.
- Verifikasi integritas paket: seluruh berkas tercatat dan terverifikasi di `SHA256SUMS.txt`.
