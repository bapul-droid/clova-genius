# Prosedur Uji RAM-Boot Read-Only Clova2 (Tanpa Menulis NAND)

Tanggal: 25 Desember 2026
Target: **Clova2 (NAVER CLOVA ON+ / NL-C200, Amlogic A113D Meson AXG, 128 MiB RAM, 256 MiB Raw SLC NAND)**
Tujuan: Memverifikasi secara **100% read-only (0 byte ditulis ke NAND)** bahwa artefak baru hasil remediasi `#3D`—khususnya `firmware/clova-128m-final.dtb` (dikompilasi ulang dari `firmware-src/clova-128m-final.dts`), 3 modul kernel `initrd` (`meson_nand.ko`, `ubi.ko`, `ubifs.ko`), dan biner rootfs hasil rebuild statis AArch64 (`busybox 1.37.0`, `iw 6.9`, `pcm2opus`, `opus2pcm`, `xtables-legacy-multi`, `clova-media-dec`)—berjalan normal di perangkat keras nyata **SEBELUM** melakukan penulisan NAND (Fresh Install / Universal Update).

> [!CAUTION]
> **DILARANG** menjalankan `ubiformat`, `ubimkvol`, `ubiupdatevol`, `nandwrite`, atau `mount -o rw` selama prosedur ini. Semua mount UBIFS wajib memakai flag **`-o ro`**.

---

## Prasyarat (PC Windows)
1. Verifikasi checksum paket di `D:\Clova-Installer-Test\Public-v1.5.1-NewYear-Candidate\SHA256SUMS.txt` (`0` mismatch), termasuk `android\ClovaGenius-v1.5.1-Public.apk` bertanda tangan owner (`3b931132...`).
2. Pastikan driver **libusbK** (via `drivers\zadig-2.9.exe`) aktif untuk perangkat Amlogic WorldCup `VID_1B8E&PID_C003`.
3. Masuk mode **USB Burning / RAM-Boot** pada Clova2 (cabut daya, tekan tombol fisik recovery / boot mode sesuai panduan, colok USB ke PC).

---

## Langkah 1 — RAM-Boot Read-Only via Installer (Mode Test RAM-Boot)
1. Jalankan `ClovaGenius-v1.5.1-Public-Installer.exe` dan pilih menu **Test RAM-Boot Only (Read-Only)** *(mode `ModeTestRAMBootOnly` — hanya memuat `clova-128m-final.dtb`, `vmlinuz-6.12.32-current-meson64`, `initrd-clova-installer.cpio.gz` ke DRAM dan menjalankan audit read-only; **tidak pernah** membuka `/dev/mtd*` untuk tulis)*.
2. Verifikasi log installer menampilkan **SEMUA** bukti berikut:
   - [ ] `PatchDTBInitrdEnd` berhasil menambal `linux,initrd-start` & `linux,initrd-end` pada `clova-128m-final.dtb` hasil rebuild.
   - [ ] Kernel `6.12.32-current-meson64` boot di DRAM & antarmuka USB RNDIS (`192.168.77.1`) naik.
   - [ ] Identitas DT terbaca benar:
     - `/sys/firmware/devicetree/base/compatible` = `amlogic,s400`, `amlogic,a113d`, `amlogic,meson-axg`
     - `/sys/firmware/devicetree/base/model` = `Amlogic Meson AXG S400 Development Board`
   - [ ] Memori terbaca sehat (~115–128 MiB, tanpa OOM/panic).
   - [ ] Tabel `/proc/mtd` menampilkan tepat 4 partisi identik:
     - `mtd0`: `bootloader_boot_ro` (`0x01400000`, RO)
     - `mtd1`: `system` (`0x07000000`)
     - `mtd2`: `nv_ro` (`0x00100000`, RO)
     - `mtd3`: `bkupgrade_ro` (`0x07b00000`, RO)
   - [ ] Audit ECC NAND read-only (`clova-nand-tool audit`) menampilkan **`NAND_AUDIT_RO_OK`**, `ecc_failed=0`, `ec_ecc_err=0`, `badblocks` normal.
   - [ ] Mount read-only UBIFS (`ubiattach -m 1` + `mount -t ubifs -o ro /dev/ubi0_0 /mnt/sys`) menghasilkan **`RAMBOOT_RO_TEST_OK`** tanpa error ECC/CRC.

---

## Langkah 2 — Pemeriksaan SSH Read-Only Hardware & Biner Rebuild (Opsional Sebelum Reboot)
Jika ingin menginspeksi langsung melalui SSH ke `root@192.168.77.1` saat sesi RAM-boot aktif (sebelum cabut daya):

```sh
# 1. Verifikasi kernel, DTB, LED, tombol ADC, audio card, dan NAND driver
uname -a
dmesg | grep -iE 'meson-nfc|nand|ubi|axg-sound|adc-keys|led|rndis'
cat /proc/mtd
ls /sys/class/leds/          # wajib ada: clova:red, clova:green, clova:blue
cat /proc/asound/cards       # wajib ada: AXG-CLOVA

# 2. Verifikasi mount UBIFS read-only (JANGAN pakai -o rw!)
mount | grep /mnt/sys        # wajib memuat (ro,...)
df -k /mnt/sys
```

### Smoke-Test Biner Statis AArch64 Baru di `/tmp` (DRAM Saja, 0 Write ke NAND)
Salin 5 biner hasil rebuild dari PC (`fresh121.gz` / `hybrid-stage7`) ke `/tmp/smoke/` di RAM Clova2 lalu jalankan:

```sh
mkdir -p /tmp/smoke && chmod +x /tmp/smoke/*

# A. BusyBox 1.37.0 statis AArch64
/tmp/smoke/busybox --help | head -n 2
/tmp/smoke/busybox --list | wc -l          # >= 231 applets
/tmp/smoke/busybox sh -c 'echo BUSYBOX_SH_OK'

# B. iw 6.9 statis AArch64
/tmp/smoke/iw --version                    # iw version 6.9
/tmp/smoke/iw list | head -n 5 || true

# C. pcm2opus & opus2pcm statis AArch64 (roundtrip 1920 B = 1 frame 60ms @16kHz -> 11520 B @48kHz stereo)
dd if=/dev/zero bs=1920 count=2 2>/dev/null | /tmp/smoke/pcm2opus | /tmp/smoke/opus2pcm | wc -c
# Ekspektasi: tepat 23040 byte (2 frame x 2880 sampel x 4 byte stereo S16LE)

# D. xtables-legacy-multi (iptables 1.8.11 statis AArch64)
/tmp/smoke/xtables-legacy-multi iptables --version

# E. clova-media-dec (FFmpeg 7.1.2 LGPL statis AArch64)
/tmp/smoke/clova-media-dec -version | head -n 3
```

---

## Langkah 3 — Keluar Aman Tanpa Menyentuh NAND
1. Lepas mount read-only secara bersih:
   ```sh
   umount /mnt/sys && ubidetach -m 1 || true
   ```
2. Cabut USB & daya Clova2, lalu nyalakan ulang normal -> pastikan firmware lama di NAND masih **100% tidak berubah** (0 byte tertulis).
3. Hanya jika **Langkah 1 & 2 = PASS 100%**, lanjutkan ke **Full Backup** lalu uji instalasi/update pada [CHECKLIST-UJI-FISIK-CLOVA2-v1.5.1-PUBLIC.md](CHECKLIST-UJI-FISIK-CLOVA2-v1.5.1-PUBLIC.md).
