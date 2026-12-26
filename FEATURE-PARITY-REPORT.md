# Feature Parity Report — Clova Genius v1.5.1 Public Edition vs Private v1.5.1

Tanggal: 25 Desember 2026
Kesimpulan: **100% FEATURE PARITY TERJAGA** — Tidak ada satu pun fitur yang dihapus untuk keperluan sanitasi. Seluruh nilai personal/privat diubah menjadi konfigurasi pengguna atau nilai bawaan netral.

| No | Area & Fitur | Private v1.5.1 (`6acef93`) | Public Candidate v1.5.1 | Perubahan Sanitasi (Tanpa Hapus Fitur) |
| --- | --- | --- | --- | --- |
| 1 | **Runtime Go Core (`clova-xiaozhi-v2`, `clova-wifi`)** — Wake-word, VAD, WebSocket Xiaozhi, OTA, Audio Mixer, Mute Double-Tap, Bluetooth, Wi-Fi Setup Portal | Ada | **Ada (100%)** | Label versi `1.5.1-public`. Seluruh prompt sistem memakai **Genius Chimes** sintetis original (MIT) tanpa audio vendor/rekaman TTS pihak ketiga; respons suara AI Xiaozhi & azan lokal tetap utuh 100%. Kode aktivasi & PIN pairing tersedia di Setup Portal offline `192.168.4.1`, Windows Installer, dan Android Pengaturan. |
| 2 | **Web Intelligence Rust (`clova-web-rust`)** — Web Search, Web Reader, SSRF Guard, Prompt Injection Sanitizer, Weather/Geocode | Ada | **Ada (100%)** | Default fallback kota diubah `Depok` -> `Jakarta` (bebas diubah user). Dibangun ulang dengan `--remap-path-prefix` (`0` path host pribadi). |
| 3 | **Weather Intelligence Standalone** — Current, Hourly, Tomorrow, 7-day, Voice MCP + Android | Ada | **Ada (100%)** | Default lokasi awal diubah `Depok` -> `Jakarta` (`-6.2088, 106.8456`), tetap dapat diubah via suara atau Android. |
| 4 | **Alarm, Timer, & Pengingat Lokal** — Persisten lintas reboot, offline-capable, independent volume, media duck/pause | Ada | **Ada (100%)** | Tidak ada jadwal pribadi terpaket; `schedules.json` dibuat per perangkat oleh pengguna. |
| 5 | **Al-Qur'an 114 Surah** — Multi-qari, pencarian bahasa Indonesia, suara MCP + Android | Ada | **Ada (100%)** | Identik 100%. |
| 6 | **Radio Al-Qur'an 24 Jam** — 9 stasiun legal publik MP3Quran.net, MCP `self.quran.play_radio` + `self.quran.control` + fallback `self.media.play_radio` + API `/api/v1/quran/radios` & `/radio/play` + tab Al-Quran Android | Ada | **Ada (100%)** | Identik 100%, reuse engine `clova-media-dec` existing. |
| 7 | **Jadwal Salat & Azan Offline** — 6 metode (default Kemenag RI), validasi urutan ketat, `azan_regular.ogg` (CC0 1.0), auto-azan default OFF, volume azan independen | Ada | **Ada (100%)** | Identik 100% (sinkron dengan lokasi pengguna). |
| 8 | **Media Native & Audio Studio** — YouTube on-demand, 23 Radio Indonesia, Bluetooth + LADSPA 5-band EQ, Playlist, Favorit, Riwayat Dedup Urut Terbaru, Reorder Antrean Drag-and-Drop persisten | Ada | **Ada (100%)** | Tidak ada playlist/favorit/riwayat pribadi terpaket; seluruhnya dibuat per perangkat. |
| 9 | **Keamanan LAN Local API v1** — HTTPS TLS 1.2+ (`:18443`), ECDSA P-256 unik per perangkat, pairing fisik, HMAC-SHA256 channel-bound, rate limit, loopback-only admin | Ada | **Ada (100%)** | Mendukung **2 jalur pairing fisik** (Tombol O `>=2d` konfirmasi fisik + kecocokan TLS SHA-256, serta PIN 6-digit HMAC-SHA256 channel-bound dari Setup Portal); identitas & kunci TLS/token selalu unik per perangkat. |
| 10 | **Android Controller (`com.clovagenius.app`)** — Saved devices top -> Discovery -> Manual pairing bottom, rename lokal per device ID, Quick Switch Header semua tab dengan isolasi token/TLS/state, Volume+EQ 1 baris, Drag-drop antrean, label `Al-Quran` & `Shalat`, Radio Al-Qur'an 24 Jam | Ada | **Ada (100%)** | `manualHost` default `""` dengan placeholder `"192.168.x.x"`; default lokasi `Jakarta`; pairing mendukung Tombol O / PIN 6-Digit / Token; tab Pengaturan menampilkan `pendingActivationCode` jika belum diaktivasi; `versionName` -> `1.5.1-public`. |
| 11 | **Windows GUI Installer** — Full Backup, Fresh Install, Universal Update (preserve `/etc/xiaozhi/*`), Restore dari Backup, Audit ECC & kapasitas UBIFS, LAN check, USB Burn | Ada | **Ada (100%)** | Label edisi `Public Edition (1.5.1-public)`; `initrd` bersih dari `wpa.conf`; `fresh121.gz` bebas rekaman voice prompt pihak ketiga (`-5,46 MB`); fungsi penuh tetap utuh 100%. |

## Ringkasan Perbandingan Uji Regresi
- **Go Runtime (`go test -race ./...`)**: Private PASS (4/4) | Public Candidate **PASS (4/4)**
- **Rust (`cargo test --offline`)**: Private PASS (10/10) | Public Candidate **PASS (10/10)**
- **Windows Installer (`go test ./...` + `go vet`)**: Private PASS (9/9) | Public Candidate **PASS (9/9)**
- **Android (`testDebugUnitTest`)**: Private PASS | Public Candidate **PASS**
