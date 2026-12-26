# Known Issues — Clova Genius v1.5.1 Public Edition (Kandidat Tahun Baru)

Tanggal: 25 Desember 2026

## 1. Auto LAN Discovery Timeout di Sebagian Router / Jaringan Wi-Fi
- **Gejala:** Pemindaian otomatis UDP/LAN (`:18081` / `CLOVA_DISCOVER_V1`) di aplikasi Android atau fitur deteksi LAN installer Windows dapat mengalami timeout pada router yang memblokir UDP broadcast, menerapkan client/AP isolation, atau memisahkan segmen Wi-Fi 2.4 GHz vs 5 GHz.
- **Status:** **Known Issue** (terkonfirmasi pada pengujian lapangan).
- **Workaround:**
  - Di aplikasi Android: gunakan form **Pairing Manual (IP LAN)** di bagian bawah tab **Perangkat** dengan memasukkan IP lokal speaker (port default `18443`).
  - Di Windows Installer: masukkan IP speaker secara manual pada kolom LAN bila diperlukan.

## 2. False Activation Saat Media / TV Eksternal
- **Gejala:** Pada lingkungan dengan volume TV/media eksternal keras di dekat speaker saat kondisi `StateStandby`, wake-word (`microWakeWord`) berpotensi terpicu secara tidak sengaja.
- **Status:** **Dalam Investigasi (Sensitivitas Tidak Diubah di v1.5.1)**.
- **Catatan Teknis:** Audit kode (`runtime-src/main.go`, `runtime-src/vad.go`) menunjukkan bahwa saat media internal speaker sedang berbunyi (`StateMediaPlaying && IsAudible()`), input mic diredam `0.60x`, sedangkan saat `StateStandby` terhadap suara TV eksternal, gain penuh `2.5x` tetap masuk ke `kws_stdin` (`Cutoff=0.90`, `Window=5`) tanpa referensi AEC eksternal. Parameter sensitivitas sengaja **tidak diubah** sebelum tersedia bukti trace log `/tmp/kws-mww.log` saat insiden fisik.

## 3. Glitch Audio pada Stream Eksternal "Legends Music"
- **Status:** **Closed External**.
- **Catatan:** Gangguan pemutaran bersumber dari upstream/server stream eksternal, bukan regresi runtime Clova.

## 4. Status Signing APK pada Kandidat Staging
- **Gejala:** Build staging `android/ClovaGenius-v1.5.1-Public.apk` masih memakai debug signing sementara untuk uji internal, sementara `android/ClovaGenius-v1.5.1-Public-unsigned-release.apk` (`debuggable="false"`, `lintVitalRelease` PASS) menunggu penandatanganan interaktif oleh owner memakai release keystore permanen di luar repo (`docs/RELEASE-SIGNING-PROCEDURE.md`) sebagai **blocker rilis publik**.
- **Dampak Upgrade:** Ketika APK final publik ditandatangani dengan release keystore baru, pengguna yang sebelumnya memasang build debug tidak dapat melakukan in-place upgrade karena perbedaan sertifikat signing Android (perlu uninstall versi debug lama dan pairing ulang sekali).

## 5. Ketersediaan Stream & API Pihak Ketiga
- Radio Indonesia, Radio Al-Qur'an 24 jam (MP3Quran.net), Al-Qur'an 114 surah (QuranicAudio.com), pencarian YouTube, dan cuaca (Open-Meteo) bergantung pada konektivitas internet serta ketersediaan layanan pihak ketiga. Audio azan lokal (`azan_regular.ogg`, CC0 1.0), Genius Chimes sistem, dan scheduler alarm/timer tetap berfungsi 100% offline selama jam sistem valid.

## 6. Pengujian Fisik Edisi Publik
- Kandidat `1.5.1-public` (termasuk **Genius Chimes sintetis**, `fresh121.gz` bebas rekaman voice prompt pihak ketiga, `initrd-clova-installer.cpio.gz` bersih dari `etc/wpa_supplicant/wpa.conf`, Setup Portal offline `192.168.4.1`, pairing fisik Tombol O, serta `clova-web-rust`/`clova-yt-rust` dengan `--remap-path-prefix`) baru lolos seluruh uji otomatis (Go/Rust/Installer/Android) dan **belum diuji fisik pada hardware** sebelum rilis publik.
