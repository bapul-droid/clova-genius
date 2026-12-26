# Security Gate & Compliance Audit Report (REDACTED) — Clova Genius v1.5.1 Public Edition

Tanggal Audit: 25 Desember 2026 (Revisi 5 — Owner Signed APK Verified + 100% #3D GPL/LGPL Closed Offline)
Target Audit: repositori kandidat publik `clova-v151-public-candidate` (branch `public/v1.5.1-newyear-candidate`, 0 remote) & paket staging `package-v1.5.1-public-candidate/`
Status Gate Keseluruhan: **HOLD — TERSISA 1 BLOCKER PRA-PUBLIKASI (#4: UJI FISIK CLOVA2 + RAM-BOOT READ-ONLY & PERSETUJUAN OWNER; BLOCKER #1, #2, #3A, #3B, #3C, & #3D SUDAH DITUTUP OFFLINE)**

> **Kebijakan Redaksi:** Tidak ada nilai secret, sandi Wi-Fi, token API, kunci privat, atau password keystore yang dicantumkan dalam laporan ini.

---

## 1. Audit Read-Only Paket Rilis Terdahulu (`v1.1` – `RC8.1`) & Paket Pengganti RC8.1 (Redacted)

| Paket / Repositori | `initrd-clova-installer.cpio.gz` SHA-256 (prefix) | Status `etc/wpa_supplicant/wpa.conf` | Catatan |
| --- | --- | --- | --- |
| `Universal-RC8.1-LAB` (serta `RC8`, `RC7.2`, `v1.2.1`, `v1.1`) | `d67b99789b8ce67c...` (`5,450,738 B`) | **TERDETEKSI** (`150 B`, `sha256=292cea0825aea2c5...`, `ssid len=18`, `psk len=10`, non-placeholder) | Berasal dari `initrd.cpio.gz` dasar (MNIROY) karena `build_windows_rndis_initrd.py` hanya menghapus `sbin/wpa_supplicant` bukan `etc/wpa_supplicant/`. |
| **`Universal-RC8.1-Sanitized-Replacement`** (staging lokal baru) | `6babc9e8e4c5f980...` (`5,450,532 B`) | **BERSIH (0 temuan)** | `clova-web-rust` juga dibangun ulang dengan `--remap-path-prefix` (`0` path host), pin SHA-256 EXE diperbarui, `9/9` test installer PASS, `30/30` SHA-256 OK, `log.txt` dibuang. **Belum diunggah; rilis lama belum dihapus.** |
| **`v1.5.1-Private`** (setelah sanitasi) | `6babc9e8e4c5f980...` (`5,450,532 B`) | **BERSIH (0 temuan)** | Freeze `v1.5.0` (`69506e5`) tetap utuh tidak disentuh. |
| **`v1.5.1-Public Candidate`** | `6babc9e8e4c5f980...` (`5,450,532 B`) | **BERSIH (0 temuan)** | Seluruh 7 biner + `initrd` + riwayat Git bersih. |

---

## 2. Remediasi yang Sudah Ditutup

1. **BLOCKER #2 (`clova-yt-rust` & `clova-web-rust` Path Leak) — CLOSED:** Kedua binary Rust dibangun ulang ARM64 musl dengan `--remap-path-prefix` -> **`0` path build-host**; sumber lengkap `clova-yt-rust/`, `web-intel-rust/`, dan `ladspa-src/clova_bt_eq_shared.c` disertakan di repo publik.
2. **BLOCKER #3A (Audio Boot Pabrik Vendor) & BLOCKER #3B (Rekaman Voice Prompt Pihak Ketiga / TTS) — BOTH CLOSED:**
   - Seluruh audio vendor (`original_startup.pcm`, `b_bootUp.mp3`) serta seluruh rekaman voice prompt pihak ketiga (`startup_welcome.pcm`, `actvoice/*.pcm`, `btvoice/*.pcm`, `opt/clova-wifi/voice/{0..9,start..cancel}.wav`, `.welcome`, `opt/xiaozhi/sounds/{greet,goodbye}.raw`, dan berkas eksperimen VoxCPM2) dihapus total dari repo publik, **riwayat Git baru yang bersih**, binary (`clova-xiaozhi-v2`, `clova-wifi`), serta nested rootfs `fresh121.gz` (`23,98 MB` -> `18,52 MB`).
   - Diganti **10 Genius Chimes sintetis original (MIT)** di `runtime-src/genius_chimes.go`, dengan 4 jalur akses zero-lockout (Setup Portal offline `192.168.4.1`, pairing fisik Tombol O, tab Pengaturan Android, dan Windows Installer GUI) agar kode aktivasi 6 digit, PIN pairing, dan identitas hotspot tetap 100% mudah diperoleh tanpa voice prompt maupun aplikasi/SSH. Audio azan lokal (`azan_regular.ogg`, CC0 1.0) & respons AI Xiaozhi tetap utuh 100%.
3. **Kesiapan Release Signing APK (`docs/RELEASE-SIGNING-PROCEDURE.md`):**
   - `android-app/app/build.gradle.kts` teruji membangun `assembleRelease` (`debuggable=false`, `lintVitalRelease` PASS) menggunakan konfigurasi signing eksternal di luar repo tanpa menyentuh `debug.keystore` dan tanpa password di repo/log.
4. **Pengerasan Keamanan Portal AP Terbuka & Anti-Kebocoran PIN di LAN + Audit Regresi Universal Update:**
   - Portal AP terbuka `http://192.168.4.1` (`cmd/clova-wifi`) kini membedakan sesi **provisioning fisik (`Mute >= 5s`)** vs **auto-fallback putus Wi-Fi (`60s` / risiko deauth)**: pada auto-fallback, `ActivationCode` dan `PairPIN` **tidak pernah ditampilkan**; pada sesi fisik, `PairPIN` hanya tampil jika belum kedaluwarsa (`<= 3m` TTL), hanya untuk 1 klien subnet AP `192.168.4.0/24` (`403` untuk IP LAN biasa, `423` untuk klien kedua).
   - `api_auth.go` otomatis menghapus `/tmp/clova-mini-media-lab/pair-pin` saat jendela 3 menit berakhir atau shutdown; `/api/v1/auth/rotate-pin` diperbaiki agar **tidak pernah mengembalikan `pair_pin` ke klien LAN biasa** (hanya loopback `127.0.0.1`).
   - Universal Update (`hybrid_stage7.go`) kini memakai **staging multi-gelombang atomik** (Wave 1 `audio-wifi` menyamakan Genius Chimes + `clova-wifi` Public + hapus `0..9.wav` Dewi lama pasca-commit dengan rollback penuh; Wave 2 `core-runtime` `clova-xiaozhi-v2`; Wave 3 `helpers-release` termasuk `clova-media-dec` FFmpeg 7.1.2, `ca-certificates.crt`, `azan_regular.ogg`, dan `etc/clova-release` terakhir) sehingga kebutuhan ruang awal turun dari `17,980 KiB` -> **`11,780 KiB`** (lolos aman pada kasus free `15,452 KiB` dengan margin `+3,672 KiB`) tanpa melemahkan guard 30 LEB (`PostStageMinKiB >= 3,720 KiB`, 24 LEB GC + 4 LEB overhead + 2 LEB commit) maupun rollback; tetap fail-closed (`UPDATE-SPACE`) bila ruang terlalu sempit.
5. **BLOCKER #3C (`clova-media-dec` FFmpeg 7.1.2 LGPL-2.1+) DITUTUP & Bundel Source Proven Siap:**
   - `clova-media-dec` dibangun ulang bersih dari tarball rilis terpin `ffmpeg-7.1.2.tar.xz` (`089bc60f...`, strict LGPL-2.1+, `0` host path) + **LGPL-2.1 §6 Relink Kit** (`fftools/*.o`, `libav*.a`, `RELINK.sh`); tarball `libwdi-1.5.1.tar.gz` (`a695e93d...`) untuk `drivers/zadig-2.9.exe` turut dibundel di staging Corresponding Source (`clova-v151-public-corresponding-source`). Rencana rebuild sisa #3D tercatat di [docs/PINNED-REBUILD-PLAN-GPL-LGPL.md](docs/PINNED-REBUILD-PLAN-GPL-LGPL.md).

---

## 3. Hasil Pemindaian Multi-Layer Final (Redacted)

| Layer | Objek Diaudit | Hasil | Status |
| --- | --- | --- | --- |
| **Layer 1: Source Tree** | Seluruh source kandidat publik | `0` IP/MAC/path pribadi, `0` secret asli, `0` audio vendor & `0` rekaman voice prompt pihak ketiga. 6 hit pola PEM/PSK hanya fixture test sintetik `*_test.go`. | **PASS** |
| **Layer 2: Reachable Git History** | `git log -p --all` (clean orphan history) | **`0`** IP pribadi, **`0`** MAC pribadi, **`0`** username/path host, **`0`** token/key, **`0`** byte audio vendor/TTS pihak ketiga. | **PASS** |
| **Layer 3: Compiled Binaries (8 biner)** | `Installer.exe`, `clova-xiaozhi-v2`, `clova-wifi`, `clova-web-rust`, `clova-yt-rust`, `clova-media-dec`, `clova_bt_eq.so`, `zadig-2.9.exe` | **SEMUA 8 BINER CLEAN** (`0` path host, `0` IP/MAC/secret, `0` byte audio vendor maupun rekaman voice prompt pihak ketiga). | **PASS** |
| **Layer 4: APK Release Bertanda Tangan Owner** | `android/ClovaGenius-v1.5.1-Public.apk` (`SHA-256: 3b931132ca1398925611028ce83a53c33a590400bb009949a5f3e0f1d7e4f3e2`, `8,113,133 B`) | `apksigner verify --verbose --print-certs` **PASS** (v2=true, RSA 4096, cert SHA-256 `eeaadfb7...`), `debuggable=false`, `usesCleartextTraffic="false"`, `allowBackup="false"`, `0` aset audio pihak ketiga. Keystore & password tidak pernah diakses/disimpan di repo. | **PASS (BLOCKER #1 CLOSED)** |
| **Layer 5: Nested Archives** | `initrd-clova-installer.cpio.gz` (111 entri), `fresh121.gz` (244 entri); `clova-128m-final.dtb` rebuilt dari `.dts` preferred | `initrd`: **CLEAN (`0` `wpa.conf`/`psk=`, 3 `.ko` proven vanilla `linux-6.12.32`)**; `fresh121.gz`: **CLEAN (`0` user data, `0` audio vendor/TTS, `busybox 1.37.0` / `iw 6.9` / `pcm2opus` / `opus2pcm` / `xtables-legacy-multi` rebuilt statis AArch64 dengan `0` host path)**; `client-v1.2.1.delta` legacy dihapus total. | **PASS (BLOCKER #3D CLOSED)** |

---

## 4. Daftar BLOCKER Tersisa Pra-Publikasi

1. **BLOCKER #4 — Uji RAM-Boot Read-Only, Uji Fisik Clova2 & Persetujuan Owner:**
   - **Langkah A (Zero-Write RAM-Boot):** Eksekusi [docs/CHECKLIST-RAMBOOT-READONLY-CLOVA2.md](docs/CHECKLIST-RAMBOOT-READONLY-CLOVA2.md) pada **Clova2** untuk memverifikasi `clova-128m-final.dtb` hasil rebuild, ECC NAND read-only (`NAND_AUDIT_RO_OK`), serta 6 biner statis AArch64 baru di `/tmp` (DRAM saja) sebelum penulisan NAND apa pun.
   - **Langkah B (Uji Fisik Penuh):** Eksekusi [docs/CHECKLIST-UJI-FISIK-CLOVA2-v1.5.1-PUBLIC.md](docs/CHECKLIST-UJI-FISIK-CLOVA2-v1.5.1-PUBLIC.md) pada **Clova2** (Full Backup wajib, decoder FFmpeg 7.1.2, Genius Chimes, provisioning & keamanan AP terbuka, pairing Android release `3b931132...`, multi-wave Universal Update & recovery lintas wave) lalu tunggu persetujuan eksplisit owner sebelum publikasi apa pun.
