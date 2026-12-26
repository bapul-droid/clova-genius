# Corresponding Source Distribution Mechanism & Compliance Gate — Clova Genius v1.5.1 Public Edition

Tanggal: 25 Desember 2026
Status: **DRAFT STAGING — BELUM LENGKAP UNTUK DISTRIBUSI PUBLIK (HOLD ON BLOCKER #3C & #3D)**

Dokumen ini mendefinisikan mekanisme distribusi **Complete Corresponding Source** untuk seluruh komponen berlisensi GPL/LGPL sebelum rilis publik diunggah. **Tidak ada klaim kepatuhan penuh maupun tautan upstream fiktif yang dibuat untuk biner yang exact commit/config-nya belum terbukti.**

---

## 1. Mekanisme Distribusi yang Dipilih untuk Rilis Publik Final

Sesuai GPL-2.0 §3(a)/(b), GPL-3.0 §6(a)/(d), dan LGPL-2.1 §4–§6, rilis publik final WAJIB menyertakan **Accompanying Source Bundle** di server/rilis yang sama (GitHub Release asset `ClovaGenius-v1.5.1-Public-Corresponding-Sources.tar.zst` atau repositori mirror permanen):
1. **First-Party Source (MIT)**: seluruh repositori ini (`runtime-src/`, `installer/windows-installer/`, `android-app/`, `web-intel-rust/`, `clova-yt-rust/`, `ladspa-src/`, `kws-src/`).
2. **Teks Lisensi Lengkap**: `LICENSE`, `licenses/GPL-2`, `licenses/GPL-3`, `licenses/LGPL-2.1`, `licenses/Apache-2.0`, `licenses/GO-LICENSE.txt`, `AZAN_AUDIO_LICENSE.txt`.
3. **Proven Exact Upstream Source Tarballs**: diunduh & diarsipkan memakai `scripts/fetch-proven-sources.sh` untuk komponen yang exact upstream tag & SHA-256-nya sudah terbukti 100% (saat ini: `pbatard/libwdi` tag `v1.5.1` untuk `drivers/zadig-2.9.exe`).
4. **Komponen Belum Terbukti Exact (Wajib Ditutup Sebelum Upload Publik)**:
   - Setiap komponen pada daftar **HOLD** di bawah WAJIB dilengkapi tarball source + `.config` + build script yang **exact**, **ATAU** dibangun ulang dari tarball rilis upstream yang dipin secara reprodusibel sebelum berkas rilis publik dipublikasikan.

---

## 2. Status Kesiapan Per Komponen (Jujur: Proven vs Unproven)

| Komponen | Lisensi Terbukti | Status Provenansi | Aksi Penutupan Sebelum Publish |
| --- | --- | --- | --- |
| **`drivers/zadig-2.9.exe`** (`2.9.788`, SHA-256 `4ecaa95d...`) | **GPL-3.0-only** | **EXACT PROVEN & BUNDLED**: `pbatard/libwdi` tag `v1.5.1` (`libwdi-1.5.1.tar.gz`, SHA-256 `a695e93d...`) + `licenses/GPL-3` | **CLEAR** — Sudah dibundel di staging Corresponding Source. |
| **`firmware/hybrid-stage7/clova-media-dec`** | **LGPL-2.1-or-later** (`--disable-gpl --disable-nonfree`, `0` host path) | **EXACT PROVEN & BUNDLED (BLOCKER #3C CLOSED)**: dibangun ulang dari `ffmpeg-7.1.2.tar.xz` (`089bc60f...`) memakai `scripts/build-clova-media-dec.sh` + **LGPL-2.1 §6 Relink Kit** (`fftools/*.o`, `libav*.a`, `config.h`, `config.mak`, `RELINK.sh`) | **CLEAR** — Tarball source + relink kit + `licenses/LGPL-2.1` sudah dibundel di staging Corresponding Source. |
| **`firmware/vmlinuz-6.12.32-current-meson64`** & 7 `.ko` di `initrd` | **GPL-2.0-only** (`meson_nand.ko`: Dual MIT/GPL) | **EXACT `.config` PROVEN** (`firmware-src/kernel-6.12.32-current-meson64.config`), `vermagic` & `srcversion` 7 `.ko` tercatat; **exact Armbian commit & source 3 `.ko` Alpine (`meson_nand`, `ubi`, `ubifs`) BELUM terbukti** | **BLOCKER #3D**: Pin exact Armbian `linux-source-current-meson64` 6.12.32 + patch series + exact source 3 modul Alpine, atau bangun ulang kernel + modul dari source terpin. |
| **`firmware/clova-128m-final.dtb`** | **GPL-2.0-only** | Hanya biner DTB & ringkasan struktur (`clova-128m-final.dtb.fdt-summary.txt`); **original `.dts`/`.dtsi` BELUM ditemukan** | **BLOCKER #3D**: Sediakan berkas sumber `.dts`/`.dtsi` asli yang mengompilasi `clova-128m-final.dtb` secara identik. |
| **`initrd` & `fresh121.gz` Alpine 14.2.0 Userspace** (`BusyBox 1.37.0`, `mtd-utils 2.2.1`, `dnsmasq 2.90`, `hostapd`, `libnl`, `libdbus`) | **GPL-2.0 / GPL-3.0 / BSD / MIT** | Terbukti `GCC: (Alpine 14.2.0)` (seri Alpine 3.21 `aarch64`); **exact `aports` commit & BusyBox `.config` BELUM terbukti** | **BLOCKER #3D**: Pin exact Alpine 3.21 `aports` commit/APKBUILD + `.config`, atau bangun ulang `initrd` & helper dari source terpin. |
| **`fresh121.gz` Debian 12 (`bookworm`) `arm64`** (`opt/bt/*`, `opt/mww/lib/*`) | **GPL-2.0 / LGPL-2.1 / MIT / Apache-2.0** | Daftar 50 paket terbukti (`firmware-src/debian-bookworm-arm64-bt-packages.txt`) + `glibc 2.36-9+deb12u14`; **cache `.deb` & timestamp `snapshot.debian.org` 49 paket lain BELUM ditemukan** | **BLOCKER #3D**: Bangun ulang `/opt/bt` & `/opt/mww/lib` dari snapshot `snapshot.debian.org` ber-timestamp terpin dan simpan manifest exact `Package=Version` + `deb-src` tarball. |
| **`fresh121.gz` Legacy/Buildroot** (`BusyBox 1.26.2`, `xtables-legacy-multi`, `iw`) | **GPL-2.0-only / ISC** | `BusyBox v1.26.2 (2019-09-23 CST)`, `xtables-legacy-multi` (`Buildroot 2021.11-12449-g1bef613319`); **exact `.config`/versi xtables & iw BELUM terbukti** | **BLOCKER #3D**: Bangun ulang dari tarball upstream BusyBox, iptables, dan iw yang dipin (beserta `.config`). |

---

## 3. Catatan Audit Upstream MNIROY

- Base `initrd.cpio.gz` awal serta kernel/DTB berasal dari paket MNIROY (yang repo GitHub-nya tidak mencantumkan lisensi eksplisit pada komponen buatan MNIROY sendiri).
- Paket Publik v1.5.1 **tidak mendistribusikan** klien Go MNIROY (`xiaozhi-clova`), skrip installer Python MNIROY, maupun audio TTS MNIROY; seluruh komponen tersebut telah ditulis ulang. Namun komponen GPL/LGPL bawaan `initrd`/kernel/DTB tetap wajib memenuhi corresponding source di atas sebelum publikasi.
