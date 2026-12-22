# Clova Xiaozhi Edition v1.2.1 Universal RC6.1

## Clova Xiaozhi v1.2.1 Universal RC6.1

Prarilis Windows 10/11 x64 untuk Clova ON+ NL-S300KRL. Unduh ZIP Windows dan .sha256, lalu ekstrak ke folder baru. Label aplikasi adalah **Universal RC6.1 LAB (kandidat uji)**.

### Cara melaporkan masalah

1. Setelah proses berhenti, buka folder tempat ClovaXiaozhiInstaller.exe berada.
2. Buka **log.txt** dan periksa sesi terakhir. Jika folder tidak dapat ditulis, lihat lokasi pada panel log aplikasi. Lokasi cadangan adalah `%LOCALAPPDATA%\ClovaXiaozhiInstaller\log.txt`.
3. Kirim hanya log.txt kepada pengelola. Jangan sertakan backup, kunci, kode aktivasi atau tangkapan layar yang memuat identitas perangkat.

Aplikasi mencatat waktu, versi, mode operasi, tahap, persentase, status dan kode kesalahan yang dikenali. Teks SSH mentah dan isian pengguna tidak disalin. Tidak ada pengiriman otomatis. Riwayat disambung antar sesi. Saat aplikasi dibuka kembali, log di atas 512 KiB diarsipkan. Berkas log.txt milik aplikasi lain tidak ditimpa.

### Update Firmware

Kode UPDATE-SPACE menunjukkan ruang kosong dan ambang dalam KiB. UPDATE-DF berarti kapasitas tidak terbaca. UPDATE-FILE dan UPDATE-LINK menandai masalah struktur. UPDATE-HASH menandai perbedaan klien dengan checkpoint. UPDATE-STALE menandai sisa direktori pembaruan. Pertahankan checkpoint dan jangan menghapus direktori secara manual.

RC6.1 belum diuji secara fisik. Installer tetap dapat menulis NAND saat pemeriksaan lulus. Jangan menjalankan Update atau Fresh Install hanya untuk mendapatkan log. Log tidak mencakup kejadian sebelum versi ini digunakan. Pengguna yang sudah berhasil memakai RC6 tidak perlu memasang ulang firmware.


[Unduh RC6.1 dan checksum](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-universal-rc6.1) | [Halaman proyek](https://bapul-droid.github.io/clova-genius/)

**Windows 10/11 x64 | Universal RC6.1 LAB | kandidat rilis**

Satu installer untuk unit pabrik dan pengguna Xiaozhi. Periksa SHA256 ZIP sebelum ekstraksi. Simpan backup asli milik unit Anda di tempat terpisah.

[Panduan instalasi dan pemulihan](INSTALL.md) | [SSH Windows, Linux dan Termux](SSH.md) | [Panduan SSH mode USB](docs/SSH-GUIDE-ID.md) | [Tutorial Facebook](docs/TUTORIAL-FACEBOOK-ID.md) | [FAQ](FAQ.md) | [Changelog](CHANGELOG.md)

## Cakupan pengujian sebelumnya pada RC6

Tiga hasil SSH dan monitoring di bawah berasal dari pengujian versi sebelumnya.

| Bagian | Status |
|---|---|
| Configure SSH Access: tambah, ganti dan cabut kunci lewat USB | Lulus pengujian fisik |
| Autentikasi SSH: koneksi key-only dan verifikasi sidik jari host key | Lulus pengujian fisik |
| Monitoring realtime dan percakapan Xiaozhi | Lulus pengujian fisik |
| Fresh Install RC6 | Lulus pada satu unit split-usr (1.1939.33). Tester mengonfirmasi boot ulang, Wi-Fi, aktivasi, percakapan dan Bluetooth. |
| Regresi offline | Perakitan berhasil pada 1.2019.62, 1.2040.70 dan backup asli 1.1939.33. |
| Update Tier 4 dan Restore Firmware dari Backup | Belum diuji fisik pada RC6. |

Paket ini berstatus **kandidat uji**: jangan dipasang sebagai satu-satunya jalur pemulihan, dan simpan
backup unit Anda.

| Perangkat Anda | Pilihan dalam satu installer |
|---|---|
| Clova ON+ NL-S300KRL dengan firmware pabrik yang cocok | Fresh Install. Backup penuh, validasi identitas, perakitan lokal, wipe-first selektif dan ekstraksi langsung berjalan otomatis. Tidak perlu instal v1.0 atau v1.1. |
| Clova Xiaozhi v1.1 atau v1.2 yang kompatibel | Update Firmware Tier 4. Pertahankan konfigurasi, aktivasi dan pairing. |
| Sudah memakai v1.2.1 | Tidak perlu mengulang instalasi. |
| Hanya ingin menambah, mengganti atau mencabut kunci SSH | Configure SSH Access lewat USB. Tanpa reflash dan tanpa mengubah Wi-Fi, aktivasi atau berkas lain. Sudah lulus pengujian fisik. |
| Model berbeda atau pemeriksaan gagal | Hentikan proses dan simpan log yang sudah disamarkan. |

Ekstrak ZIP ke folder baru. Aplikasi utama adalah ClovaXiaozhiInstaller.exe. Jangan campur paket lain. Simpan backup di folder lokal terpisah untuk setiap unit.

## Pembaruan Universal RC8.1 (Kandidat Publik)
- **Perbaikan Double-Tap Tombol MIC**: Menekan tombol MIC dua kali berturut-turut saat playback media aktif kini langsung menghentikan playback media secara permanen tanpa mematikan mikrofon. Tekan tunggal tetap berfungsi untuk mute/unmute (tanpa latensi tambahan saat idle).
- **Web Intelligence Opsional (Default OFF)**: Dukungan on-device MCP `self.web.search` dan `self.web.read` melalui binary `clova-web-rust` (`optional-integrations/web-intel-rust/`). Secara bawaan fitur ini **NONAKTIF (`"web_intel_enabled": false`)** dan tidak pernah menjalankan subprocess selama tidak diaktifkan oleh pengguna.
- **Cara Mengaktifkan Web Intelligence**:
  1. Pasang binary `clova-web-rust-arm64` ke `/usr/local/bin/clova-web-rust` (`chmod 755`).
  2. Centang opsi **"Aktifkan Web Intelligence (opsional - bawaan OFF)"** pada GUI installer Windows (atau gunakan flag CLI `-enable-web-intel`, atau ubah `"web_intel_enabled": true` pada `/etc/xiaozhi/config.json`, atau set env `CLOVA_WEB_INTEL_ENABLED=1`).
