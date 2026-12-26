# Panduan Instalasi, Update, Backup, Rollback & Pairing — Clova Genius v1.5.1 Public Edition

## 1. Persiapan & Verifikasi Integritas Paket

### Isi Folder Paket
- `ClovaGenius-v1.5.1-Public-Installer.exe` — Windows 10/11 64-bit GUI Installer.
- `ClovaGenius-v1.5.1-Public-Installer.exe.sha256` — Checksum SHA-256 installer.
- `firmware/` — Kernel, initrd installer (bersih tanpa kredensial Wi-Fi), DTB, base image/delta, serta overlay `firmware/hybrid-stage7/` (`clova-xiaozhi-v2`, `clova-web-rust`, `clova-yt-rust`, `clova-media-dec`, `clova_bt_eq.so`, `ca-certificates.crt`, `azan_regular.ogg`, `clova-release-hybrid`, `hybrid-manifest.json`).
- `android/ClovaGenius-v1.5.1-Public.apk` — Aplikasi Android Controller v1.5.1.
- `drivers/zadig-2.9.exe` — Driver USB WinUSB (hanya diperlukan jika PC belum mengenali mode USB Burn).
- `docs/API-ANDROID-V1.md`, `AZAN_AUDIO_LICENSE.txt`, `SHA256SUMS.txt`, serta dokumen rilis & keamanan.

### Verifikasi Checksum (Disarankan)
Jalankan PowerShell di folder paket sebelum memulai:
```powershell
Get-FileHash .\ClovaGenius-v1.5.1-Public-Installer.exe -Algorithm SHA256
Get-Content .\ClovaGenius-v1.5.1-Public-Installer.exe.sha256
```

---

## 2. Langkah Wajib Pertama: Full Backup

**Selalu buat Full Backup sebelum Fresh Install atau Universal Update.**
1. Hubungkan speaker Clova ON+ ke PC via kabel USB dalam mode USB Burn / installer boot.
2. Jika perangkat belum terdeteksi di Windows, pasang driver **WinUSB** memakai `drivers\zadig-2.9.exe`.
3. Jalankan `ClovaGenius-v1.5.1-Public-Installer.exe` sebagai **Administrator**.
4. Pilih mode **Full Backup** dan simpan hasilnya di folder yang aman (jangan hapus folder backup; folder ini berisi partisi identitas unik perangkat dan data pabrik/sebelumnya untuk pemulihan darurat).

---

## 3. Opsi A — Universal Update (Upgrade Tanpa Hapus Data)

Gunakan mode ini jika speaker sudah menjalankan Clova Genius versi sebelumnya (v1.5.0 / v1.4.0 / v1.3.x / RC7.2):
- Mempertahankan seluruh data pengguna di `/etc/xiaozhi/`:
  - Wi-Fi & konfigurasi backend (`config.json`)
  - Token pairing Android (`api-auth.json`) & sertifikat TLS unik perangkat (`local-api-tls.crt` / `local-api-tls.key`)
  - Playlist, favorit, riwayat (`library.json`), EQ (`audio-state.json` / `eq.json`), volume, jadwal alarm/timer (`schedules.json`), lokasi cuaca (`location.json`), konfigurasi salat & Al-Qur'an.
- Installer otomatis melakukan verifikasi SHA-256, validasi ELF64 ARM64, validasi bundle CA (ISRG Root X1/X2), dan audit ruang UBIFS/LEB sebelum commit atomik.

**Langkah:**
1. Pastikan **Full Backup** sudah tersimpan.
2. Pilih **Universal Update** pada GUI Installer.
3. Tunggu proses staging, verifikasi hash, audit ruang NAND, dan commit selesai.
4. Perangkat reboot otomatis ke **Clova Genius v1.5.1 Public Edition**.

---

## 4. Opsi B — Fresh Install (Instalasi Bersih / Perangkat Factory)

Gunakan mode ini untuk perangkat baru/factory atau reset bersih:
1. Pastikan **Full Backup** sudah dibuat agar identitas unik hardware (`nv` / `mtd2`) tercadangkan.
2. Pilih **Fresh Install** di GUI Installer.
3. Masukkan konfigurasi pribadi Anda sendiri:
   - **SSID & Sandi Wi-Fi 2.4 GHz**
   - **Wake word** pilihan
   - *(Opsional)* URL backend Xiaozhi kustom (default: `https://api.tenclass.net/xiaozhi/ota/`) dan kunci SSH publik milik Anda sendiri bila ingin mengaktifkan akses SSH Maintenance.
4. Installer merakit image secara lokal, memverifikasi ABI & SHA-256, lalu memasang firmware secara aman.
5. Setelah boot pertama selesai, perangkat otomatis membangkitkan **sertifikat TLS ECDSA P-256 unik per perangkat**, memainkan **Genius Chime Startup**, dan siap diaktivasi di portal `https://xiaozhi.me` serta dipasangkan dengan Android Controller.

### Mengambil Kode Aktivasi, PIN Pairing, & Identitas Hotspot (Tanpa Voice Prompt)
Edisi Publik memakai **Genius Chimes** sintetis (bukan suara pembacaan digit) untuk seluruh notifikasi sistem, sementara respons AI Xiaozhi & audio azan offline tetap penuh. Seluruh kode perangkat dapat diperoleh tanpa voice prompt melalui 4 jalur:
1. **Setup Portal Offline (`http://192.168.4.1`, tanpa aplikasi Android & tanpa SSH)**:
   - Tahan tombol **Mute >= 5 detik** (LED oranye/kuning + chime Wi-Fi setup) -> hotspot terbuka **`Clova-Setup-xxxx`** muncul langsung di daftar Wi-Fi ponsel (tanpa password).
   - Hubungkan ponsel ke `Clova-Setup-xxxx` lalu buka browser ke **`http://192.168.4.1`**.
   - Kotak **"Info Perangkat & Kode (Offline)"** menampilkan `HotspotSSID`, `DeviceID`, sidik jari TLS singkat, dan **khusus saat sesi dipicu fisik (tahan tombol Mute >= 5 detik)** juga menampilkan **Kode Aktivasi Xiaozhi 6 digit**, **PIN Pairing 6 digit** aktif (bila sebelumnya menekan tombol `O >= 2 detik`), serta tombol eksplisit **"Buat PIN Pairing Android (5 menit)"** langsung di portal fisik. Setelah PIN dicatat, ketuk **Batal** (atau Simpan Wi-Fi) agar Clova kembali ke jaringan rumah—jendela PIN 5 menit otomatis dilanjutkan oleh `clova-xiaozhi-v2` sampai 1x pairing berhasil atau kedaluwarsa. Pada mode pemulihan otomatis putus Wi-Fi (tanpa tekan tombol Mute), kode sensitif dan tombol `/pair-pin` disembunyikan/ditolak (`403`); portal juga menolak IP LAN biasa (`403`) dan klien kedua (`423`).
2. **Windows Installer GUI**: Buka bagian **Cek Status & Aktivasi** (melalui USB atau LAN) -> klik **Salin Kode** untuk menyalin kode aktivasi Xiaozhi 6 digit langsung dari perangkat/OTA.
3. **Pairing Fisik Tombol O di Android Controller**: Tahan tombol **`O` >= 2 detik** hingga LED biru + *Pairing Ready Chime* (jendela 3 menit, sekali pakai), lalu pilih metode **Tombol O** di Android Controller (tidak perlu mengetik PIN).
4. **Tab Pengaturan Android Controller**: Setelah speaker terhubung di aplikasi Android, tab **Pengaturan** otomatis menampilkan **Kode Aktivasi Xiaozhi 6 digit** bila perangkat belum diaktivasi di `xiaozhi.me`.

### Panduan Cepat Nada Genius Chimes
- **Startup**: arpeggio 4 nada naik hangat (siap dipakai)
- **Pairing Ready / Aktivasi Menunggu**: 2 nada pendek naik (LED biru / menunggu aksi)
- **Sukses / Tersimpan**: 2 nada naik tegas
- **Gagal / Timeout / Batal**: 2 nada turun lembut
- **Bluetooth Aktif / Terhubung / Terputus / Keluar**: pola nada pendek berbeda per status (serupa perangkat Bluetooth umum)
- **Wake-Ack (Panggilan Suara)**: respons sapaan suara **live khas Xiaozhi** langsung dari server Xiaozhi pengguna (`listen/detect`), tanpa audio Dewi/vendor (fallback pip singkat bila server sunyi >2,5 detik)
- **Goodbye**: nada turun singkat lembut saat sesi selesai

---

## 5. Instalasi & Pairing Aplikasi Android Controller

### Instalasi APK
1. Salin `android\ClovaGenius-v1.5.1-Public.apk` ke ponsel Android (Android 7.0 / API 24 ke atas).
2. Pasang APK.
   - *Signing rilis:* `android\ClovaGenius-v1.5.1-Public.apk` sudah ditandatangani menggunakan release keystore permanen owner (`clova-genius`, `debuggable=false`). Pengguna yang sebelumnya memasang build debug perlu uninstall versi debug lama terlebih dahulu lalu lakukan pairing ulang sekali.

### Pairing Aman (TLS Pinning + Tombol O Fisik atau PIN 6 Digit)
1. Pastikan ponsel dan speaker Clova terhubung di jaringan Wi-Fi yang sama.
2. Pada speaker Clova, **tahan tombol `O` selama >= 2 detik** hingga **LED biru menyala** dan terdengar **Genius Chime Pairing Ready** (jendela pairing aktif 3 menit, sekali pakai).
3. Buka aplikasi **Clova Genius** -> tab **Perangkat**:
   - **Daftar Perangkat Tersimpan** berada paling atas (ketuk ikon pensil untuk mengganti nama lokal perangkat).
   - **Penemuan Perangkat (LAN)** berada di tengah. Ketuk **Pindai** lalu pilih speaker Anda.
   - Jika penemuan otomatis LAN timeout (lihat `KNOWN-ISSUES.md`), gunakan bagian **Pairing Manual (IP LAN)** di bagian bawah: masukkan alamat IP lokal speaker (mis. dari daftar DHCP router Anda) dan port default `18443`.
4. Pilih salah satu metode pairing pada dialog:
   - **Tombol O (Disarankan, tanpa ketik PIN)**: Pastikan jendela pairing LED biru sedang aktif pada speaker fisik, lalu ketuk **Hubungkan**. Speaker memverifikasi kecocokan `tls_sha256` sertifikat perangkat + jendela fisik 3 menit lalu menerbitkan token Bearer unik & mem-pin sertifikat TLS.
   - **PIN 6 Digit**: Masukkan PIN 6 digit yang tampil di Setup Portal `http://192.168.4.1` (atau status lokal). Aplikasi memverifikasi bukti kriptografi HMAC-SHA256 terikat ke sertifikat TLS speaker sebelum menyimpan token (`allowBackup="false"`).
   - **Token**: Untuk perangkat yang sudah memiliki token Bearer lokal.
5. Setelah berhasil, speaker membunyikan **Genius Chime Sukses** dan langsung menutup jendela pairing (single-use). Jika Anda memiliki lebih dari satu speaker, gunakan dropdown **Quick Switch** di header atas tab mana pun untuk berpindah perangkat secara terisolasi.

### Pengaturan Awal yang Disarankan di Android
- Buka tab **Smart Hub -> Cuaca**: cari dan simpan kota Anda (lokasi otomatis disinkronkan ke jadwal salat).
- Buka tab **Smart Hub -> Shalat**: pilih metode hisab (default Kemenag RI) dan aktifkan azan otomatis hanya pada waktu salat yang diinginkan (default **OFF**).
- Buka tab **Smart Hub -> Al-Quran**: pilih surah atau menu **Radio Al-Qur'an 24 Jam**.

---

## 6. Rollback / Pemulihan Darurat

Jika terjadi kendala setelah instalasi/update dan Anda ingin kembali ke kondisi sebelumnya:
1. Hubungkan speaker Clova ke PC via USB dalam mode boot installer.
2. Jalankan `ClovaGenius-v1.5.1-Public-Installer.exe` sebagai Administrator.
3. Pilih **Restore Firmware dari Backup**.
4. Pilih folder **Full Backup** milik unit perangkat yang sama (installer memvalidasi kecocokan identitas hardware perangkat sebelum memulihkan agar tidak salah menulis backup milik perangkat lain).
5. Tunggu proses verifikasi & pemulihan selesai, lalu reboot perangkat.
