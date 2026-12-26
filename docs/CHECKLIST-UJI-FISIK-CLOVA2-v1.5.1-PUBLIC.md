# Checklist Uji Fisik Clova2 — Clova Genius v1.5.1 Public Edition

Tanggal: 25 Desember 2026
Target Uji: **Clova2 (Clova ON+ `Amlogic A113X`, 128 MiB RAM/NAND)** — *JANGAN uji di Clova1 produksi / jangan sentuh Private `def5605`.*
Status Pra-Uji: **BELUM DIUJI FISIK** (centang `[x]` beserta catatan log/bukti pada tiap item saat uji nyata).

---

## 0. Persiapan, Uji RAM-Boot Read-Only & Verifikasi Integritas Paket (PC Windows)
- [ ] Verifikasi seluruh checksum di `D:\Clova-Installer-Test\Public-v1.5.1-NewYear-Candidate\SHA256SUMS.txt` (`0` mismatch).
- [x] APK release `android\ClovaGenius-v1.5.1-Public.apk` sudah ditandatangani lokal oleh owner (`clova-genius`, RSA 4096, v2=true, `debuggable=false`, SHA-256 `3b931132ca1398925611028ce83a53c33a590400bb009949a5f3e0f1d7e4f3e2`). *(Hanya perlu jalankan ulang `Sign-PublicReleaseAPK.ps1` bila APK dibangun ulang di masa depan.)*
- [ ] **WAJIB SEBELUM TULIS NAND**: Jalankan prosedur **RAM-Boot Read-Only** di [CHECKLIST-RAMBOOT-READONLY-CLOVA2.md](CHECKLIST-RAMBOOT-READONLY-CLOVA2.md) untuk memverifikasi `clova-128m-final.dtb` hasil rebuild, ECC NAND read-only, serta biner statis AArch64 (`busybox`, `iw`, `pcm2opus`, `opus2pcm`, `xtables-legacy-multi`, `clova-media-dec`) di DRAM tanpa menulis ke NAND.
- [ ] **WAJIB**: Jalankan **Full Backup** Clova2 menggunakan `ClovaGenius-v1.5.1-Public-Installer.exe` dan simpan folder backup di lokasi aman (catat ukuran & hasil audit ECC NAND `mtd0..mtd3`).

---

## 1. Multi-Wave Universal Update & Ruang UBIFS (Termasuk Kasus Free ~15,4 MiB)
- [ ] Catat ruang kosong awal `mtd1` (`df -k /mnt/sys` / baris log `UPDATE-CAPACITY tersedia=... KiB`).
- [ ] Jalankan **Universal Update** dari firmware sebelumnya ke **v1.5.1 Public**:
  - [ ] **Wave 1 (`audio-wifi`)**: `UPDATE-WAVECAPACITY` & `UPDATE-POSTCAPACITY` (> `3,720 KiB`), `clova-wifi` + 6 WAV Genius Chimes + `greet.raw`/`goodbye.raw` terpasang, dan `opt/clova-wifi/voice/{0..9}.wav` Dewi lama bersih terhapus pasca-commit.
  - [ ] **Wave 2 (`core-runtime`)**: `clova-xiaozhi-v2` terpasang, `UPDATE-POSTCAPACITY` > `3,720 KiB`.
  - [ ] **Wave 3 (`helpers-release`)**: `clova-yt-rust`, `clova-media-dec` (FFmpeg 7.1.2), `clova-web-rust`, `clova_bt_eq.so`, `ca-certificates.crt`, `azan_regular.ogg`, dan `etc/clova-release` (`1.5.1-public`) terpasang terakhir.
- [ ] Pastikan seluruh data pengguna di `/etc/xiaozhi/*` **100% utuh** setelah reboot:
  - [ ] Wi-Fi tersambung otomatis tanpa setup ulang.
  - [ ] Aktivasi Xiaozhi tetap aktif (tidak minta aktivasi ulang).
  - [ ] Token pairing Android, sertifikat TLS unik perangkat, playlist, favorit, riwayat, alarm/timer, EQ, dan lokasi cuaca/salat tetap utuh.
- [ ] Cek ruang kosong UBIFS akhir sesudah reboot (`df -h /`).

---

## 2. Recovery Lintas Wave & Rollback Darurat
- [ ] *(Simulasi terkontrol di lab Clova2)* Uji ketahanan lintas-wave:
  - [ ] Pastikan bila update terputus sebelum Wave 3 selesai, `etc/clova-release` masih menunjuk versi lama -> speaker tetap boot normal, dan menjalankan ulang **Universal Update** memulihkan & menuntaskan update ke `1.5.1-public` tanpa error `UPDATE-UPTODATE` palsu.
  - [ ] Pastikan direktori `.update121` bersih setelah selesai (dan jika ada `.update121` sisa dari kegagalan sebelumnya, installer menolak aman dengan `UPDATE-STALE` tanpa menimpa checkpoint).
- [ ] Verifikasi kesiapan **Restore Firmware dari Backup** (cek validasi kecocokan identitas unit/MAC dari folder Full Backup langkah 0).

---

## 3. Konsistensi Genius Chimes & Pembersihan Audio Dewi
- [ ] Booting selesai -> terdengar **Genius Chime Startup** (arpeggio 4 nada naik hangat, volume aman, 0 clipping, 0 suara Dewi/vendor).
- [ ] Wake word (`Alexa` / `Hey Jarvis`) -> speaker mengirim `listen/detect` (`"Halo Xiaozhi"`) dan memutar **respons sapaan suara live khas Xiaozhi** (suara server Xiaozhi pengguna sendiri, 0 Dewi/vendor), lalu otomatis masuk `LISTENING` untuk perintah suara berikutnya. (Jika server sunyi >2.5s -> fallback pip singkat ke `LISTENING` tanpa hang.)
- [ ] Tekan/tahan tombol **BT (0.5s)**:
  - [ ] Masuk Bluetooth -> terdengar **Chime BT Aktif** (tanpa suara Dewi), ponsel terhubung -> **Chime BT Terhubung**, putus -> **Chime BT Terputus**, keluar -> **Chime BT Keluar**.
  - [ ] Audio musik via Bluetooth + LADSPA EQ 5-band terdengar normal tanpa distorsi.
- [ ] Pastikan tidak ada lagi suara Dewi keluar di startup, BT, pairing, maupun Wi-Fi setup.

---

## 4. Pengujian Decoder Baru `clova-media-dec` (FFmpeg 7.1.2 LGPL-2.1+)
- [ ] **YouTube on-demand** (lewat suara MCP & aplikasi Android): putar 2+ lagu berbeda (AAC/M4A dan Opus/WebM) -> audio jernih 48 kHz stereo, tidak putus-putus, CPU & RAM stabil (`MemAvailable` sehat).
- [ ] **Radio Indonesia** (23 stasiun — MP3/ICY & HLS AAC): putar minimal 1 stream MP3 dan 1 stream HLS -> metadata ICY terbaca, audio stabil > 3 menit.
- [ ] **Radio Al-Qur'an 24 Jam** (MP3Quran.net via suara MCP `self.quran.play_radio` & tab Android **Al-Quran**): putar minimal 2 stasiun -> audio mulus, ganti stasiun cepat tanpa zombie `clova-media-dec`.
- [ ] **Al-Qur'an 114 Surah** (QuranicAudio.com): putar 1 surah -> sukses.
- [ ] **Azan Offline (`azan_regular.ogg`, OGG Opus)**: uji pemutaran azan lokal -> audio jernih, volume independen bekerja, media aktif otomatis pause lalu resume sesudah azan selesai.
- [ ] **Barge-in & Stop**: tekan tombol `O` atau beri perintah stop saat playback -> proses `clova-media-dec` langsung berhenti bersih (`0` proses yatim).

---

## 5. Wi-Fi Provisioning & Audit Keamanan Portal AP Terbuka (`192.168.4.1`) + LAN
- [ ] **Mode Auto-Fallback (tanpa tekan tombol Mute)**:
  - [ ] Matikan Wi-Fi router sementara > 60 detik hingga AP `Clova-Setup-xxxx` muncul otomatis.
  - [ ] Buka `http://192.168.4.1` dari HP -> pastikan **Kode Aktivasi Xiaozhi & PIN Pairing TIDAK TAMPIL** (hanya form Wi-Fi + info non-rahasia + petunjuk tahan Mute 5 detik).
- [ ] **Mode Sesi Provisioning Fisik (tahan tombol Mute >= 5 detik)**:
  - [ ] Terdengar **Genius Chime Wi-Fi Start** (bukan Dewi) + LED berkedip biru.
  - [ ] Sambungkan HP #1 ke hotspot terbuka `Clova-Setup-xxxx` -> buka `http://192.168.4.1`:
    - [ ] Kotak info menampilkan `HotspotSSID`, `DeviceID`, `TLS SHA-256`, dan (bila belum aktivasi) **Kode Aktivasi Xiaozhi 6 digit**.
    - [ ] Jika sebelumnya menahan `O >= 2s`, PIN aktif otomatis tampil & diperpanjang 5 menit; atau klik tombol **"Buat PIN Pairing Android (5 menit)"** langsung di portal fisik -> PIN 6 digit tampil.
    - [ ] Pada mode auto-fallback (`Mute` tidak ditahan), tombol `/pair-pin` **tidak tampil** dan `POST /pair-pin` ditolak **`403`**.
    - [ ] Setelah klik **Batal** (atau Simpan Wi-Fi), Clova kembali ke LAN & `clova-xiaozhi-v2` otomatis memulihkan jendela PIN 5 menit tersebut hingga 1x pairing berhasil atau kedaluwarsa.
  - [ ] Coba akses dari HP #2 (jika sempat terhubung) -> ditolak `423 Locked` (atau ditolak `max_num_sta=1`).
  - [ ] Ubah/simpan Wi-Fi (atau klik Batal) -> terdengar chime `saved`/`cancel`, AP mati total, speaker kembali ke LAN.
- [ ] **Mode Perintah Suara `self.system.reconfigure_wifi` (opsional uji)**:
  - [ ] Ucapkan perintah ganti Wi-Fi ke Xiaozhi -> pastikan Xiaozhi menyelesaikan respons suara konfirmasi penuh **sebelum** Wi-Fi terputus (0 audio ganda / tanpa chime start redundan), dan portal AP yang muncul **TIDAK** menampilkan PIN/Kode Aktivasi maupun tombol `/pair-pin` (`physicalSession=false`).
- [ ] **Isolasi LAN Biasa**:
  - [ ] Saat speaker di LAN normal, pastikan port `80` (`192.168.4.1`) tidak aktif.
  - [ ] Pastikan `GET https://<IP-Clova>:18443/api/v1/auth/info` dari LAN ditolak **`403 Forbidden`**.
  - [ ] Pastikan `POST /api/v1/auth/pair-window` dan `POST /api/v1/auth/rotate-pin` dari klien LAN terautentikasi **TIDAK** menyertakan field `pair_pin` pada respons JSON.

---

## 6. Aplikasi Android Release (Bertanda Tangan Owner — `versionCode=6`) & Pairing Aman
- [ ] Re-sign `android\ClovaGenius-v1.5.1-Public-unsigned-release.apk` (`versionCode=6`, `com.clovagenius.app`) memakai keystore owner yang sama (`Sign-PublicReleaseAPK.ps1`), lalu pasang **in-place update** di atas `versionCode=5` tanpa perlu uninstall (backup signed `vc5` `3b931132...` tetap tersimpan terpisah).
- [ ] **Verifikasi UI Layar Perangkat (Layar Kecil + Keyboard IME)**:
  - [ ] Kartu atas **"Penemuan LAN Clova"** & tombol **"Pindai LAN"** tampil penuh tanpa terpotong di layar kecil; perangkat hasil pindai (`.30` hybrid & `.31` public) menjadi jalur pairing utama.
  - [ ] Bagian **"Lanjutan: Pairing Manual (IP LAN)"** tertutup (*collapsed*) secara default; saat dibuka dan kolom IP/Port difokuskan, keyboard numerik IP (`Decimal`/`Number`) **tidak menutupi kolom input** dan form otomatis bergulir ke area terlihat (*IME insets + BringIntoView*).
  - [ ] Dialog pairing (terutama saat mengetik PIN 6 digit) dapat di-scroll dan tidak tertutup keyboard.
- [ ] **Pairing Mode Tombol O (Physical Confirm)**:
  - [ ] Tahan tombol `O >= 2s` di Clova2 -> LED biru + **Genius Chime Pairing Ready**.
  - [ ] Di Android tab **Perangkat**, ketuk **Pairing** pada kartu hasil pindai LAN -> pilih **Tombol O** -> pairing sukses, terdengar **Genius Chime Sukses**, LED kembali standby, jendela pairing langsung tertutup (single-use; percobaan kedua ditolak `403`).
- [ ] **Pairing Mode PIN 6-Digit Offline (via AP Fisik)**:
  - [ ] Tahan `Mute >= 5s` -> sambungkan ke `Clova-Setup-xxxx` -> `http://192.168.4.1` -> klik **"Buat PIN Pairing Android (5 menit)"** -> catat PIN -> klik **Batal** -> kembali ke LAN -> di Android pilih **PIN 6 Digit** -> verifikasi HMAC-SHA256 channel-bound berhasil & sertifikat TLS ter-pin ketat.
- [ ] **Verifikasi UI v1.5.1**:
  - [ ] Rename lokal per device ID tersimpan.
  - [ ] Quick Switch Header di semua tab mengisolasi state/token/TLS bila >1 speaker terdaftar.
  - [ ] Volume & EQ terbaca rapi 1 baris; Assistant Gain berlabel *"Assistant Gain (Xiaozhi & Chime)"* (0 referensi Dewi).
  - [ ] Reorder antrean drag-and-drop persisten **tanpa memutus lagu yang sedang diputar**.
  - [ ] Label tab **`Al-Quran`** (termasuk Radio Al-Qur'an 24 Jam) dan **`Shalat`** tampil lengkap; riwayat terdeduplikasi urut terbaru tanpa menghapus Favorit asli.
  - [ ] Tab **Pengaturan** menampilkan `pendingActivationCode` jika speaker dalam kondisi belum diaktivasi di `xiaozhi.me`.

---

## 7. Keputusan Gate Uji Fisik Clova2
- **Hasil Keseluruhan**: `[ ] PASS` / `[ ] FAIL (catat temuan di bawah)`
- **Catatan Temuan & Log**:
  - `...`
