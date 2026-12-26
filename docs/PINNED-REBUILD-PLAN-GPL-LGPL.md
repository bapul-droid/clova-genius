# Rencana Rebuild Terpin Komponen GPL/LGPL (#3D) Tanpa Mengorbankan Kompatibilitas Hardware Clova ON+

Tanggal: 25 Desember 2026
Status: **EKSEKUSI OFFLINE SELESAI 100% — BLOCKER #3C & #3D DITUTUP OFFLINE (MENUNGGU UJI RAM-BOOT READ-ONLY & UJI FISIK CLOVA2)**

> [!IMPORTANT]
> **Pembaruan Final 25 Desember 2026:** Seluruh item `#3D` di rencana ini kini telah **diselesaikan & diverifikasi secara kriptografis/struktural secara offline**:
> - Kernel `vmlinuz-6.12.32-current-meson64` + 4 `.ko` Armbian `25.5.1` terbukti **exact byte-for-byte** (`linux-6.12.32.tar.xz` + `armbian-build-v25.5.1.tar.gz`).
> - 3 `.ko` `initrd` (`meson_nand.ko`, `ubi.ko`, `ubifs.ko`) terbukti **100% vanilla `linux-6.12.32.tar.xz`** (`ubi` exact MD4 `srcversion=5470A517A24964CAE386EE5`, `ubifs` exact MD4 `srcversion=138A6F9B2D7B1DBCA6F3B72`, `meson_nand` `.rodata`/ECC/`.rodata.str1.8`/`.data`/`.exit.text`/`.rela.text` 100% identik) via `scripts/build-initrd-kmods.sh` tanpa mengganti biner `initrd` asli.
> - `clova-128m-final.dtb` (`7080778c...`) dikompilasi ulang dari sumber preferred `firmware-src/clova-128m-final.dts` via `scripts/build-clova-dtb.sh` (`0` mismatch pada 30 node hardware kritis; `TestPatchDTBInitrdEndRealDTB` PASS).
> - Userspace `initrd` (`30/30` Alpine `3.21` `aarch64`), `opt/xiaozhi/*` (`9/9` Alpine `3.21` `armv7`), dan `opt/bt/*` + `opt/mww/*` (`49/49` Debian `12` `arm64`, `101/101` `deb-src`) terbukti **exact byte-for-byte** & dibundel.
> - Seluruh biner sisa `fresh121.gz` (`xtables-legacy-multi` `iptables 1.8.11`, `usr/bin/busybox` `1.37.0` `230/230` applet, `usr/sbin/iw` `6.9` + `libnl 3.11.0`, dan first-party MIT `pcm2opus`/`opus2pcm` + `opus 1.5.2` dengan uji roundtrip host PASS) dibangun ulang statis AArch64 (`0` `NEEDED`, `0` host path).
> - Wajib lulus uji **RAM-Boot Read-Only** (`docs/CHECKLIST-RAMBOOT-READONLY-CLOVA2.md`) pada **Clova2** sebelum menulis NAND.

*Arsip latar belakang & rencana awal yang telah dieksekusi:*

---

## 1. Komponen yang SUDAH Selesai & Dibundel (Corresponding Source Lengkap)

1. **`firmware/hybrid-stage7/clova-media-dec` (FFmpeg 7.1.2 — LGPL-2.1-or-later)**:
   - Dibangun ulang bersih dari tarball rilis resmi `ffmpeg-7.1.2.tar.xz` (`SHA-256: 089bc60fb59d6aecc5d994ff530fd0dcb3ee39aa55867849a2bbc4e555f9c304`) memakai `scripts/build-clova-media-dec.sh` (`--disable-gpl --disable-nonfree`, 12 decoder, 6 parser, 8 demuxer, `pcm_s16le`, `aresample`/`aformat`/`anull`, `pipe`/`file`, `0` host path).
   - Tarball source + **LGPL-2.1 §6 Relink Kit** (`fftools/*.o`, `libav*.a`, `config.h`, `config.mak`, `RELINK.sh`) sudah dibundel di staging Corresponding Source.
2. **`drivers/zadig-2.9.exe` (`pbatard/libwdi v1.5.1` — GPL-3.0-only)**:
   - Terverifikasi exact SHA-256 (`4ecaa95df3da3621486a043aef8b3050b8bafe7c901402871e816229ef82039b`, `2.9.788`), tarball `libwdi-1.5.1.tar.gz` (`a695e93db0977dfdc5c6a99a4ea91b22f9027547d0177b2a0f3075078643c929`) + `licenses/GPL-3` sudah dibundel.
3. **Seluruh First-Party Source (MIT)**: `runtime-src/`, `installer/windows-installer/`, `android-app/`, `web-intel-rust/`, `clova-yt-rust/`, `ladspa-src/`, `kws-src/`.

---

## 2. Rencana Rebuild Terpin Sisa BLOCKER #3D (Jaga 100% Kompatibilitas Amlogic A113X / Clova ON+)

### A. Kernel `vmlinuz-6.12.32-current-meson64` + 7 Modul `.ko` (`initrd`) + `clova-128m-final.dtb`
- **Risiko Hardware yang Wajib Dijaga**:
  - **NAND ECC & Partisi `mtd0..mtd3`**: `meson_nand.ko` + `nand.ko` + `ubi.ko` + `ubifs.ko` WAJIB memakai layout ECC/OOB & partisi Amlogic Meson AXG yang identik agar **tidak merusak tabel partisi maupun gagal mount `ubi0_0` pada unit Clova ON+ 128 MiB**.
  - **Audio Codec & Mic Array**: node DTB `ti,tas5707` (`i2c@1e000/audio-codec@1b`), `amlogic,axg-tdm-iface`, `amlogic,axg-pdm`, dan `amlogic,axg-tdmout` wajib identik (`plughw:0,0` & `plughw:0,2`).
  - **USB RNDIS Gadget & Broadcom Wi-Fi/BT**: `libcomposite.ko`, `u_ether.ko`, `usb_f_rndis.ko` (dengan `configfs` + MS OS Descriptors), serta `sdio` pinctrl untuk Wi-Fi/BT.
- **Langkah Rebuild Terpin**:
  1. Pin tarball resmi `linux-6.12.32.tar.xz` (`kernel.org`) + commit tag spesifik `armbian/build` untuk patch `meson64` 6.12.32.
  2. Gunakan exact `.config` yang sudah diekstrak (`firmware-src/kernel-6.12.32-current-meson64.config`) untuk membangun `Image`/`vmlinuz` **dan seluruh 7 modul `.ko` dari satu pohon source yang sama** (menghilangkan dual-toolchain Ubuntu 11.4 vs Alpine 14.2 pada `meson_nand.ko`/`ubi.ko`/`ubifs.ko`).
  3. Rekonstruksi `clova-128m-final.dts` bersih di atas `arch/arm64/boot/dts/amlogic/meson-axg-s400.dts` memakai `dtc` + audit properti dari `clova-128m-final.dtb` (terutama `memory@0` 128 MiB, node `nfc`/`nand`, `tas5707`, `usb`, `sdio`), lalu verifikasi byte-level node/property diff terhadap DTB lama dan uji RAM-boot + read-only `mtd0..3` ECC audit sebelum flash.

### B. `initrd-clova-installer.cpio.gz` (BusyBox `1.37.0`, `mtd-utils 2.2.1`, `dropbear 2024.86`, `musl`)
- **Risiko Hardware**: RAM-boot USB bulk transfer (target `< 5,5 MiB` agar stabil di RAM 128 MiB), USB RNDIS `192.168.77.1/30`, dan kompatibilitas skrip `init` + `ubiattach`/`ubidetach`/`ubinfo`.
- **Langkah Rebuild Terpin**:
  1. Bangun `initrd` dari container/root **Alpine 3.21 `aarch64` dengan pin repository tanggal/snapshot tetap** (atau Buildroot 2024.x terpin) sehingga exact `APKBUILD` + tarball source (`busybox-1.37.0.tar.bz2` + `.config`, `mtd-utils-2.2.1.tar.bz2`, `dropbear-2024.86.tar.bz2`, `musl`) terekam lengkap beserta SHA-256.
  2. Jalankan `build_windows_rndis_initrd.py` (memastikan `0` `wpa.conf`) dan uji RAM-boot USB RNDIS di Windows 10/11 nyata.

### C. `fresh121.gz` Rootfs Userspace (`BusyBox 1.26.2`, `xtables-legacy-multi`, `iw`, `dnsmasq 2.90`, `hostapd`, `opt/bt/*`, `opt/mww/lib/*`)
- **Risiko Hardware**: ABI dinamis `/opt/mww/lib/ld-linux-aarch64.so.1` (`glibc 2.36`) untuk `libtensorflowlite_c.so` (microWakeWord) dan `/opt/bt` (`BlueZ 5.66` + `BlueALSA v4.0.0` + `clova_bt_eq.so` LADSPA), serta kompatibilitas `iptables`/`ip6tables` + `hostapd`/`dnsmasq` untuk Wi-Fi Setup Portal.
- **Langkah Rebuild Terpin**:
  1. **Debian 12 (`bookworm`) `arm64` (`/opt/bt/*` & `/opt/mww/lib/*`)**: jalankan `build_opt_bt.py` diarahkan ke **timestamp tunggal `https://snapshot.debian.org/archive/debian/<YYYYMMDDTHHMMSSZ>/`** -> simpan `bookworm-arm64-Packages.xz`, daftar exact `Package=Version=SHA256` seluruh 50 `.deb` + `libc6`/`libstdc++6`, dan unduh exact `deb-src` tarball-nya ke Corresponding Source Bundle.
  2. **`BusyBox`, `iptables` (`xtables-legacy-multi`), `iw`, `dnsmasq`, `hostapd`**: bangun dari tarball rilis upstream terpin (atau paket `snapshot.debian.org` / Alpine 3.21 `aports` terpin yang sama dengan poin B) dan simpan exact `.config` + tarball source.
  3. Verifikasi `clova-wifi check`, `kws_stdin` (`microWakeWord`), dan `BlueZ`/`BlueALSA` + `clova_bt_eq.so` di hardware Clova ON+ nyata sebelum rilis publik.
