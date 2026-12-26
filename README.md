# Clova Genius v1.5.1 — New Year Edition

[Halaman resmi proyek & panduan unduhan](https://bapul-droid.github.io/clova-genius/)

> **Masuk U-Boot: cabut adaptor, colok kabel USB data, tanpa menahan Mute/Action.** Ikuti [petunjuk USB boot](docs/USB-BOOT-ID.md) jika teks dalam ZIP atau installer berbeda.

## Unduh Clova Genius v1.5.1 — New Year Edition

**Clova ON+ NL-S300KRL (Amlogic A113X) · Installer Windows 10/11 x64 · Android Controller disertakan.**

**[Unduh installer terbaru v1.5.1.1 (.zip)](https://github.com/bapul-droid/clova-genius/releases/download/v1.5.1.1/Public-v1.5.1.1-NewYear-Fola-Hotfix.zip)** · [Checksum SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.5.1.1/Public-v1.5.1.1-NewYear-Fola-Hotfix.zip.sha256) · [Catatan hotfix](https://github.com/bapul-droid/clova-genius/releases/tag/v1.5.1.1) · [Rilis v1.5.1 dan kode sumber firmware](https://github.com/bapul-droid/clova-genius/releases/tag/v1.5.1)

**Sudah berhasil memasang v1.5.1? Tidak perlu instal ulang.** v1.5.1.1 hanya memperbaiki installer Windows yang bisa menolak Fresh Install dari firmware Clova Genius lama. Firmware, aplikasi Android, audio, dan proteksi NAND/ECC tidak berubah.

### Fitur New Year Edition

- **Genius Voice Fola:** notifikasi sistem dan pembacaan PIN pairing Android secara offline. Percakapan AI tetap memakai Xiaozhi.
- **Media dan kontrol Android:** YouTube, radio, Bluetooth, EQ, serta pemilihan perangkat.
- **Fitur harian:** cuaca, alarm, timer, pengingat, Al-Qur’an 114 surah dan radio Al-Qur’an, serta jadwal salat dan azan.

**Status uji:** v1.5.1 lulus uji fisik Fresh Install, Universal Update, cold boot dan pairing Android offline di perangkat pemilik proyek. Installer hotfix v1.5.1.1 lulus tes regresi otomatis, tetapi tidak diuji fisik ulang.

Cocokkan SHA-256 ZIP, ekstrak seluruh paket ke folder baru, dan simpan backup dari unit yang sama. Jangan lanjut jika pemeriksaan NAND/ECC menghentikan installer.

SHA-256 ZIP v1.5.1.1: `da09642b358adf51a38f76860d3fa5241bb3370af3e1b20daf26998512106c3e`

**Catatan audio:** ZIP rilis memuat notifikasi Fola. Proyek tidak mengklaim bahwa klip suara tersebut berlisensi MIT, CC0, atau bebas didistribusikan ulang.

---

## Arsip versi sebelumnya

Bagian di bawah ini mendokumentasikan paket sebelum New Year Edition. Untuk pemasangan baru, gunakan paket terbaru di atas.

<details>
<summary>Prarilis sebelumnya: RC7.2</summary>

## Universal RC7.2 - prarilis komunitas (pengganti rekomendasi RC7)

**Windows 10/11 x64** untuk Clova ON+ NL-S300KRL (Amlogic A113X). **Validasi komunitas masih menunggu.** Label aplikasi pada binary tetap **Universal RC7.2 LAB (kandidat uji)** karena ZIP teruji tidak dibangun ulang.

**[Unduh installer RC7.2 (.zip)](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc7.2/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC7.2-LAB.zip)** | [Checksum SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc7.2/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC7.2-LAB.zip.sha256) | [Catatan rilis](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-universal-rc7.2) | [Kode sumber RC7.2](https://github.com/bapul-droid/clova-genius/tree/v1.2.1-universal-rc7.2)

[Panduan instalasi RC7.2](docs/INSTALL-RC7.2.md) | [Panduan SSH](docs/SSH-GUIDE-ID.md) | [FAQ](FAQ.md)

RC7.2 menggantikan RC7.1 sebagai kandidat RC7 yang direkomendasikan (aset prarilis RC7.1 tetap dipertahankan sebagai arsip). **Fresh Install** kini mendukung pemasangan bersih dari firmware pabrik, MNIROY Xiaozhi yang kompatibel, serta **reinstall bersih dari Clova Genius** (`v1.0`/`v1.2`/`v1.2.1`); konfigurasi lama dapat terhapus dan backup penuh baru tetap dibuat otomatis. **Update Firmware** mempertahankan konfigurasi dan menambahkan validasi pra-update kelengkapan pustaka serta izin eksekusi microWakeWord (tetap kompatibel dengan v1.0). Fresh Install reinstall RC7.2 lulus uji fisik 2 kali menurut pemilik proyek (fungsi normal, deteksi LAN berjalan, proteksi ECC historis bekerja); uji offline penuh lulus 182/182 (`399` subtest, `0 SKIP`). Laporan wake word komunitas masih menunggu balasan diagnostik — **akar masalah wake word belum diklaim teratasi**. **Saat prarilis ini terbit, versi stabilnya adalah v1.2.**

SHA-256 ZIP RC7.2

    2da5d864a0cd315d52d524d48a2cc508310714873e498fe376b5ed0429c8f865

</details>

<details>
<summary>Arsip prarilis RC7.1 (digantikan RC7.2)</summary>

## Universal RC7.1 - prarilis komunitas

**Windows 10/11 x64** untuk Clova ON+ NL-S300KRL (Amlogic A113X).

**[Unduh installer RC7.1 (.zip)](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc7.1/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC7.1.zip)** | [Checksum SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc7.1/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC7.1.zip.sha256) | [Catatan rilis](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-universal-rc7.1)

[Panduan instalasi](docs/INSTALL-RC7.1.md) | [Panduan SSH](docs/SSH-GUIDE-ID.md) | [FAQ](FAQ.md)

Gunakan **Update Firmware** untuk instalasi Clova Genius yang kompatibel. Gunakan **Fresh Install** jika beralih dari MNIROY Xiaozhi yang kompatibel; konfigurasi lama tidak dipindahkan otomatis. Fresh Install RC7.1 telah lulus uji fisik menurut pemilik proyek; empat rilis MNIROY Xiaozhi juga lulus uji offline. **Saat prarilis ini terbit, versi stabilnya adalah v1.2.**

SHA-256 ZIP RC7.1

    c01f89e8b49fe77edf041c951779ffaa876655361e998a64368c844e2c5ef748

</details>

<details>
<summary>Arsip prarilis RC6.1</summary>

## Universal RC6.1 - prarilis komunitas

**Windows 10/11 x64** untuk Clova ON+ NL-S300KRL (Amlogic A113X).

**[Unduh installer RC6.1 (.zip)](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc6.1/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC6.1.zip)** | [Checksum SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc6.1/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC6.1.zip.sha256) | [Catatan rilis](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-universal-rc6.1)

[Panduan instalasi](docs/INSTALL-RC6.1.md) | [Panduan SSH](docs/SSH-GUIDE-ID.md) | [FAQ](FAQ.md)

**Log otomatis.** Jika proses gagal, kirim hanya **log.txt** di samping EXE. Bila folder tidak bisa ditulis, lihat lokasi cadangan di panel log. Jangan kirim backup, token atau kunci SSH.

Update Firmware kini menampilkan kode tahap kegagalan dan informasi kapasitas saat ruang tidak cukup. RC6.1 lulus tes offline dan belum diuji fisik. Jika RC6 sudah berfungsi, tidak perlu memasang ulang. Jangan melakukan flashing hanya untuk membuat log.

SHA-256 ZIP RC6.1

    add300acfc7ba87b9fa190bc49651232a0ab15198e897007c194142fd1a34182

</details>

<details>
<summary>RC6 sebelumnya dan hasil uji fisik</summary>

## Universal RC6 - prarilis komunitas

**Windows 10/11 x64** untuk Clova ON+ NL-S300KRL (Amlogic A113X).

**[Unduh installer RC6 (.zip)](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc6/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC6.zip)** | [Checksum SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-universal-rc6/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC6.zip.sha256) | [Catatan rilis](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-universal-rc6)

[Panduan instalasi](docs/INSTALL-RC6.md) | [Akses SSH](docs/SSH-GUIDE-ID.md) | [FAQ](FAQ.md) | [Kode sumber](https://github.com/bapul-droid/clova-genius/tree/v1.2.1-universal-rc6)

Satu paket untuk pengguna baru dan lama. Tidak perlu memasang versi sebelumnya. RC6 mengenali tata letak pabrik `split-usr` dan `merged-usr`, serta memeriksa kecocokan komponen dari backup unit sendiri.

| Pengujian RC6 | Hasil |
|---|---|
| Fresh Install pada satu unit `1.1939.33` | Tester mengonfirmasi boot ulang, Wi-Fi, aktivasi, percakapan dan Bluetooth. |
| Perakitan offline | Lulus untuk `1.1939.33`, `1.2019.62` dan `1.2040.70`. |
| Regresi | 157 tes Go, 24 tes Windows dan 18 pemeriksaan tambahan lulus. |
| Update Firmware Tier 4 dan Restore Original | Belum diuji secara fisik pada RC6. |

**Sebelum memasang**, cocokkan checksum ZIP dan ekstrak ke folder baru. Label aplikasi tetap **RC6 LAB**. Simpan backup asli. Fresh Install mengganti sistem di `mtd1`. Jangan putuskan daya saat penulisan. Peringatan ECC saat membaca `mtd0` pada satu unit masih dalam evaluasi.

SHA-256 ZIP RC6

`5bfa4df6fec05ca30e6d71973ca1b2a9af433bdd721adfb606db620f56662fe2`

</details>

<details>
<summary>Arsip hasil uji RC5.4.1</summary>


## Universal RC5.4.1 — status uji komunitas

**Prarilis untuk tester komunitas, bukan rilis stabil.** Windows 10/11 x64. [Unduh ZIP, SHA-256, panduan tester, dan formulir laporan](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-universal-rc5.4.1).

Paket dibuat dari artefak beku `a09ec67` tanpa rebuild. Dari isi ZIP, hanya satu alamat berformat MAC dalam changelog yang disamarkan. EXE, firmware, dan proteksi NAND tidak berubah.

**SHA-256 ZIP distribusi:** `b4a6ec576356e5928f2997aa2ece6dd08cb87af16b476ae79c11aa66f77e87b9`.

| Pengujian kumulatif | Status |
| --- | --- |
| Fresh Install selektif, firmware pabrik `1.2040.70` | **Lulus fisik di RC5.3**; jalur dipertahankan di RC5.4.1. |
| Restore Original Firmware, `1.2040.70` | **Lulus fisik di RC5.1–RC5.3**; jalur dipertahankan di RC5.4.1. |
| Wi-Fi tersambung otomatis tanpa portal AP | **Lulus fisik di RC5.3**; dipertahankan di RC5.4.1. |
| Sapaan Dewi, wake word Alexa, percakapan Xiaozhi | **Lulus fisik di RC5.3**; dipertahankan di RC5.4.1. |
| Deteksi LAN, pilihan target, dan pesan saat SSH belum aktif | **Lulus fisik di RC5.4.1**. |
| Configure SSH Access via USB, key-only, dan verifikasi sidik jari host key | **Lulus fisik di RC2**; jalur dipertahankan. |
| Pengujian offline kedua revisi, `go vet` dan pemeriksaan Windows | **Lulus**: 144 lulus / 0 gagal; GUI 9/9, deteksi LAN 11/11, Windows 4/4, pemeriksaan live lulus. |
| Fresh Install dan Restore, firmware pabrik `1.2019.62` | **Lulus offline; uji fisik menunggu tester komunitas**. |
| Update Firmware Tier 4 pada Universal RC5.4.1 | **Lulus offline saja**; belum diuji ulang secara fisik pada paket ini. |

</details>

## Universal RC2 — pre-release sebelumnya

**Windows 10/11 x64 | Fresh Install, Update Firmware, Configure SSH Access**

[Unduh ZIP Universal RC2](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-rc2/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC2.zip) | [SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1-rc2/Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC2.zip.sha256) | [Petunjuk USB boot yang berlaku](docs/USB-BOOT-ID.md) | [Panduan SSH mode USB](https://github.com/bapul-droid/clova-genius/blob/v1.2.1-rc2/docs/SSH-GUIDE-ID.md) | [FAQ](https://github.com/bapul-droid/clova-genius/blob/v1.2.1-rc2/FAQ.md) | [Changelog](https://github.com/bapul-droid/clova-genius/blob/v1.2.1-rc2/CHANGELOG.md) | [GitHub Release](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1-rc2)

Mode baru: **Configure SSH Access** menambah, mengganti atau mencabut kunci SSH lewat kabel USB, tanpa reflash dan tanpa mengubah Wi-Fi maupun aktivasi. Satu paket melayani firmware pabrik yang kompatibel (Fresh Install) dan Xiaozhi v1.1/v1.2 (Update Firmware).

Cakupan pengujian, apa adanya:

| Bagian | Status |
|---|---|
| Configure SSH Access, autentikasi SSH key-only, verifikasi sidik jari host key | Lulus pengujian fisik |
| Monitoring realtime dan percakapan Xiaozhi | Lulus pengujian fisik |
| Fresh Install dan Update Firmware | **Belum diuji ulang secara fisik pada Universal RC2.** Memakai baseline pengujian sebelumnya dan lulus uji offline. |

Status tetap **pre-release**. Simpan backup unit Anda dan jangan jadikan paket ini satu-satunya jalur pemulihan.

SHA-256 ZIP **1b26766f9b18b3493c5d38a4ac467ece1749c532479e4545ed90cdb328f8569c**

## Tier 4 v1.2.1 — paket sebelumnya

**Tier 4 | Prarilis Windows 10/11 x64 | Pembaruan saja**

Paket untuk LINE Clova ON+ NL-S300KRL yang sudah memakai klien Xiaozhi v1.1 atau v1.2 yang kompatibel. Untuk firmware pabrik, berhenti di sini. Fresh Install tidak tersedia.

[Unduh ZIP](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1/Clova-Xiaozhi-v1.2.1-Windows-x64-tier4.zip) | [SHA-256](https://github.com/bapul-droid/clova-genius/releases/download/v1.2.1/Clova-Xiaozhi-v1.2.1-Windows-x64-tier4.zip.sha256) | [Panduan instalasi](INSTALL.md) | [FAQ](FAQ.md) | [Changelog](CHANGELOG.md)

## Apa yang berubah

Dewi membacakan kode aktivasi jika diperlukan. Tekan O untuk mendengarkan ulang. Installer memberi panduan saat USB gagal terdeteksi dan dapat menampilkan kode jika LAN serta SSH tersedia.

Tier 4 menggunakan audio startup dan komponen sistem dari unit sendiri. Installer memverifikasi checkpoint dan hasil rekonstruksi sebelum mengganti klien serta metadata versi. Pengaturan Wi-Fi, pairing Bluetooth dan aktivasi yang sudah tersimpan dipertahankan.

## Sebelum memulai

1. Cocokkan checksum ZIP dan ekstrak ke folder baru. Gunakan paket ZIP di Assets. Arsip Source code tidak berisi aplikasi siap pakai.
2. Ikuti [panduan](INSTALL.md) untuk Test RAM Boot Only dan Backup Original Saja sebelum Update Firmware.
3. Jangan lanjut jika model, checksum, ECC atau basis klien bermasalah. Jangan membagikan folder backup.

Uji offline lulus untuk kedua basis. Alur penuh Windows ke NAND pada paket publik ini belum diuji di perangkat fisik.


SHA-256 ZIP **99a43e648bb950dc29fcc945ad3edf4aead2ec5a85c7e9bca4dd6304c7aa91a3**

[Sumber installer untuk tag v1.2.1](https://github.com/bapul-droid/clova-genius/tree/v1.2.1) | [GitHub Release](https://github.com/bapul-droid/clova-genius/releases/tag/v1.2.1)

[Lihat foto dan spesifikasi speaker CLOVA ON+ (NL-S300KRL) di LG U+](https://www.lguplus.com/smart-home/device/IOT1000114)

<table>
  <tr>
    <th>Speaker Clova ON+</th>
    <th>Installer Windows v1.2.1</th>
  </tr>
  <tr>
    <td align="center"><a href="docs/images/clova-on-plus.jpg"><img src="docs/images/clova-on-plus.jpg" alt="Speaker Clova ON+ dengan LED hijau" width="135"></a></td>
    <td align="center"><a href="docs/images/windows-installer-v1.2.1.png"><img src="docs/images/windows-installer-v1.2.1.png" alt="Clova Xiaozhi Installer v1.2.1 menunggu perangkat dalam mode USB boot" width="180"></a></td>
  </tr>
</table>

## Fitur firmware generasi v1.1–v1.2.1 (arsip)

- **Default Xiaozhi / Tenclass (`xiaozhi.me`)**: Setiap pengguna mengaktivasi perangkat dengan akun Xiaozhi masing-masing dan bebas mengonfigurasi **MCP Endpoint** sendiri di portal `xiaozhi.me`.
- **Provisioning Wi-Fi lewat Captive Portal (v1.1)**: Tahan Mute lima detik membuka hotspot **`Clova-Setup-xxxx`** (tanpa sandi). Buka notifikasi masuk jaringan untuk mengakses portal. Portal juga bisa mengubah **Server OTA** dan **kata pemicu** tanpa mengetik ulang sandi Wi-Fi dan tanpa aktivasi ulang.
- **Pilihan Kata Pemicu Alexa / Jarvis (v1.1)**: Dipilih dari portal **maupun** dari installer, memakai engine `microWakeWord` yang sudah ada di perangkat — tanpa flash ulang. Hanya **satu** model dimuat pada satu waktu; Alexa tetap menjadi bawaan.
- **Suara Dewi (v1.1)**: Dewi memberi notifikasi lokal saat ponsel tersambung atau terputus dan saat mode diubah dengan tombol. Ditambah **chime startup + sapaan** *"Selamat datang. Perangkat siap digunakan."* dan 16 prompt portal berbahasa Indonesia.
- **Percakapan Natural**: On-demand WebSocket (tanpa idle drop/beep berkala), sapaan awal (`greet.raw`) & penutup (`goodbye.raw`) tersinkron dengan volume utama, follow-up conversation, barge-in, dan audio arbitration ala speaker pintar.
- **LED RGB & 4+1 Tombol Fisik**:
  - `O` (tekan): Wake / barge-in; `O` (double-click): Stop media permanen + langsung listening.
  - `+` / `-`: Volume naik / turun (sinkron untuk suara AI, media, dan Bluetooth).
  - `Mute`: Bisukan mikrofon (LED merah); tahan 5 detik: buka portal Wi-Fi.
  - `Bluetooth` (tahan 0.5 detik): Aktif/nonaktif mode **Bluetooth A2DP Speaker**.
- **Bluetooth A2DP Speaker + Locked Warm Bass EQ**:
  - LADSPA EQ in-process (`clova_bt_eq.so`) dengan preset terverifikasi:
    - Low-Shelf `125 Hz`: `+9.5 dB`
    - Kick-Punch `80 Hz`: `+3.8 dB`
    - Treble `7.5 kHz`: `+1.8 dB`
    - Makeup Gain: `+3.0 dB` + `45 Hz` subsonic HPF + `tanh` soft-limiter.
- **Kontrol Suara Bawaan (On-Device MCP)**: Atur volume (`self.audio_speaker.set_volume` / `adjust_volume`), aktif/nonaktif Bluetooth (`self.bluetooth.set_mode`), kontrol media lokal, dan cek status perangkat.
- **SSH Maintenance Opsional & Aman**: **Nonaktif secara default** (`S55dropbear` hanya aktif jika pengguna secara eksplisit mengaktifkannya beserta SSH public key sendiri).

## Struktur pengembangan di main (terpisah dari snapshot installer)

```text
.
├── core-firmware/             # Firmware publik Clova Xiaozhi Edition
│   ├── client/                # Go voice client, on-device MCP, audio mixer, optional device plane
│   ├── bluetooth/             # BlueZ/BlueALSA config, LADSPA EQ C plugin, HCI attach, clova-bt-ctl
│   ├── kws/                   # microWakeWord Alexa wrapper & config
│   ├── system/                # S99xiaozhi, S55dropbear (opt-in), clova-led, config templates
│   └── builder/               # Builder public rootfs (DLP-verified) & Windows RNDIS RAM-boot initrd
├── optional-integrations/     # Modul integrasi opsional (dipisahkan dari firmware publik)
│   └── genius-v3/             # Contoh konfigurasi & bridge integrasi ekosistem Genius V3
├── windows-installer/         # Native Windows 10/11 64-bit GUI Installer (.exe, Go murni)
│   ├── cmd/installer/         # Entry point GUI/CLI + manifest UAC/ComCtl32/DPI
│   ├── internal/usb/          # Native Windows winusb.dll + setupapi.dll (tanpa libusb/Python)
│   ├── internal/ramboot/      # Amlogic AXG U-Boot uploader (256 KiB window, 16 KiB bulk, retry)
│   ├── internal/netcfg/       # Auto-konfigurasi adapter RNDIS Windows
│   ├── internal/sshflash/     # Native Go SSH: HW verify, mandatory backup, fresh/update/restore
│   ├── internal/gui/          # Native Win32 64-bit GUI (progress bar, live log, auto USB detect)
│   └── scripts/               # Reproducible cross-compile & manifest generator
└── docs/                      # Audit MNIROY USB, panduan build, dan panduan recovery
```

## Dokumentasi & Lisensi

- Audit kegagalan USB bulk transfer Windows MNIROY & solusinya: [`docs/MNIROY-WINDOWS-USB-AUDIT.md`](docs/MNIROY-WINDOWS-USB-AUDIT.md)
- Panduan Build Firmware & Windows Installer `.exe`: [`docs/BUILD-WINDOWS-INSTALLER.md`](docs/BUILD-WINDOWS-INSTALLER.md)
- Panduan Recovery & Restore Original Firmware: [`docs/RECOVERY-GUIDE.md`](docs/RECOVERY-GUIDE.md)
- Integrasi Opsional Genius V3: [`optional-integrations/genius-v3/README.md`](optional-integrations/genius-v3/README.md)
- Lisensi Komponen Pihak Ketiga: [`LICENSES.md`](LICENSES.md)
